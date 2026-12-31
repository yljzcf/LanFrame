'use strict';

// ---------- 系统权限 ----------
// 询问框由系统一个个弹，程序只能触发、看结果、打开对应的设置，见 perms.go

const PERMS = {
  folder: { name: '共享文件夹', why: '读取放在桌面等位置的共享文件夹', path: '隐私与安全性 → 文件与文件夹 → 资产与审片', off: '打不开共享文件夹' },
  firewall: { name: '传入连接', why: '让同事能连到这台电脑，看你分享的文件', path: '网络 → 防火墙 → 选项', off: '同事连不到这台电脑' },
  network: { name: '本地网络', why: '找到同事，看他们的文件和批注', path: '隐私与安全性 → 本地网络', off: '连不上同事，看不到他们的文件和新批注' },
};
const permPath = (id) => (S.os === 'windows' ? '控制面板 → Windows 防火墙 → 允许应用通过防火墙，只勾选正在使用的可信网络类型' : `系统设置 → ${PERMS[id].path}`);
let permRequest = false, permRetry = false;

function renderPermBar() {
  const off = S.perms.items.filter((p) => p.state === 'denied');
  $('#perm-bar').hidden = !off.length;
  const text = off.length ? `“${off.map((p) => PERMS[p.id].name).join('”“')}”权限没开：${off.map((p) => PERMS[p.id].off).join('；')}。` : '';
  if ($('#perm-text').textContent !== text) $('#perm-text').textContent = text;
  if (modalKind === 'perms') pollPerms();
}
$('#btn-perms').onclick = () => openPerms();

// openPerms 是权限的引导页：第一次打开时先出现，之后有没开的权限时从顶部的提示打开
function openPerms() {
  permRequest = permRetry = false;
  openModal('perms', `<h2>${S.me.name ? '系统权限' : '欢迎使用资产与审片'}</h2>
    <p class="muted" id="pm-lead"></p>
    <div id="pm-list"></div>
    <div class="modal-actions"><span class="error" id="pm-err"></span><span id="pm-actions" class="row"></span></div>`, { required: !S.me.name });
  const errEl = $('#pm-err');
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-pm]')?.dataset;
    if (!act) return;
    errEl.textContent = '';
    try {
      if (act.pm === 'next') {
        closeModal();
        await refresh();
        return;
      }
      if (permRequest) return;
      const modal = modalId;
      permRequest = act.pm === 'ask';
      renderPerms();
      const state = await post(`/api/perms/${act.pm}`, { id: act.id });
      if (modal !== modalId) return;
      S.perms = state;
      permRequest = permRetry = false;
      renderPerms();
    } catch (err) {
      if (!errEl.isConnected) return;
      permRequest = false;
      permRetry = act.pm === 'ask';
      if (permRetry) errEl.textContent = '没能发起系统权限请求。请确认程序还在运行，然后点“重试”。';
      else showError(errEl, err);
      renderPerms();
    }
  };
  pollPerms();
}

// pollPerms：引导页开着时，每次轮询都让程序重新看一遍，用户在系统设置里一打开，这里就变
function pollPerms() {
  renderPerms();
  if (!S.perms.need || S.perms.asking) post('/api/perms/check').catch(() => {});
}

function renderPerms() {
  if (!$('#pm-list')) return;
  const { need, asking, items, saveFailed } = S.perms;
  const waiting = permRequest || asking;
  const permsAsked = !need || waiting || saveFailed;
  if (!need || asking) $('#pm-err').textContent = '';
  const left = items.filter((p) => p.state !== 'ok');
  const denied = items.some((p) => p.state === 'denied');
  const put = (sel, html) => { const el = $(sel); if (el.dataset.html !== html) { el.innerHTML = html; el.dataset.html = html; } };
  put('#pm-lead', waiting ? '请查看系统弹窗，按需要选择是否允许。弹窗可能在浏览器后面。'
    : saveFailed ? '权限已检查，但设置没能保存。请检查磁盘空间和配置文件夹的写入权限，然后点“重试”。'
      : need ? '点“开始”后，系统会逐项询问。请根据下面的用途决定是否允许。没看到弹窗时，可稍后点“设置”检查。是否接收通知可单独选择。'
        : denied ? '部分权限未开启。可点“设置”手动开启，也可以先继续。'
          : left.length ? '部分权限暂时无法确认。' : '需要的权限都已开启。');
  put('#pm-list', items.map((p) => {
    const ask = !permsAsked || (waiting && p.state !== 'ok');
    const [cls, icon, word] = ask ? ['', 'clock', permsAsked ? '检查中' : '还没问']
      : { ok: ['ok', 'check', '已允许'], denied: ['denied', 'x', '没开'], unknown: ['', 'help', '没法确认'] }[p.state];
    let tip = '';
    if (!ask && p.state === 'unknown' && p.id === 'network') tip = '这台电脑现在没连局域网，连上以后再看。';
    else if (!ask && p.state !== 'ok') tip = `${p.state === 'unknown' ? `用手机连同一个 WiFi，打开 ${myAddrs()}，能打开就是通的。` : ''}位置：${esc(permPath(p.id))}${p.id === 'network' && p.state === 'denied' ? '。列表里没有“资产与审片”的话：只留“应用程序”里最新的一份，别处的移到废纸篓，再重启电脑、重新打开' : ''}`;
    return `<div class="perm"><div class="p-what"><b>${PERMS[p.id].name}</b> <span class="muted">${PERMS[p.id].why}</span>${tip ? `<div class="hint">${tip}</div>` : ''}</div>
      <span class="p-state ${cls}">${ico(icon)}${word}</span>${tip ? btn('settings', '设置', `data-pm="open" data-id="${p.id}" title="打开系统设置"`) : ''}</div>`;
  }).join(''));
  put('#pm-actions', waiting ? btn('spinner', '等待', 'disabled')
    : need ? btn(saveFailed || permRetry ? 'retry' : 'start', saveFailed || permRetry ? '重试' : '开始', 'class="primary" data-pm="ask"')
      : S.me.name ? btn('x', '关闭', 'data-pm="next"') : btn('start', '继续', 'class="primary" data-pm="next" title="填用户名，加入项目"'));
}

// 程序的图标在哪，两个系统的叫法不一样
const trayPlace = () => (S.os === 'windows' ? '右下角的托盘' : '屏幕顶部的菜单栏');

// ---------- 设置 ----------
// 上面列出所有项目，每个一块：第一行是项目名、负责人、加入码、总共占用，第二行是自动备份的开关和备份占用，下面是共享文件夹。
// 只有自动备份和共享文件夹是每个项目各设各的，别的都是这台电脑的，写在下面的框里和最后一行。

const setupLead = (p) => (p.lead ? personName(p.lead, p.leadName) : '暂无');
const setupCard = (p) => {
  const field = (label, value) => `<span class="su-field"><span class="muted">${label}</span><b title="${esc(value)}">${esc(value)}</b></span>`;
  const size = (label, key) => `<span class="su-size"><span class="muted">${label}</span><b data-su-size="${key}">…</b></span>`;
  return `<div class="su-pj" data-su="${esc(p.id)}">
    ${field('项目名', p.name)}${field('负责人', setupLead(p))}${field('项目加入码', p.code)}${size('总共占用', 'total')}
    <span class="su-auto"><label class="toggle" title="同事分享的视频、图片、音频，自动备份一份到你的“备份”文件夹：他不在线时也能看，播放更流畅"><input type="checkbox" data-su-auto ${p.auto.on ? 'checked' : ''}>自动备份</label>
      <label>单个不超过 <input type="text" inputmode="numeric" data-su-limit maxlength="7" value="${p.auto.limitMB}" title="超过这个大小的不自动备份，要的话选中它点“备份”"> MB</label></span>
    ${size('备份占用', 'backups')}
    <div class="hint su-note"></div>
    <div class="su-dir-row"><span class="muted">共享文件夹</span><span class="su-dir">${esc(p.shareDir)}</span>${p.error ? '<span class="su-bad">打不开</span>' : ''}
      <span class="muted">分享文件夹</span>${btn('folder', '打开', 'class="mini" data-su-act="open" title="打开“分享”文件夹，要给同事看的放进去"')}
      ${btn('swap', '更换', 'class="mini" data-su-act="change" title="换一个共享文件夹，批注会一起带过去，原来的文件夹留着"')}</div>
    <div class="su-pick"></div></div>`;
};

// sizePair 是一个项目的总共占用和备份占用，两个用同一个单位，好上下对着看：都到了 1 GB 用 GB，留一位小数；有一个不到就都用 MB，不留小数。
// 是 0 的不影响单位。“备份”里只有系统自己放的几 KB 时也算 0
function sizePair(u) {
  const MB = 1 << 20;
  const list = [u.total, u.backups].map((n) => (n < MB / 2 ? 0 : n));
  const some = list.filter(Boolean);
  const gb = some.length > 0 && some.every((n) => n >= 1 << 30);
  const [total, backups] = list.map((n) => (!gb ? `${Math.round(n / MB)} MB` : n ? `${(n / (1 << 30)).toFixed(1)} GB` : '0 GB'));
  return { total, backups };
}

// autoNote 是一个项目自动备份的情况：正在备份几个、在等谁、还有多少没备份。没有要说的就是空的
function autoNote(p, staged) {
  if (staged) return '点“保存”后生效。';
  const ab = p.auto;
  if (ab.on && ab.low) return `${lowText(ab)}可在“传输”里点“清理”，逐项核对本机备份。`;
  const tasks = (S.downloads || []).filter((d) => d.project === p.id && d.auto);
  const waiting = tasks.filter((d) => d.state === 'waiting');
  const active = tasks.filter(dlActive).length - waiting.length;
  const failed = tasks.filter(dlBad).length;
  const status = [];
  if (active) status.push(`正在备份 ${active} 项`);
  if (waiting.length) {
    const { name, wait = '在等' } = waiting[0];
    const who = `「${name}」${waiting.length > 1 ? `等 ${waiting.length} 项` : ''}`;
    status.push(wait.endsWith('上线') ? `${who}${wait}，其他的照常备份` : `${who}：${wait}`); // 等人上线的不耽误别的
  }
  if (failed) status.push(`${failed} 项没备份成功，点左上角“传输”看原因`);
  if (ab.todo) status.push(`${ab.on ? '还没开始' : '打开后会备份'} ${ab.todo} 项，共 ${fmtBytes(ab.bytes)}`);
  return status.length ? `${status.join('；')}。` : '';
}

// diskNote 是所有项目下面的一行：一共占了多少，磁盘还剩多少。项目放在不同的磁盘上时，各说各的
function diskNote(list) {
  const ok = list.filter((p) => !p.error);
  const total = ok.length > 1 && ok.every((p) => p.usage) ? `所有项目共占用 ${fmtBytes(ok.reduce((n, p) => n + p.usage.total, 0))}` : '';
  const free = ok.filter((p) => p.auto.free);
  const sizes = free.map((p) => p.auto.free);
  const same = Math.max(...sizes) - Math.min(...sizes) < 1 << 30; // 同一个磁盘的，各自看的时候差几秒
  const left = !free.length ? '' : same ? `磁盘还剩 ${fmtBytes(sizes[0])}` : free.map((p) => `「${p.name}」的磁盘还剩 ${fmtBytes(p.auto.free)}`).join('，');
  const text = [total, left].filter(Boolean).join('，');
  return `${text && `${text}。`}磁盘剩余少于 20 GB 时，自动备份会先停下。`;
}

function affectedBackups(id, on, limitMB) {
  return (S.downloads || []).filter((d) => d.project === id && d.auto && dlActive(d) && (!on || d.size > limitMB * (1 << 20)));
}
const autoImpact = (n) => `保存后将停止 ${n} 项自动备份，删除未传完的部分。已完成的文件会保留，以后如需备份要从头传。`;

// renderSetupProjects 更新“设置”里会变的：占了多少、自动备份的情况。窗口开着时每次轮询都会刷新，正在改的不动
function renderSetupProjects() {
  if (modalKind !== 'setup' || !$('#su-disk')) return;
  const put = (el, text) => { if (el && el.textContent !== text) el.textContent = text; };
  for (const card of document.querySelectorAll('.su-pj')) {
    const p = S.projects.find((x) => x.id === card.dataset.su);
    if (!p) continue;
    const auto = card.querySelector('[data-su-auto]');
    const staged = auto.checked !== p.auto.on || Number(card.querySelector('[data-su-limit]').value) !== p.auto.limitMB;
    const u = p.usage;
    const sizes = u && sizePair(u);
    for (const key of ['total', 'backups']) put(card.querySelector(`[data-su-size=${key}]`), sizes ? sizes[key] : p.error ? '—' : '…');
    const why = p.error ? '共享文件夹打不开，算不了' : '正在算占了多少空间';
    card.querySelector('[data-su-size=total]').parentElement.title = u ? `整个共享文件夹：备份 ${fmtBytes(u.backups)}，分享 ${fmtBytes(u.shares)}，批注和其他 ${fmtBytes(u.total - u.shares - u.backups)}` : why;
    card.querySelector('[data-su-size=backups]').parentElement.title = u ? '从同事那里备份来的，自动的和自己点的都算。总共占用减去它，就是你自己分享的，加上批注' : why;
    const note = card.querySelector('.su-note');
    const n = staged && affectedBackups(p.id, auto.checked, Number(card.querySelector('[data-su-limit]').value)).length;
    put(note, n ? autoImpact(n) : autoNote(p, staged));
    note.classList.toggle('warn', !!(n || (!staged && p.auto.on && p.auto.low)));
  }
  put($('#su-disk'), diskNote(S.projects));
}

// openSetup 打开“设置”。改过的点“保存”才生效；打开“分享”文件夹、检查更新是点了就做的。folder 为真时直接换当前项目的共享文件夹
function openSetup(folder) {
  if (!S.project) return; // 刚换了标签页，程序这时没有回应
  const list = S.projects;
  const ips = (S.addrs || []).map((a) => `<code>${esc(a)}</code>`).join(' ') || '<span class="muted">没有检测到局域网地址</span>';
  openModal('setup', `
    <h2>设置</h2>
    <div class="su-list">${list.map(setupCard).join('')}</div>
    <p class="hint" id="su-disk"></p>
    <p class="hint">自动备份只保存同事分享的视频、图片和音频的最新版本。${shareScope}</p>
    <div class="su-pj su-mine">
      <label class="su-field"><span class="muted">用户名</span><input type="text" id="su-name" maxlength="20" placeholder="同事看到的名字" value="${esc(S.me.name)}"></label>
      <span class="su-field" title="重名时用来区分"><span class="muted">设备码</span><b>${esc(S.me.code)}</b></span>
      <span class="su-field su-ips"><span class="muted">本机 IP</span><span>${ips}</span></span>
      <div class="su-ver"><span class="muted">程序版本</span><div class="row" id="su-update"></div></div>
    </div>
    <div class="modal-actions su-foot"><span class="error" id="su-err"></span>
      <label class="toggle"><input type="checkbox" data-toggle="autostart" ${S.toggles?.autostart ? 'checked' : ''} ${S.toggles?.autostartSupported ? '' : 'disabled'}>开机启动</label>
      <label class="toggle" title="开机启动时不打开浏览器，图标在${trayPlace()}"><input type="checkbox" data-toggle="silentStart" ${S.toggles?.silentStart ? 'checked' : ''} ${S.toggles?.autostart ? '' : 'disabled'}>静默运行</label>
      <span class="spacer"></span>${btn('x', '取消', 'id="su-cancel"')}${btn('save', '保存', 'class="primary" id="su-ok"')}</div>`,
  { dirty: () => !saving && (formDirty() || moved()) });
  const err = $('#su-err');
  const save = $('#su-ok');
  const box = $('#modal-box');
  const card = (id) => [...document.querySelectorAll('.su-pj')].find((x) => x.dataset.su === id);
  let saving = false;
  let picker = null; // 正在给 moving 这个项目选新的共享文件夹，一次只换一个
  let moving = null;
  const moved = () => !!picker?.path && picker.path !== moving.shareDir;
  const change = (p) => {
    if (moving) { // 换成给另一个项目选
      card(moving.id).querySelector('.su-pick').innerHTML = '';
      card(moving.id).querySelector('[data-su-act=change]').hidden = false;
    }
    moving = p;
    card(p.id).querySelector('.su-pick').innerHTML = pickerHTML('su-picker');
    card(p.id).querySelector('[data-su-act=change]').hidden = true;
    save.disabled = true;
    picker = mountPicker('su-picker', p.shareDir, err);
    picker.onpick = () => { save.disabled = saving || !picker.path; };
    card(p.id).scrollIntoView({ block: 'nearest' });
  };
  box.onclick = (e) => {
    const act = e.target.closest('[data-su-act]')?.dataset.suAct;
    const p = act && list.find((x) => x.id === e.target.closest('.su-pj').dataset.su);
    if (!p || saving) return;
    if (act === 'open') post(inP('/open-share', p.id)).catch((e2) => showError(err, e2));
    if (act === 'change') change(p);
  };
  if (folder) change(list.find((p) => p.id === pid));
  $('#su-cancel').onclick = closeModal;
  $('#su-update').addEventListener('click', updateAction);
  renderUpdateSettings();
  renderSetupProjects();
  if (!list.every((p) => p.usage || p.error)) refresh(); // 平时的轮询不算占了多少
  const silent = $('[data-toggle=silentStart]');
  const startup = $('[data-toggle=autostart]');
  startup.onchange = () => { silent.disabled = !startup.checked; };
  box.onchange = box.oninput = renderSetupProjects;
  const controls = [...document.querySelectorAll('#modal-box [data-toggle]')];
  save.onclick = async () => {
    if (saving || (picker && !picker.path)) return;
    const nickname = $('#su-name').value.trim();
    const move = moved();
    const autos = list.map((p) => ({ p, on: card(p.id).querySelector('[data-su-auto]').checked, limitMB: Number(card(p.id).querySelector('[data-su-limit]').value.trim()) }));
    const bad = autos.find(({ limitMB }) => !Number.isInteger(limitMB) || limitMB < 1 || limitMB > 1048576);
    if (!nickname) { err.textContent = '请输入用户名'; return; }
    if (bad) { err.textContent = `${list.length > 1 ? `「${bad.p.name}」的自动备份：` : ''}请填写 1 至 1048576 之间的整数，单位为 MB`; return; }
    const impacts = [];
    for (const row of autos) {
      const { p, on, limitMB } = row;
      if (on === p.auto.on && limitMB === p.auto.limitMB) continue;
      row.confirmed = affectedBackups(p.id, on, limitMB).map((d) => d.id);
      if (row.confirmed.length) impacts.push(`「${p.name}」${autoImpact(row.confirmed.length)}`);
    }
    if (impacts.length && !await askConfirm('停止未完成的自动备份？', impacts.join('\n'), '保存', 'save')) return;
    if (move && !await checkFolder(picker, moving.error ? '原来的文件夹现在打不开，里面的批注可能带不过去，同事那里有的以后会同步回来。'
      : '批注和版本记录会一起带过去，原来的文件夹留着不动。里面的文件不会搬，要接着分享的，请自己放进新文件夹的“分享”里。')) return;
    if (saving || !save.isConnected) return; // 确认的时候窗口已经关了
    const changes = controls.filter((box) => box.checked !== box.defaultChecked)
      .map((box) => ({ name: box.dataset.toggle, on: box.checked }));
    saving = save.disabled = true;
    let applied = false;
    try {
      const r = move ? await post(inP('/folder', moving.id), { dir: picker.path }) : {};
      applied = !!move;
      if (nickname !== S.me.name) { await post('/api/setup', { nickname }); applied = true; }
      for (const { p, on, limitMB, confirmed } of autos) {
        if (on === p.auto.on && limitMB === p.auto.limitMB) continue;
        await post(inP('/autobackup', p.id), { limitMB, confirmed, ...(on === p.auto.on ? {} : { on }) });
        applied = true;
      }
      for (const change of changes) { await post('/api/toggle', change); applied = true; }
      if (save.isConnected) closeModal();
      lastListKey = '';
      await refresh();
      if (r.note) tell(r.note);
    } catch (e) {
      saving = false;
      save.disabled = !!picker && !picker.path;
      if (applied) await refresh();
      const hint = (applied ? '已保存部分更改。' : '') + e.message;
      if (save.isConnected) err.textContent = hint; else toast(hint);
    }
  };
}
