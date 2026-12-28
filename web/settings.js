'use strict';

// ---------- 系统权限 ----------
// 询问框由系统一个个弹，程序只能触发、看结果、打开对应的设置，见 perms.go

const PERMS = {
  folder: { name: '共享文件夹', why: '读取放在桌面等位置的共享文件夹', path: '隐私与安全性 → 文件与文件夹 → 局域网审片', off: '打不开共享文件夹' },
  firewall: { name: '传入连接', why: '让同事能连到这台电脑，看你分享的文件', path: '网络 → 防火墙 → 选项', off: '同事连不到这台电脑' },
  network: { name: '本地网络', why: '找到同事，看他们的文件和批注', path: '隐私与安全性 → 本地网络', off: '连不上同事，看不到他们的文件和新批注' },
};
const permPath = (id) => (S.os === 'windows' ? '控制面板 → Windows 防火墙 → 允许应用通过防火墙，专用和公用两项都勾上' : `系统设置 → ${PERMS[id].path}`);
let permsAsked = false; // 引导页上点过"允许"了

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
  permsAsked = !S.perms.need || S.perms.asking;
  openModal('perms', `<h2>${S.me.name ? '系统权限' : '欢迎使用局域网审片'}</h2>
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
      if (act.pm === 'ask') permsAsked = true;
      S.perms = await post(`/api/perms/${act.pm}`, { id: act.id });
      renderPerms();
    } catch (err) {
      showError(errEl, err);
    }
  };
  pollPerms();
}

// pollPerms：引导页开着时，每次轮询都让程序重新看一遍，用户在系统设置里一打开，这里就变
function pollPerms() {
  renderPerms();
  if (permsAsked) post('/api/perms/check').catch(() => {});
}

function renderPerms() {
  if (!$('#pm-list')) return;
  const { need, asking, items } = S.perms;
  const waiting = permsAsked && (need || asking); // 系统的询问还没走完
  const left = items.filter((p) => p.state !== 'ok');
  const denied = items.some((p) => p.state === 'denied');
  const put = (sel, html) => { const el = $(sel); if (el.dataset.html !== html) { el.innerHTML = html; el.dataset.html = html; } };
  put('#pm-lead', !permsAsked ? `程序要用下面 ${items.length} 项权限。点“允许”后，系统会依次询问，每一个都点“允许”就行。`
    : waiting ? '系统正在询问，请在弹出来的窗口里点“允许”。没看到的话，可能被浏览器挡住了。'
      : denied ? '还有没开的。系统弹出了询问的，点“允许”；没弹出的，点“设置”，把“局域网审片”打开。开了以后这里会自动变。'
        : left.length ? '没有发现被关掉的权限。' : '需要的权限都开了。');
  put('#pm-list', items.map((p) => {
    const ask = !permsAsked || (waiting && p.state !== 'ok');
    const [cls, icon, word] = ask ? ['', 'clock', permsAsked ? '等待允许' : '还没问']
      : { ok: ['ok', 'check', '已允许'], denied: ['denied', 'x', '没开'], unknown: ['', 'help', '没法确认'] }[p.state];
    let tip = '';
    if (!ask && p.state === 'unknown' && p.id === 'network') tip = '这台电脑现在没连局域网，连上以后再看。';
    else if (!ask && p.state !== 'ok') tip = `${p.state === 'unknown' ? `用手机连同一个 WiFi，打开 ${myAddrs()}，能打开就是通的。` : ''}位置：${esc(permPath(p.id))}${p.id === 'network' && p.state === 'denied' ? '。列表里没有“局域网审片”的话：只留“应用程序”里最新的一份，别处的移到废纸篓，再重启电脑、重新打开' : ''}`;
    return `<div class="perm"><div class="p-what"><b>${PERMS[p.id].name}</b> <span class="muted">${PERMS[p.id].why}</span>${tip ? `<div class="hint">${tip}</div>` : ''}</div>
      <span class="p-state ${cls}">${ico(icon)}${word}</span>${tip ? btn('settings', '设置', `data-pm="open" data-id="${p.id}" title="打开系统设置"`) : ''}</div>`;
  }).join(''));
  put('#pm-actions', !permsAsked ? btn('check', '允许', 'class="primary" data-pm="ask" title="让系统依次询问这几项权限"')
    : waiting ? btn('spinner', '等待', 'disabled')
      : S.me.name ? btn('x', '关闭', 'data-pm="next"') : btn('start', '继续', 'class="primary" data-pm="next" title="填用户名，加入项目"'));
}

// 程序的图标在哪，两个系统的叫法不一样
const trayPlace = () => (S.os === 'windows' ? '右下角的托盘' : '屏幕顶部的菜单栏');

// openSetup 是“设置”：上面是正在看的项目，下面是这台电脑的。
// 改过的点“保存”才生效。打开“分享”文件夹、检查更新是点了就做的。
function openSetup(folder) {
  const pj = S.project;
  if (!pj) return; // 刚换了标签页，程序这时没有回应
  const info = pj.info || {};
  const ab = pj.autoBackup;
  const ips = (S.addrs || []).map((a) => `<code>${esc(a)}</code>`).join(' ') || '<span class="muted">没有检测到局域网地址</span>';
  const lead = info.lead ? personName(info.lead, info.leadName) : '暂无';
  const field = (label, value) => `<span><span class="muted">${label}</span><b title="${esc(value)}">${esc(value)}</b></span>`;
  openModal('setup', `
    <h2>设置</h2>
    <div class="project-summary">${field('项目名', pj.name)}${field('负责人', lead)}${field('验证码', pj.code)}</div>
    <div class="info-row"><span class="muted">共享文件夹</span><span class="su-dir">${esc(pj.shareDir)}</span>
      ${btn('folder', '打开', 'class="mini" id="su-open" title="打开“分享”文件夹，要给同事看的放进去"')}
      ${btn('swap', '更换', 'class="mini" id="su-change" title="换一个共享文件夹，批注会一起带过去，原来的文件夹留着"')}</div>
    <p class="hint">同项目的人能看到并备份整个共享文件夹，不只是“分享”里的。别放私人文件。</p>
    <div id="su-folder" hidden>${pickerHTML('su-picker')}</div>
    <div class="toggle auto-row"><input type="checkbox" id="su-auto" data-toggle="autoBackup" ${ab.on ? 'checked' : ''}><span><label for="su-auto" title="同事分享的视频、图片、音频，自动备份一份到你的“备份”文件夹：他不在线时也能看，播放更流畅">自动备份同事的最新视频、图片和音频</label>，单个文件不超过 <input type="text" inputmode="numeric" id="su-limit" maxlength="7" value="${ab.limitMB}" title="超过这个大小的不自动备份，要的话选中它点“备份”"> MB
      <div class="hint">同一个片子有几个版本时，只备份最新的一版。别的文件到“成员”里点“文件”，自己选着备份。</div>
      <div class="hint" id="su-auto-hint"></div></span></div>
    <div class="section">
      <div class="section-title">本机 <span class="hint">（所有项目共用）</span></div>
      <div class="field-row"><label class="inline-field">用户名<input type="text" id="su-name" maxlength="20" placeholder="同事看到的名字" value="${esc(S.me.name)}"></label></div>
      <div class="toggle-row">
        <label class="toggle"><input type="checkbox" data-toggle="autostart" ${S.toggles?.autostart ? 'checked' : ''} ${S.toggles?.autostartSupported ? '' : 'disabled'}>开机启动</label>
        <label class="toggle" title="开机启动时不打开浏览器，图标在${trayPlace()}"><input type="checkbox" data-toggle="silentStart" ${S.toggles?.silentStart ? 'checked' : ''} ${S.toggles?.autostart ? '' : 'disabled'}>静默运行</label>
      </div>
      <div class="info-row"><span class="kv"><span class="muted">设备码</span><b>${esc(S.me.code)}</b><span class="hint">重名时用来区分</span></span>
        <span class="kv"><span class="muted">本机 IP</span><span>${ips}</span></span></div>
      <div class="info-row"><span class="muted">程序版本</span><div class="row" id="su-update"></div></div>
    </div>
    <div class="modal-actions"><span class="error" id="su-err"></span>${btn('x', '取消', 'id="su-cancel"')}${btn('save', '保存', 'class="primary" id="su-ok"')}</div>`,
  { dirty: () => !saving && (formDirty() || (!!picker?.path && picker.path !== pj.shareDir)) });
  const err = $('#su-err');
  const save = $('#su-ok');
  let saving = false;
  let picker = null;
  const change = () => {
    $('#su-folder').hidden = false;
    $('#su-change').hidden = true;
    save.disabled = true;
    picker = mountPicker('su-picker', pj.shareDir, err);
    picker.onpick = () => { save.disabled = saving || !picker.path; };
  };
  $('#su-change').onclick = change;
  if (folder) change();
  $('#su-open').onclick = () => post(inP('/open-share', pj.id)).catch((e) => showError(err, e));
  $('#su-cancel').onclick = closeModal;
  $('#su-update').addEventListener('click', updateAction);
  renderUpdateSettings();
  renderAutoHint();
  if (pj.brief) refresh();
  const auto = $('#su-auto');
  const limit = $('#su-limit');
  const silent = $('[data-toggle=silentStart]');
  const startup = $('[data-toggle=autostart]');
  startup.onchange = () => { silent.disabled = !startup.checked; };
  auto.onchange = limit.oninput = renderAutoHint;
  const controls = [...document.querySelectorAll('#modal-box [data-toggle]')].filter((box) => box !== auto);
  save.onclick = async () => {
    if (saving || (picker && !picker.path)) return;
    const nickname = $('#su-name').value.trim();
    const limitMB = Number(limit.value.trim());
    const move = picker?.path && picker.path !== pj.shareDir;
    if (!nickname) { err.textContent = '请输入用户名'; return; }
    if (!Number.isInteger(limitMB) || limitMB < 1 || limitMB > 1048576) { err.textContent = '请填写 1 至 1048576 之间的整数，单位为 MB'; return; }
    if (move && !await checkFolder(picker, pj.shareError ? '原来的文件夹现在打不开，里面的批注可能带不过去，同事那里有的以后会同步回来。'
      : '批注和版本记录会一起带过去，原来的文件夹留着不动。里面的文件不会搬，要接着分享的，请自己放进新文件夹的“分享”里。')) return;
    if (saving || !save.isConnected) return; // 确认的时候窗口已经关了
    const changes = controls.filter((box) => box.checked !== box.defaultChecked)
      .map((box) => ({ name: box.dataset.toggle, on: box.checked }));
    saving = save.disabled = true;
    let applied = false;
    try {
      const r = move ? await post(inP('/folder', pj.id), { dir: picker.path }) : {};
      applied = !!move;
      if (nickname !== S.me.name) { await post('/api/setup', { nickname }); applied = true; }
      if (auto.checked !== ab.on || limitMB !== ab.limitMB) {
        const body = { limitMB };
        if (auto.checked !== ab.on) body.on = auto.checked;
        await post(inP('/autobackup', pj.id), body);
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
