'use strict';

// ---------- 选择项目 ----------
// 打开网页先出现这个窗口，点顶栏的“添加”也是它。上面是已经加入的项目，从配置里来，马上就列得出；
// 下面是局域网里的其他项目，边找边加。选已经加入的就进去，选没加入的就地填加入码，也可以新建一个。
// 从邀请链接来的另有一页，直接显示要加入的那一个（openInvite）。
//
// 窗口开着时每秒问一次 /api/nearby。被问到，程序就知道有人在找，会马上在局域网里问一遍“谁在”。
// 窗口后面照常加载上次用的项目，进去时不用再等。

// 同一个标签页里刷新的不再问一遍，新开的标签页才问
let toPick = true; // 还要不要自动弹出来
try {
  toPick = !sessionStorage.getItem('opened');
  sessionStorage.setItem('opened', '1');
} catch { /* 隐私模式，每次都问 */ }

const NEAR = { searching: true, devices: 0, projects: [], mismatch: [] };
let near = NEAR;       // 附近的情况，上次问到的
let nearOrder = [];    // 附近的项目按找到的先后排：后来的接在后面，正要点的那一行不会跳走
let nearLoop = 0;
let pickSel = '';      // 选中的那一行：p:项目 是加入了的，n:标记 是附近的，invite 是邀请链接里的
let form = null;       // 正在填的加入或新建：{ kind, ref, code, name, picker, busy, previous, used }
let invite = null;     // 打开过的邀请：{ code, name, addr, from, state, online, why }
let newDraft = {};     // 新建时填了一半退回去的，再点“新建”还在

const picking = () => ['pick', 'create', 'invite'].includes(modalKind);
const pause = (ms) => new Promise((r) => { setTimeout(r, ms); });

// greet 在每次拿到状态以后看看要不要先选项目。一个项目都没有时必须选；
// 从文件链接、“N 条新提醒”打开的，先让他看要看的
function greet() {
  const must = !S.me.name || !S.project;
  if (S.perms.need || covered()) return; // 先问完系统权限
  openInvite();
  if (covered() || (!must && !toPick)) return;
  toPick = false;
  if (must || (!pendingLink && !pendingInbox && !pendingGone)) openPick();
}

// ---------- 附近的项目 ----------

async function askNear() {
  near = { ...NEAR, ...await api('/api/nearby') };
  const refs = near.projects.map((p) => p.ref);
  nearOrder = nearOrder.filter((x) => refs.includes(x) || x === form?.ref).concat(refs.filter((x) => !nearOrder.includes(x)));
}

async function watchNear() {
  const loop = ++nearLoop;
  while (loop === nearLoop && (modalKind === 'pick' || modalKind === 'invite')) {
    if (!document.hidden) {
      try { await askNear(); } catch { /* 程序没有回应，见 pickNotice */ }
      renderPick();
    }
    await pause(1000);
  }
}

const nameList = (names) => (names.length > 3 ? `${names.slice(0, 2).join('、')} 等 ${names.length} 人` : names.join('、'));

function joinedRow(p) {
  const online = p.online?.length ? p.online : near.projects.find((x) => x.id === p.id)?.online || [];
  const [who, state] = p.error ? ['共享文件夹打不开', 'warn'] : online.length ? [`${nameList(online)} 在线`, 'on']
    : [p.opening ? '正在打开…' : near.searching ? '正在找同事…' : '没有同事在线', ''];
  return { key: `p:${p.id}`, name: p.name, who, state, unread: p.unread, title: `进入「${p.name}」\n共享文件夹：${p.shareDir}` };
}

// 上次用的排第一，别的照原来的顺序
const joinedRows = () => [...activeProjects()].sort((a, b) => (b.id === pid) - (a.id === pid)).map(joinedRow);

function nearRows() {
  const rows = invite ? [{ key: 'invite', name: invite.name || '同事的项目', who: `${invite.from || '有人'} 邀请你加入`, state: 'on', title: '加入码已经在邀请链接里了，不用填' }] : [];
  for (const ref of nearOrder) {
    const p = near.projects.find((x) => x.ref === ref);
    // 正在填加入码时他们刚好都下线了，这一行留着：照样能加入，等他们上线再同步
    if (!p && ref !== form?.ref) continue;
    const { name, online, joined } = p || { name: form.name, online: [] };
    if (joined || (invite && name === invite.name && online.includes(invite.from))) continue;
    rows.push({ key: `n:${ref}`, name, who: online.length ? `${nameList(online)} 在线` : '现在没有人在线', state: online.length ? 'on' : '', title: `加入「${name}」，要填加入码` });
  }
  return rows;
}

// versionNote 说清楚版本不能互通时该谁更新。what 是更新以后才看得到的东西
function versionNote(m, what) {
  const who = m.name || '有一台电脑';
  const theirs = m.version ? ` ${m.version}` : '';
  return m.newer ? `${who} 用的是新版本${theirs}，你这台还是 ${S.version}，更新以后才看得到${what}。`
    : `${who} 用的还是旧版本${theirs}，和你这台（${S.version}）不能互通。请他更新，更新以后才看得到${what}。`;
}
const nearUpdate = () => (S.update?.ready && !updatingTo ? updateBtn(S.update, 'data-pk="update"') : '');

// lonely 是找不到同事时，能看出来的原因
function lonely() {
  if (!(S.addrs || []).length) return '这台电脑没有连上局域网，找不到同事。先连上 WiFi 或者插好网线。';
  if (S.perms?.items?.some((p) => p.id === 'network' && p.state === 'denied')) return '“本地网络”权限没开，找不到同事的电脑。';
  return '';
}

function nearNotes(rows) {
  const notes = near.mismatch.slice(0, 3).map((m) => `<p class="pk-warn">${esc(versionNote(m, '他的项目'))}${m.newer ? nearUpdate() : ''}</p>`);
  const why = lonely();
  if (why) notes.unshift(`<p class="pk-warn">${why}${why.includes('权限') ? btn('check-all', '权限', 'class="mini" data-pk="perms" title="看看怎么打开"') : ''}</p>`);
  else if (!rows.length && !near.searching && !near.mismatch.length) {
    notes.push(`<p>${near.devices ? `附近有 ${near.devices} 台电脑开着程序，${activeProjects().length ? '没有发现其他项目' : '他们还没有项目，你可以新建一个'}。`
      : '没有发现其他项目。对方要开着程序，并且和你在同一个局域网里。'}</p>`);
  }
  return notes.join('');
}

// pickNotice 是程序要说的话。这个窗口挡着页面顶上的提示条，第一次用时还关不掉，所以在窗口里也要看得到
function pickNotice() {
  if (updatingTo) return `<p>正在更新到 ${esc(updatingTo)}，程序会重启几秒钟，请稍候…</p>`;
  if (document.body.classList.contains('offline')) return '<p class="pk-warn">连不上程序，可能已经退出了。请重新打开“资产与审片”，这里会自动恢复。</p>';
  return S.notice ? `<p>${esc(S.notice)}${btn('check', '好的', 'class="mini" data-pk="notice" title="知道了，不再显示"')}</p>` : '';
}

// ---------- 窗口 ----------

// 第一次用要先填用户名。一个项目都还没有时一直能改，免得填错了要先进一个项目才改得了
const asksNick = () => !S.me.name || !activeProjects().length;
const nickHTML = () => (asksNick() ? `<div class="pf-line pk-nick"><label for="pk-nick">用户名</label><input type="text" id="pk-nick" maxlength="20" autocomplete="off" placeholder="同事看到的名字" value="${esc(S.me.name)}">
    <p class="error" id="pk-nick-err"></p></div>` : '');
const ipHTML = (label) => `<div class="pk-ip"><label for="pk-ip">${label}</label><input type="text" id="pk-ip" autocomplete="off" spellcheck="false" placeholder="例如 192.168.1.20" title="同事在自己的“设置”里看得到本机 IP">${btn('share', '连接', 'id="pk-connect" data-pk="connect" title="按 IP 连上对方的电脑"')}</div>
  <p class="pk-tip" id="pk-ip-note"></p>`;

function openPick() {
  form = null;
  near = { ...near, searching: true };
  const hello = !S.me.name;
  const link = pendingLink?.project; // 还没加入就点开了文件链接
  openModal('pick', `<h2>${hello ? '欢迎使用资产与审片' : '选择项目'}</h2>
    <div class="pk">
      ${hello ? '<p class="muted">视频留在各自电脑上，同事通过局域网直接看原片、写批注。</p>' : ''}
      ${link && !activeProjects().length ? `<p class="muted">要看的文件在项目「${esc(link)}」里，加入以后会自动打开。</p>` : ''}
      <div id="pk-notice" class="pk-notes"></div>
      ${nickHTML()}
      <div id="pk-mine-box"><div class="pk-head">已加入的项目</div><div class="pk-list" id="pk-mine"></div></div>
      <div class="pk-head"><span id="pk-near-title"></span><span id="pk-state" class="pk-state"></span></div>
      <div class="pk-list" id="pk-near-box"><div id="pk-near"></div><div id="pk-form" class="pf" hidden></div><div id="pk-rest"></div></div>
      <div id="pk-notes" class="pk-notes"></div>
      ${ipHTML('找不到同事的项目？填他的 IP')}
    </div>
    <div class="modal-actions">${btn('plus', '新建', 'id="pk-new" data-pk="new" title="新建一个项目，再请同事加入"')}<span class="spacer"></span>${btn('x', '关闭', 'id="pk-close" data-pk="close"')}</div>`, { dismiss: stepBack });
  $('#modal-box').onclick = onPickClick;
  pickSel = pendingLink ? `n:${pendingLink.ref}` : '';
  renderPick();
  watchNear();
  if (hello) $('#pk-nick').focus(); else focusPick();
}

// 附近的项目分两截放，展开的那一行后面接着表单。表单不跟着列表重画，正在填的才不会没了
function renderPick() {
  if (!S || heldIn('.pk')) return;
  if (modalKind === 'invite') { renderInvite(); return; }
  if (modalKind !== 'pick') return;
  const mine = joinedRows();
  const others = nearRows();
  put('#pk-notice', pickNotice());
  $('#pk-mine-box').hidden = !mine.length;
  put('#pk-mine', mine.map(rowHTML).join(''));
  const cut = form ? others.findIndex((r) => r.key === `n:${form.ref}`) + 1 : others.length;
  put('#pk-near', others.slice(0, cut).map(rowHTML).join(''));
  put('#pk-rest', others.slice(cut).map(rowHTML).join(''));
  $('#pk-form').hidden = !form;
  $('#pk-near-box').hidden = !others.length;
  $('#pk-near-title').textContent = mine.length ? '局域网里的其他项目' : '局域网里的项目';
  put('#pk-state', near.searching ? `${ico('spinner', 'spin')}正在查找…` : '');
  put('#pk-notes', nearNotes(others));
  $('#pk-new').classList.toggle('primary', !mine.length && !others.length);
  const last = mine[0];
  $('#pk-close').hidden = !last || !S.me.name;
  $('#pk-close').title = last ? `进入上次用的「${last.name}」` : '';
  const keys = [...mine, ...others].map((r) => r.key);
  markRow(keys.includes(pickSel) ? pickSel : keys[0] || '', keys.length > 0);
}

const rowHTML = (r) => `<button type="button" class="pk-row${form && r.key === `n:${form.ref}` ? ' open' : ''}" data-key="${esc(r.key)}" title="${esc(r.title)}">
    <span class="pk-name">${esc(r.name)}</span><span class="pk-who ${r.state}">${esc(r.who)}</span>${r.unread ? `<span class="badge">${r.unread > 99 ? '99+' : r.unread} 条新提醒</span>` : ''}
    <span class="pk-go">${r.key.startsWith('p:') ? `${ico('start')}<span>进入</span>` : `${ico('enter')}<span>加入</span>`}</span></button>`;

// put 换掉窗口里的一块，没变就不动。焦点在里面某一行上时，换完放回那一行
function put(sel, html) {
  const el = $(sel);
  if (!el || el.dataset.html === html) return;
  const key = el.contains(document.activeElement) && document.activeElement.dataset.key;
  el.innerHTML = html;
  el.dataset.html = html;
  if (key) rowEl(key)?.focus();
}

const rowEls = () => [...document.querySelectorAll('#modal-box .pk-row')];
const rowEl = (key) => rowEls().find((el) => el.dataset.key === key);
// markRow 选中一行：上下键从它开始走，Tab 只停在它上面。keep 为假时是还没有能选的，先不改主意（要看的那个项目可能马上就找到了）
function markRow(key, keep = true) {
  if (keep) pickSel = key;
  for (const el of rowEls()) {
    const on = el.dataset.key === key;
    el.classList.toggle('sel', on);
    el.tabIndex = on ? 0 : -1;
  }
}
// focusPick 把焦点放到选中的那一行，按回车就进去；还没有能选的，放在“新建”上
const focusPick = () => (rowEl(pickSel) || $('#pk-new')).focus();

// stepBack 是按 Esc、点窗口外面：一次退一层。退到最外面再退，就是进入上次用的项目；一个项目都没有时关不掉
function stepBack() {
  if (form?.busy) { toast('正在加入，请稍候'); return; }
  if (form && $('#pf-folder')?.hidden === false) { showFolder(false); return; }
  if (modalKind !== 'pick') { leaveForm(); return; }
  if (form) { closeJoin(); return; }
  if (activeProjects().length && S.me.name) closeModal();
}

// useNick 在往下走之前存好用户名，没填就请他填
async function useNick() {
  const input = $('#pk-nick'); // “新建”那一页没有，进去之前已经存好了
  if (!input || !asksNick()) return true;
  const err = $('#pk-nick-err');
  const nickname = input.value.trim();
  err.textContent = nickname ? '' : '先填一个用户名，同事看到的就是它';
  if (!nickname) { input.focus(); return false; }
  if (nickname === S.me.name) return true;
  try {
    await post('/api/setup', { nickname });
    S.me.name = nickname;
    return true;
  } catch (e) {
    showError(err, e);
    return false;
  }
}

async function chooseRow(key) {
  if (form?.busy) { toast('正在加入，请稍候'); return; }
  const modal = modalId;
  if (!await useNick() || modal !== modalId) return;
  const id = key.slice(2);
  if (key === 'invite') showInvite();
  else if (key.startsWith('p:')) await goProject(id);
  else if (form?.ref === id) closeJoin(); // 再点一次收起
  else openJoin(near.projects.find((p) => p.ref === id));
}

async function goProject(id) {
  closeModal();
  if (id !== pid || !S.project) await switchProject(id);
}

async function onPickClick(e) {
  const at = e.target.closest('[data-key], [data-pk]')?.dataset;
  if (!at) return;
  if (at.key) { await chooseRow(at.key); return; }
  const act = {
    new: async () => { const modal = modalId; if (await useNick() && modal === modalId) openCreate(); },
    close: closeModal,
    back: leaveForm,
    cancel: closeJoin,
    ok: () => submitForm(),
    folder: () => showFolder($('#pf-folder').hidden),
    again: () => { form.previous = ''; showFolder(true); },
    reuse: () => submitForm(form.previous),
    fresh: () => submitForm('', null, true),
    use: () => (form.used.have ? goProject(form.used.id) : submitForm('', form.used)),
    connect: connectIP,
    retry: () => seekInvite(),
    perms: () => { toPick = true; openPerms(); }, // 看完权限再回来接着选
    update: applyUpdate,
    notice: () => post('/api/notice/ok').then(refresh).catch((err) => tell(err.message)),
  }[at.pk];
  if (act && !(form?.busy && at.pk !== 'notice')) await act();
}

$('#modal-box').addEventListener('focusin', (e) => {
  const key = modalKind === 'pick' && e.target.closest('.pk-row')?.dataset.key;
  if (key) markRow(key);
});
$('#modal-box').addEventListener('keydown', (e) => {
  if (!picking() || composing(e)) return;
  const { id } = e.target;
  if (e.key === 'Enter') {
    if (e.target.matches('input[type=text]')) e.preventDefault(); // 焦点挪到按钮上以后，这一下回车不能又把按钮按了
    if (id === 'pk-nick') { if (modalKind === 'pick') focusPick(); else submitForm(); }
    else if (id === 'pk-ip') connectIP();
    else if (id === 'pf-name') $('#pf-code').focus();
    else if (id === 'pf-code') submitForm();
    return;
  }
  const step = { ArrowUp: -1, ArrowDown: 1 }[e.key];
  if (!step || modalKind !== 'pick' || e.target.closest('#pk-form')) return;
  const rows = rowEls();
  if (!rows.length) return;
  e.preventDefault();
  const now = Math.max(0, rows.findIndex((el) => el.dataset.key === pickSel));
  rows[e.target.closest('.pk-row') ? Math.max(0, Math.min(now + step, rows.length - 1)) : now].focus();
});

// connectIP 按 IP 连上一台电脑：自动找不到时用（不在一个网段、WiFi 屏蔽了）。连上以后他的项目自己会列出来
async function connectIP() {
  const input = $('#pk-ip');
  const note = $('#pk-ip-note');
  const button = $('#pk-connect');
  if (button.disabled) return;
  const modal = modalId;
  button.disabled = true;
  note.classList.remove('error');
  note.textContent = '正在连接…';
  try {
    const r = await post('/api/peers', { addr: input.value });
    await askNear();
    const said = whoIs(r);
    if (modal !== modalId) { toast(said.text); return; }
    input.value = '';
    note.textContent = said.text;
    if (modalKind === 'invite') seekInvite();
    if (said.key) pickSel = said.key;
    renderPick();
    if (said.key) focusPick();
  } catch (e) {
    note.classList.add('error');
    showError(note, e);
  } finally {
    button.disabled = false;
  }
}

// whoIs 说明刚连上的这台电脑有没有能加入的项目
function whoIs(r) {
  const who = `已连上 ${r.name || '对方'} 的电脑`;
  if (near.mismatch.some((m) => m.name === r.name && m.version === r.version)) return { text: `${who}，但版本不能互通，见上面的说明。` };
  const refs = (r.projects || []).map((p) => p.ref);
  const fresh = near.projects.find((p) => refs.includes(p.ref) && !p.joined);
  return fresh ? { text: `${who}，他的项目列在上面了。`, key: `n:${fresh.ref}` }
    : { text: `${who}。${refs.length ? '他的项目你都加入了' : '他还没有项目'}。` };
}

// ---------- 加入、新建共用的几项 ----------

const codeHTML = (value, hint, tip = '') => `<div class="pf-line"><label for="pf-code">项目加入码</label><input type="text" id="pf-code" maxlength="80" autocomplete="off" spellcheck="false" placeholder="${tip}" value="${esc(value)}">
    <p class="pk-tip">${hint}</p></div>`;
// 有资产库的，项目的文件夹由程序在「内部审片」里自动建，和项目同名，不用选。只写出来在哪
const previousHTML = (where, buttons) => `<div class="pf-box" id="pf-existing" hidden><p>${where}已经有这个项目的文件夹，多半是以前加入时留下的。沿用的话，里面的文件会重新共享给同项目的人，包括后来放进去的；直接放在这个文件夹里的，会移到“分享”里。</p>
    <p class="pf-path" id="pf-previous"></p>
    <div class="row">${buttons}${btn('folder', '沿用', 'data-pk="reuse" title="接着用原来的文件夹，里面的文件会重新共享"')}</div></div>`;
// 没有资产库的：共享文件夹平时只占一行，默认的位置就能用，点“更换”才展开
const folderHTML = (hint) => (S.home ? `<div class="pf-line"><span class="pf-label">共享文件夹</span><span class="pf-dir" id="pf-dir"></span>
    <p class="pk-tip">在资产库文件夹里自动建好。给同事看的文件放进“分享”子文件夹。${shareScope}</p></div>
  ${previousHTML('「内部审片」里', btn('plus', '另建', 'id="pf-again" data-pk="fresh" title="原来的文件夹留着不动，另外建一个新的"'))}` : `<div class="pf-line"><span class="pf-label">共享文件夹</span><span class="pf-dir" id="pf-dir"></span>${btn('swap', '更换', 'class="mini" id="pf-change" data-pk="folder" title="换个位置放共享文件夹"')}
    <p class="pk-tip">给同事看的文件放进“分享”子文件夹。${shareScope}${hint}</p></div>
  <div id="pf-folder" hidden>${pickerHTML('pf-picker')}
    <label class="toggle" title="取消勾选就直接用选中的文件夹"><input type="checkbox" id="pf-new" checked><span>在这里新建文件夹</span></label></div>
  ${previousHTML('这个位置', btn('swap', '重选', 'id="pf-again" data-pk="again" title="换个位置放共享文件夹"'))}`);

// mountForm 开始填一份。上一份还没回来的结果，靠 form 换了人认出来丢掉
function mountForm(f) {
  form = f;
  f.previous = '';
  if (S.home) { // 位置是定好的，不用选
    const path = `${S.home}${S.home.includes('\\') ? '\\' : '/'}内部审片`;
    f.picker = { path, roots: [{ label: '内部审片', path }] };
    renderForm();
    return;
  }
  f.picker = mountPicker('pf-picker', parentDir(activeProjects().at(-1)?.shareDir), $('#pf-err')); // 默认放在上一个项目旁边
  f.picker.onpick = () => {
    if (form !== f) return;
    if (!f.picker.path && f.picker.failed) showFolder(true); // 默认的位置打不开，要他自己选
    f.previous = '';
    renderForm();
  };
  $('#pf-new').onchange = f.picker.onpick;
  renderForm();
}

// folderName 是新建出来的文件夹叫什么，不能用的字符程序会换成下划线
const folderName = (name) => name.replace(/[\\/:*?"<>|]/g, '_').replace(/[. ]+$/, '') || '项目名称';

// shortPath 把路径写成“桌面/审片/LAX43”这样，开头是选择器上那几个位置的名字
function shortPath(path, roots) {
  const under = (r) => path === r.path || path.startsWith(r.path.replace(/[\\/]$/, '') + (path.includes('\\') ? '\\' : '/'));
  const root = roots.filter(under).sort((a, b) => b.path.length - a.path.length)[0];
  return root ? (root.label + path.slice(root.path.replace(/[\\/]$/, '').length)).replace(/[\\/]$/, '') : path;
}

// makesFolder：是新建一个和项目同名的文件夹，还是直接用选中的
const makesFolder = () => !!S.home || $('#pf-new').checked;

function renderForm() {
  const f = form;
  if (!f?.picker) return;
  const { path, roots } = f.picker;
  const name = f.used?.name || (f.kind === 'create' ? $('#pf-name').value.trim() : f.name);
  const sep = path.includes('\\') ? '\\' : '/';
  const dir = path && makesFolder() ? `${path.endsWith(sep) ? path : path + sep}${folderName(name)}` : path;
  $('#pf-dir').innerHTML = dir ? `<bdi>${esc(shortPath(dir, roots))}</bdi>` : f.picker.failed ? '请选一个位置' : '正在读取…';
  $('#pf-dir').title = dir;
  $('#pf-existing').hidden = !f.previous;
  $('#pf-previous').textContent = f.previous;
  const doing = f.kind === 'create' ? '新建' : '加入';
  const ok = $('#pf-ok');
  ok.disabled = !!(f.busy || f.previous || f.used || !path || (f.kind === 'invite' && invite?.state !== 'found'));
  setBtn(ok, f.busy ? 'clock' : f.kind === 'create' ? 'plus' : 'enter', f.busy ? '等待' : doing);
}

function showFolder(on) {
  if (S.home) return;
  $('#pf-folder').hidden = !on;
  renderForm();
  if (on) $('#pf-folder').scrollIntoView({ block: 'nearest' });
  (on ? $('#pf-picker [tabindex]') || $('#pf-folder') : $('#pf-change')).focus();
}

// submitForm 加入或新建。reuse 是确认过要沿用的旧文件夹；other 是新建时发现码是别人的，改成加入它；fresh 是不沿用，另外建一个
async function submitForm(reuse = '', other = null, fresh = false) {
  const f = form;
  if (!f || f.busy || (!reuse && !other && !fresh && $('#pf-ok').disabled)) return;
  const modal = modalId;
  const err = $('#pf-err');
  const need = (sel, text) => { err.textContent = text; $(sel).focus(); };
  const creating = f.kind === 'create' && !other;
  const code = f.code ?? $('#pf-code').value.trim();
  const name = other?.name || (creating ? $('#pf-name').value.trim() : f.name);
  if (creating && !name) { need('#pf-name', '给项目起个名称'); return; }
  if (!code) { need('#pf-code', creating ? '自己定一个加入码，同事靠它加入' : '填上加入码'); return; }
  const newFolder = !reuse && makesFolder();
  f.busy = true; // 从这里起再点就不算了，不然会加两次
  const here = () => modal === modalId && form === f; // 确认、存用户名的时候窗口可能已经关了
  if (!((reuse || newFolder || await checkFolder(f.picker)) && here() && await useNick() && here())) {
    f.busy = false;
    return;
  }
  err.textContent = '';
  renderForm();
  let r;
  try {
    r = await post('/api/projects', { code, name, dir: reuse || f.picker.path, newFolder, join: !creating, ref: f.ref, ...(fresh && { fresh }) });
  } catch (e) {
    f.busy = false;
    if (!here()) { tell(e.message); return; }
    await whyNot(f, e, code);
    return;
  }
  if (f.kind === 'invite' || invite?.code === code) invite = null;
  newDraft = {};
  const mine = here();
  if (mine) closeModal();
  if (form === f) form = null; // 留着的话还算在忙，下一个邀请链接就打不开了
  // 等结果的时候窗口已经关了：不把他从正在看的地方拉走，只多出一个标签页
  if (!mine || !await switchProject(r.id)) await refresh();
  if (creating && pid === r.id) { enteredAt = 0; renderVideos(); } // 刚新建的不会有同事，马上说接下来做什么
  if (r.note) tell(r.note);
  toast(`已${creating ? '新建' : '加入'}项目「${projectName(r.id) || name}」`);
  if (mine && S.project?.id === r.id) startTour(!creating);
}

// whyNot 说明没加成的原因。文件夹的问题就展开选择器，码的问题就回到加入码上
async function whyNot(f, e, code) {
  const err = $('#pf-err');
  if (e.status === 412) { // 这里有这个项目以前的文件夹，路径在错误里
    f.previous = e.message;
    renderForm();
    $('#pf-existing').scrollIntoView({ block: 'nearest' });
    $('#pf-again').focus();
    return;
  }
  renderForm();
  err.textContent = e.message;
  if (f.kind === 'create' && (e.status === 409 || /已经在这个项目里/.test(e.message))) { // 码已经有人在用，或者自己就在这个项目里
    try {
      const used = await post('/api/projects/find', { code });
      if (form !== f || (!used.have && !used.members?.length)) return;
      err.textContent = '';
      f.used = used;
      renderForm();
      put('#pf-used', `<p>${used.have ? `你已经在「<b>${esc(used.name)}</b>」里了。` : `这个加入码是「<b>${esc(used.name)}</b>」的，${esc(nameList(used.members))} 在线。`}${used.have ? '' : '要加入它就点“加入”；'}要新建的话，换一个加入码。</p>
        ${used.have ? btn('start', '进入', 'data-pk="use"') : btn('enter', '加入', 'data-pk="use" title="加入这个项目"')}`);
      $('#pf-used').hidden = false;
    } catch { /* 原因已经写着了 */ }
    return;
  }
  if (/^加入码/.test(e.message) && f.code === undefined) $('#pf-code').select();
  else if (/文件夹/.test(e.message)) showFolder(true);
}

// ---------- 就地加入、新建 ----------

function openJoin(p) {
  if (!p) return;
  const box = $('#pk-form');
  const who = p.online.length ? esc(nameList(p.online)) : '同事';
  box.innerHTML = `${codeHTML('', `请 ${who} 发邀请链接给你，点开就不用填；也可以问他要加入码。`)}${folderHTML('只是来看片的，不用改。')}
    <div class="pf-acts"><span class="error" id="pf-err"></span>${btn('x', '取消', 'data-pk="cancel"')}${btn('enter', '加入', 'class="primary" id="pf-ok" data-pk="ok"')}</div>`;
  mountForm({ kind: 'join', ref: p.ref, name: p.name });
  pickSel = `n:${p.ref}`;
  renderPick();
  $('#pf-code').focus();
}

function closeJoin() {
  form = null;
  $('#pk-form').innerHTML = '';
  renderPick();
  focusPick();
}

function openCreate() {
  form = null;
  const { name = '', code = '' } = newDraft;
  openModal('create', `<h2>新建项目</h2>
    <div class="pk pf">
      <div class="pf-line"><label for="pf-name">项目名称</label><input type="text" id="pf-name" maxlength="40" autocomplete="off" placeholder="例如 LAX43" value="${esc(name)}"><p class="pk-tip">同一局域网里使用本程序的人能看到项目名。建议用项目代号。</p></div>
      ${codeHTML(code, '由你设置，至少 6 个字符，可用汉字、字母或数字。请选不易猜到的组合。创建后不能修改，同事凭此码加入。')}
      <div class="pf-box" id="pf-used" hidden></div>
      ${folderHTML('')}
    </div>
    <div class="modal-actions"><span class="error" id="pf-err"></span>${btn('back', '返回', 'data-pk="back"')}${btn('plus', '新建', 'class="primary" id="pf-ok" data-pk="ok"')}</div>`, { dismiss: stepBack });
  $('#modal-box').onclick = onPickClick;
  mountForm({ kind: 'create' });
  const typed = () => { newDraft = { name: $('#pf-name').value, code: $('#pf-code').value }; renderForm(); };
  $('#pf-name').addEventListener('input', typed);
  $('#pf-code').addEventListener('input', () => {
    if (form?.used) { form.used = null; $('#pf-used').hidden = true; } // 换了码，刚才查到的不算数了
    typed();
  });
  $(name ? '#pf-code' : '#pf-name').focus();
}

// leaveForm 从新建、邀请回到选项目
function leaveForm() {
  openPick();
}

// ---------- 从邀请链接来的 ----------

// openInvite 打开了邀请链接：直接显示要加入的那一个。开着别的窗口时等它关了再说
function openInvite() {
  if (!pendingInvite || !S?.me || S.perms.need || dialog || form?.busy || (modalKind && !picking())) return;
  invite = { ...pendingInvite, online: [] };
  pendingInvite = null;
  toPick = false;
  showInvite();
}

function showInvite() {
  const iv = invite;
  form = null;
  openModal('invite', `<h2>${S.me.name ? '加入项目' : '欢迎使用资产与审片'}</h2>
    <div class="pk pf">
      <p class="iv-who">${iv.from ? `<b>${esc(iv.from)}</b> 邀请你加入` : '你收到的邀请：加入'}「<b id="iv-name"></b>」</p>
      <div id="pk-notice" class="pk-notes"></div>
      <div id="iv-state" role="status"></div>
      <div id="iv-ip" hidden>${ipHTML('他的 IP')}</div>
      ${nickHTML()}
      ${folderHTML('只是来看片的，不用改。')}
    </div>
    <div class="modal-actions"><span class="error" id="pf-err"></span>${btn('back', '返回', 'data-pk="back" title="先不加入，看看别的项目"')}${btn('enter', '加入', 'class="primary" id="pf-ok" data-pk="ok"')}</div>`, { dismiss: stepBack });
  $('#modal-box').onclick = onPickClick;
  mountForm({ kind: 'invite', code: iv.code, name: iv.name });
  if (!S.me.name) $('#pk-nick').focus();
  seekInvite();
  watchNear();
}

// seekInvite 按邀请里的加入码找在线的人，addr 是邀请人的地址，自动发现不灵时靠它连上。
// 两边刚打开程序时要过几秒才连得上，先多试一阵，别急着说找不到
async function seekInvite() {
  const iv = invite;
  const modal = modalId;
  const seq = iv.seq = (iv.seq || 0) + 1;
  const stale = () => modal !== modalId || invite !== iv || iv.seq !== seq;
  const until = Date.now() + 20000;
  Object.assign(iv, { state: 'seek', why: '' });
  for (;;) {
    renderPick();
    let r;
    try { r = await post('/api/projects/find', { code: iv.code, addr: iv.addr }); } catch (e) {
      if (!stale()) Object.assign(iv, { state: 'lost', why: e.offline ? e.message : `这个邀请链接不对：${e.message}。请 ${iv.from || '对方'} 重新发一个。` });
      break;
    }
    if (stale()) return;
    if (r.have) {
      invite = null;
      closeModal();
      toast(`你已经在项目「${r.name}」里了`);
      await switchProject(r.id);
      return;
    }
    if (r.members?.length) {
      Object.assign(iv, { state: 'found', online: r.members, name: r.name || iv.name });
      if (form?.kind === 'invite') form.name = iv.name; // 发出链接以后改过名的，用现在的
      break;
    }
    if (Date.now() >= until) { iv.state = 'lost'; break; }
    await pause(2000);
    if (stale()) return;
  }
  if (stale()) return;
  renderPick();
  if (iv.state === 'found' && document.activeElement === $('#modal-box')) $('#pf-ok').focus();
}

// inviteWhy 是连不上邀请人时，能看出来的原因和怎么办
function inviteWhy(iv) {
  const who = iv.from || '对方';
  const odd = near.mismatch.find((m) => (iv.from ? m.name === iv.from : near.devices === near.mismatch.length));
  if (odd) return esc(versionNote(odd, '他的项目')) + (odd.newer ? nearUpdate() : '');
  return lonely() || `连不上 ${esc(who)} 的电脑。请确认他开着“资产与审片”，你们连的是同一个网络，再点“重试”。还是不行的话，请他在“设置”里看一下本机 IP，填在下面。`;
}

function renderInvite() {
  const iv = invite;
  if (!iv) return;
  // 找不到以后他又出现在附近了，不用等人来点“重试”
  const back = near.projects.find((p) => !p.joined && p.name === iv.name && p.online.length);
  if (iv.state === 'lost' && back && iv.tried !== back.ref) { iv.tried = back.ref; seekInvite(); return; }
  put('#pk-notice', pickNotice());
  $('#iv-name').textContent = iv.name || '同事的项目';
  put('#iv-state', iv.state === 'found' ? `<p class="pk-who on">${esc(nameList(iv.online))} 在线。核对一下是不是你要加入的项目，再点“加入”。</p>`
    : iv.state === 'lost' ? `<div class="pf-box"><p>${iv.why ? esc(iv.why) : inviteWhy(iv)}</p>${btn('retry', '重试', 'data-pk="retry" title="再找一次在线的同事"')}</div>`
      : `<p class="pk-state">${ico('spinner', 'spin')}正在连接 ${esc(iv.from || '对方')} 的电脑…</p>`);
  $('#iv-ip').hidden = iv.state !== 'lost';
  renderForm();
}

$('#btn-add').onclick = () => S?.me && openPick();
