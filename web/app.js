'use strict';

const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

// rawApi 发一个请求，读完回应。每个请求都带上 X-LanFrame：程序只认带着它的修改请求，别的网页和程序加不上（见 server.go 的 ownPageOnly）。
// 网页还开着、电脑上的程序却退出了时，浏览器只会说 Failed to fetch，这里换成看得懂的话
async function rawApi(path, opts = {}) {
  try {
    const r = await fetch(path, { ...opts, headers: { 'X-LanFrame': '1', ...opts.headers } });
    return { ok: r.ok, status: r.status, text: await r.text() };
  } catch (e) {
    if (opts.signal?.aborted) throw e; // 自己取消的
    throw Object.assign(new Error('连不上程序，请确认“资产与审片”还开着。写的内容还在，打开后再试一次'), { offline: true });
  }
}
async function api(path, opts) {
  const { ok, status, text } = await rawApi(path, opts);
  if (!ok) throw Object.assign(new Error(readable(status, text.trim())), { status });
  return text ? JSON.parse(text) : null;
}
// 程序自己的错误都是中文。没有中文的是标准库的默认回应（比如 404 page not found），不拿给用户看。
// 412 是例外：正文是原来那个文件夹的路径，见 projects.js
const readable = (status, text) => (status === 412 || /[\u4e00-\u9fff]/.test(text) ? text : '没有成功，请刷新页面再试');
const post = (path, body) => api(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body ?? {}) });

// 每个项目各有自己的接口，inP 是正在看的项目里的（见 projects.js）
let pid = '';
try { pid = localStorage.getItem('project') || ''; } catch { /* 存不了就从第一个项目开始 */ }
const inP = (path, project = pid) => `/api/p/${project}${path}`;

const video = $('#video');   // 视频；音频也用它播放
const still = $('#still');   // 图片
const waveCv = $('#wave');   // 音频的波形
const overlay = $('#overlay');
const octx = overlay.getContext('2d');

let S = null;           // /api/state 的结果
let cur = null;         // 当前视频
let anns = { items: [], deleted: [] };
let annVersion = null;
let frame = 0;
let focused = null;     // 选中的批注：暂停在它那一帧时显示它的标注
let editor = null;      // 正在写或修改的批注
let videoOffline = false; // 取不到文件：对方不在线、文件没了，取得到以后自动重新加载
let lastListKey = '';
let modalKind = null;   // 开着哪个窗口，没有时是 null
let modalId = 0;        // 每开、关一次窗口加一，异步操作用它判断窗口还是不是原来那个

// ---------- 小工具 ----------
const shareScope = '项目成员可以浏览和备份整个共享文件夹中的普通文件，请勿放入私人文件。';

// 扫描、界面图标与帮助使用同一份格式清单。
const formats = (kind) => (S.formats[kind] || []).join('、').toUpperCase();
const kindOf = (name) => {
  const ext = (String(name).match(/\.([^.]+)$/)?.[1] || '').toLowerCase();
  return Object.keys(S.formats).find((k) => S.formats[k].includes(ext)) || 'video';
};
const NOUN = { video: '视频', image: '图片', audio: '音频' };
// 类型是同事的程序报来的，只认这三种，别的按文件名算
const kindOfV = (v) => (Object.hasOwn(NOUN, v?.kind || '') ? v.kind : kindOf(v?.name || ''));
const KIND_ICON = { video: 'film', image: 'image', audio: 'music' };
const noun = (v = cur) => NOUN[kindOfV(v)];

// 帧：视频按帧率；音频没有帧，按 1/100 秒算（批注的 frame 存的是百分之一秒）；图片没有时间，帧号一直是 0
const AUDIO_FPS = 100;
const fps = () => (cur?.kind === 'audio' ? AUDIO_FPS : cur?.kind === 'image' ? 1 : cur && cur.fps > 0 ? cur.fps : 25);
const totalFrames = () => (cur?.kind === 'image' ? 0 : cur?.frames || Math.round((video.duration || 0) * fps()));
const pad2 = (n) => String(n).padStart(2, '0');
// 时间码：视频是 时:分:秒:帧；音频是 时:分:秒.百分之一秒；图片没有
function tc(f, kind = cur?.kind, rate = fps()) {
  if (kind === 'image') return '';
  if (kind === 'audio') {
    const s = Math.floor(f / AUDIO_FPS);
    return `${[Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60].map(pad2).join(':')}.${pad2(f % AUDIO_FPS)}`;
  }
  const r = Math.round(rate);
  const s = Math.floor(f / r);
  return [Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60, f % r].map(pad2).join(':');
}
const fmtBytes = (n) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : n >= 1024 ? `${Math.round(n / 1024)} KB` : `${n} B`);
// 不是今年的带上年份
function fmtTime(ms) {
  const d = new Date(ms);
  const year = d.getFullYear() === new Date().getFullYear() ? '' : `${d.getFullYear()}-`;
  return `${year}${d.getMonth() + 1}-${d.getDate()} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}
const round4 = (x) => Math.round(Math.min(1, Math.max(0, x)) * 10000) / 10000;
// 常用操作用图标配简短文字，图标在 index.html 的 <symbol> 里；完整意思写在 title 里
// 写成和 innerHTML 读回来一样的形式（</use> 闭合、class 没有多余空格），比较 innerHTML 时才不会每次轮询都重画
const ico = (name, cls = '') => `<svg class="${cls ? `ico ${cls}` : 'ico'}"><use href="#i-${name}"></use></svg>`;
const btn = (icon, text, attrs = '') => `<button ${attrs}>${ico(icon)}<span>${text}</span></button>`;
function setBtn(el, icon, text) {
  const html = `${ico(icon)}<span>${text}</span>`;
  if (el.innerHTML !== html) el.innerHTML = html;
}

// heldIn：鼠标正按在 sel 里面，还没松开。这时把列表重画了，松手时那一行已经不是原来的，这一下就白点了，
// 所以会自己重画的列表都先看它。click 比 pointerup 后到，要等点击的处理都做完
let held = null;
document.addEventListener('pointerdown', (e) => { held = e.target; }, true);
document.addEventListener('click', () => { held = null; }, true);
for (const type of ['pointerup', 'pointercancel']) document.addEventListener(type, () => setTimeout(() => { held = null; }), true);
const heldIn = (sel) => !!held?.closest?.(sel);

// present：有人正用着这个网页：窗口在最前面，一分钟里动过鼠标、键盘，或者正在播放。
// 开着网页去吃饭、去用别的软件都不算，这时来的提醒由程序弹系统通知，也不能算看过
let activeAt = Date.now();
for (const type of ['pointermove', 'pointerdown', 'keydown', 'wheel']) document.addEventListener(type, () => { activeAt = Date.now(); }, { capture: true, passive: true });
const present = () => !document.hidden && document.hasFocus() && (Date.now() - activeAt < 60000 || !video.paused);

// ---------- 成员 ----------
// 一台电脑就是一个人。S.people 是程序给的成员目录：见过的同事、批注里出现过的人（不含自己）。
let peopleById = new Map();
let dupNames = new Set(); // 重名的用户名：显示时带上设备码区分
let namesKey = '';        // 有人改了名字时，批注列表要重画

function indexPeople() {
  peopleById = new Map((S.people || []).map((p) => [p.id, p]));
  const key = JSON.stringify([S.me.name, (S.people || []).map((p) => `${p.id}:${p.name}`).sort()]);
  if (namesKey && key !== namesKey && cur) setTimeout(renderComments);
  namesKey = key;
  const seen = new Set([S.me.name]);
  dupNames = new Set();
  for (const p of S.people || []) {
    if (seen.has(p.name)) dupNames.add(p.name);
    seen.add(p.name);
  }
}
// rawName 是这个人现在的用户名（改过名的，旧批注也显示新名字）
const rawName = (id, fallback) => (id === S.me.id ? S.me.name : peopleById.get(id)?.name || (S.peers || []).find((p) => p.id === id)?.name || fallback || '');
// personName 是显示用的名字：重名时后面带设备码前四位，比如"张三（3F9A）"
function personName(id, fallback) {
  const name = rawName(id, fallback);
  const code = id === S.me.id ? S.me.code : peopleById.get(id)?.code;
  return dupNames.has(name) && code ? `${name}（${code.slice(0, 4)}）` : name;
}
const nameOf = (id, fallback) => (id === S.me.id ? `${personName(id)}（我）` : personName(id, fallback));

function fmtAgo(ms) {
  const m = Math.floor((Date.now() - ms) / 60000);
  if (m < 1) return '刚刚';
  if (m < 60) return `${m} 分钟前`;
  if (m < 24 * 60) return `${Math.floor(m / 60)} 小时前`;
  return fmtTime(ms);
}
const myAddrs = () => (S.addrs || []).map((a) => `<code>http://${esc(a)}:${S.port}</code>`).join(' ') || '（没有检测到局域网地址）';

// ---------- 状态轮询 ----------

let stateSeq = 0, appliedState = 0;
let stateFails = 0; // 连续几次没取到状态

// renderOffline：自己电脑上的程序退出以后，网页看上去还是好好的，其实不再更新了，要说出来。
// 偶尔一次取不到不算，点了“更新”正在重启的那几秒也不算。在别的标签页、系统弹窗里点的更新，
// 这边只知道重启之前正在更新（applying），等一分钟还没回来再说
function renderOffline() {
  const off = !updatingTo && stateFails >= (S?.update?.applying ? 30 : 3);
  $('#offline-bar').hidden = !off;
  document.body.classList.toggle('offline', off);
  renderPick(); // 选项目的窗口挡着顶上的红条，里面也写一句
}

// renderNotice 显示程序要告诉用户的话，点“好的”才收起。和项目无关的（比如设置文件坏了、换了新身份）先说，
// 再说正在看的项目的（比如批注记录坏了，已经用上一份恢复）
let noticeOk = ''; // 点“好的”时告诉程序：看到的是哪一句
function renderNotice() {
  const text = S.notice || S.project?.notice || draftNotice;
  noticeOk = S.notice ? '/api/notice/ok' : S.project?.notice ? inP('/notice/ok') : '';
  $('#notice-bar').hidden = !text;
  if ($('#notice-text').textContent !== text) $('#notice-text').textContent = text;
}
// renderProjectBars 是顶部只和正在看的项目有关的几条。换标签页时跟着换，上一个项目的不能留在新项目上面
function renderProjectBars() {
  renderNotice();
  renderGone();
  const why = S.shareError || '';
  $('#share-error').hidden = !why;
  if (why) setBtn($('#btn-share-change'), 'swap', S.home ? '指定' : '更换'); // 有资产库的，位置是定好的，只在找不到时重新指定
  if ($('#share-error-text').textContent !== why) $('#share-error-text').textContent = why;
  if (!S.project) $('#auto-bar').hidden = true; // 有项目时见 renderDownloads
}
$('#btn-notice').onclick = async () => {
  try {
    if (!noticeOk) { draftNotice = ''; renderNotice(); return; }
    await post(noticeOk);
    await refresh();
  } catch (e) { tell(e.message); }
};

// 标签页标题带上所有项目的未读数，切到别的标签页时也看得到
function renderPageTitle() {
  const n = S.projects.reduce((sum, p) => sum + (p.unread || 0), 0);
  document.title = `${n ? `(${n > 99 ? '99+' : n}) ` : ''}资产与审片`;
}

async function refresh() {
  const seq = ++stateSeq;
  const asked = pid;
  const view = viewQuery();
  const watched = present(); // 程序照这个决定由谁来说新提醒，网页也要照同一个，不能两边都不说
  let s;
  try { s = await api(`/api/state?p=${pid}${document.hidden ? '' : '&v=1'}${watched ? '&f=1' : ''}${modalKind === 'setup' ? '' : '&brief=1'}${view}`); } catch {
    if (seq > appliedState) stateFails++;
    renderOffline();
    return;
  }
  stateFails = 0;
  renderOffline();
  // 只丢弃比已显示结果更早的响应。请求慢于轮询间隔时，仍能持续显示更新。
  if (asked !== pid || view !== viewQuery() || seq <= appliedState) return;
  appliedState = seq;
  if (!s.project && pid) enterProject(''); // 问的时候换了标签页
  if (s.project && s.project.id !== pid) enterProject(s.project.id); // 第一次打开，或者正在看的项目已退出
  setState({ ...s, watched });
  renderTabs();
  renderPageTitle();
  renderProjectBars();
  if (renderUpdate()) return;
  renderPick();
  if (!s.me.name || !s.project) {
    if (cur) leaveVideo();
    renderVideos();
    if (modalKind === 'perms') pollPerms();
    else if (!modalKind && S.perms.need) openPerms();
    greet();
    return;
  }
  indexPeople();
  $('#me').textContent = personName(s.me.id);
  $('#me').title = `设备码 ${s.me.code}，重名时用来区分`;
  renderPermBar();
  greet();
  urgeUpdate();
  renderUpdateSettings();
  renderSetupProjects();
  renderVideos();
  renderDownloads();
  checkInbox();
  if (modalKind === 'people') renderPeopleList();
  tryOpenLink();
  tryOpenGone();
  showBrand();
  resumeView();
  autoStartTour();
  followCurrent();
  retryImages();
  if (cur && S.annVersion !== annVersion) await loadAnns();
}

// setState 记下程序的状态。正在看的项目的东西（列表、成员、批注数……）直接放在 S 上，名称、加入码这些在 S.project 里
function setState(s) {
  const p = s.project || {};
  S = {
    ...s, mine: p.mine || [], peers: p.peers || [], people: p.people || [], counts: p.counts || {},
    annVersion: p.annVersion, shareError: p.shareError,
    unopened: new Map(Object.entries(p.unopened || {}).map(([id, fps]) => [id, new Set(fps)])), // 同事新放的、还没打开过的
  };
}

// sourceOnline 判断现在能不能播放：自己有、原主人在线，或者有人（包括本机）存着备份在线。
// 备份版是原主人那边已经没有的，他在不在线都没用，要看存备份的人
function sourceOnline(fp) {
  const ok = (v, online) => v.fp === fp && ((online && !v.missing && !v.backup) || v.holders?.length);
  if ((S.mine || []).some((v) => ok(v, true))) return true;
  return (S.peers || []).some((p) => (p.videos || []).some((v) => ok(v, p.online)));
}

// ---------- 弹窗 ----------
// 两层：窗口（#modal，同时只有一个），和叠在上面的确认、提示（#dialog）。
// 上面一层开着时，下面的点不到，Tab 也走不过去；关掉以后焦点回到原来的地方。

let modalOpts = {};
let modalBack = null;          // 打开窗口之前焦点在哪
let modalTouched = new Set();  // 窗口里用户动过的输入框、勾选框
let dialog = null;             // 正在显示的确认或提示：{ html, resolve, back }
const dialogQueue = [];        // 一次只显示一个，几个一起来的排队

// covered：页面正被窗口或确认盖着。快捷键不响应，引导、更新提醒这些自动出现的也先等一等
const covered = () => !!(modalKind || dialog);

function syncLayers() {
  document.querySelectorAll('body > :not(script, #dialog, #toast)').forEach((el) => {
    el.inert = el.id === 'modal' ? !!dialog : covered();
  });
}
function giveBack(el) {
  const to = el?.isConnected && el !== document.body ? el : modalKind ? $('#modal-box') : null;
  to?.focus({ preventScroll: true });
}

// openModal 打开一个窗口，已经开着的会被顶掉。opts 都可以不给：
//   required   必填的窗口，按 Esc、点外面都关不掉
//   dirty()    有没有还没保存的东西，有就先问一句再关。不给时看输入框、勾选框改过没有
//   dismiss()  按 Esc、点外面时做什么，不给就是关掉
function openModal(kind, html, opts = {}) {
  if (!modalKind) modalBack = document.activeElement;
  modalId++;
  modalKind = kind;
  modalOpts = opts;
  modalTouched = new Set();
  const box = $('#modal-box');
  box.onclick = null;
  box.onchange = null;
  box.classList.toggle('wide', kind === 'files' || kind === 'downloads' || kind === 'setup');
  box.classList.toggle('full', kind === 'shot');
  box.innerHTML = html;
  box.scrollTop = 0;
  $('#modal').hidden = false;
  syncLayers();
  if (dialog) dialog.back = box; else box.focus();
}
function closeModal() {
  if (!modalKind) return;
  modalId++;
  modalKind = null;
  $('#modal').hidden = true;
  syncLayers();
  if (!dialog) giveBack(modalBack);
  modalBack = null;
}

// formDirty：窗口里有没有用户改过、和打开时不一样的地方。程序自己填进去的不算
$('#modal-box').addEventListener('input', (e) => modalTouched.add(e.target));
function formDirty() {
  return [...modalTouched].some((el) => {
    if (!el.isConnected) return false;
    if (el.type === 'checkbox' || el.type === 'radio') return el.checked !== el.defaultChecked;
    if (el.options) return el.selectedIndex !== Math.max(0, [...el.options].findIndex((o) => o.defaultSelected));
    return el.value !== el.defaultValue;
  });
}

const modalDirty = () => !!modalKind && (modalOpts.dirty || formDirty)();

// dismissModal 是按 Esc、点窗口外面：不是明确要关，所以有没保存的东西时先问一句
async function dismissModal() {
  if (!modalKind || modalOpts.required) return;
  if (modalOpts.dismiss) { modalOpts.dismiss(); return; }
  const id = modalId;
  if (modalDirty() && !await askConfirm('放弃没保存的内容？', '关掉窗口以后，刚才填的、改的都不会保留。', '放弃', 'x')) return;
  if (id === modalId) closeModal();
}

function showDialog(html) {
  return new Promise((resolve) => {
    dialogQueue.push({ html, resolve });
    if (!dialog) nextDialog();
  });
}
function nextDialog() {
  const back = dialog ? dialog.back : document.activeElement;
  dialog = dialogQueue.shift() || null;
  $('#dialog').hidden = !dialog;
  syncLayers();
  if (!dialog) { giveBack(back); return; }
  dialog.back = back;
  $('#dialog-box').innerHTML = dialog.html;
  $('#dialog-box [data-focus]').focus();
}
function closeDialog(ok = false) {
  const d = dialog;
  if (!d) return;
  nextDialog();
  d.resolve(ok);
}

// askConfirm 是程序自己的确认窗口：点确认返回 true，点取消、按 Esc、点外面返回 false。
// 焦点放在“取消”上，顺手按回车不会真的删掉东西
// warn 是要特别提醒的话，放在前面；keep 为真时不同意的按钮叫“保留”，问的就是“取消……”的时候用，免得两个取消分不清
function askConfirm(title, body, okText, okIcon = 'trash', okTitle = '', { warn = '', keep = false } = {}) {
  const style = ['trash', 'x', 'clear'].includes(okIcon) ? 'danger-solid' : 'primary';
  return showDialog(`<h2>${esc(title)}</h2>${warn ? `<p class="confirm-body warn">${esc(warn)}</p>` : ''}<p class="confirm-body">${esc(body)}</p>
    <div class="modal-actions">${keep ? btn('save', '保留', 'data-dialog="no" data-focus') : btn('x', '取消', 'data-dialog="no" data-focus')}${btn(okIcon, esc(okText), `class="${style}" data-dialog="yes" title="${esc(okTitle || okText)}"`)}</div>`);
}

// tell 告诉用户一件事，点“好的”关掉。不用浏览器自带的提示框：它弹着的时候整个网页都停住
const tell = (text) => showDialog(`<p class="confirm-body tell">${esc(text)}</p>
  <div class="modal-actions">${btn('check', '好的', 'class="primary" data-dialog="yes" data-focus')}</div>`);
// showError 把出错的原因写在窗口里的红字上（el 是发请求之前就找好的）。等结果的时候窗口已经关了、
// 换成别的了，就弹出来说，不能没有下文
function showError(el, e) {
  if (el?.isConnected) el.textContent = e.message; else tell(e.message);
}
$('#dialog-box').addEventListener('click', (e) => {
  const answer = e.target.closest('[data-dialog]')?.dataset.dialog;
  if (answer) closeDialog(answer === 'yes');
});

// onOutside：按下和松开都在窗口外面，才算点外面。从输入框里拖着选字、拖过了头才松手的不算
function onOutside(layer, close) {
  let down = false;
  let up = false;
  layer.addEventListener('pointerdown', (e) => { down = e.target === layer; });
  layer.addEventListener('pointerup', (e) => { up = e.target === layer; });
  layer.addEventListener('click', (e) => { if (e.target === layer && down && up) close(); });
}
onOutside($('#modal'), dismissModal);
onOutside($('#dialog'), () => closeDialog());

// composing：正在用输入法打字，这时的回车、Esc 是给输入法的。Safari 上收尾的那次回车 isComposing 已经是假的，要看 keyCode
const composing = (e) => e.isComposing || e.keyCode === 229;

// ---------- 选文件夹 ----------

// pickerHTML 和 mountPicker：给项目选文件夹。浏览器拿不到本地路径，由程序列出目录（/api/fs）。
// 有资产库的只能在「资产库」文件夹里面选，到了最上面就没有“上一级”了，程序那边也会核对。
// mountPicker 返回的对象里，path 是当前选中的文件夹（正在读、读不出来时是空的，failed 为真是读不出来），
// roots 是可选的根目录（个人文件夹、各个磁盘）。选中的变了就调用 onpick。
const pickerHTML = (id) => `<div class="picker" id="${id}"><div class="path"></div><div class="roots"></div><div class="dirs"></div></div>`;
function mountPicker(id, start, errEl) {
  const el = $('#' + id);
  const st = { path: '', roots: [], failed: false };
  const modal = modalId;
  let request = 0;
  async function browse(p, fallback) {
    const seq = ++request;
    const stale = () => modalId !== modal || seq !== request;
    const focused = el.contains(document.activeElement); // 用键盘选的，读完接着在里面选
    st.path = '';
    st.failed = false;
    el.querySelector('.path').textContent = '正在读取文件夹…';
    st.onpick?.();
    try {
      const r = await api(`/api/fs?for=project&path=${encodeURIComponent(p || '')}`);
      if (stale()) return;
      st.path = r.path;
      st.roots = r.roots;
      st.movable = r.movable;
      st.system = r.system;
      errEl.textContent = '';
      el.querySelector('.path').textContent = `当前选中：${r.within && r.path.startsWith(r.within) ? `资产库${r.path.slice(r.within.length)}` : r.path}`;
      st.onpick?.();
      el.querySelector('.roots').innerHTML = r.roots.map((x) => `<button data-p="${esc(x.path)}">${esc(x.label)}</button>`).join('');
      const dir = (path, text) => `<div class="dir" role="button" tabindex="0" data-p="${esc(path)}">${esc(text)}</div>`;
      el.querySelector('.dirs').innerHTML = (r.parent ? dir(r.parent, '⬆ 上一级') : '')
        + (r.dirs.map((d) => dir(d.path, `📁 ${d.name}`)).join('') || '<div class="dir muted">（没有子文件夹）</div>');
      if (focused) el.querySelector('.dir[tabindex]')?.focus();
    } catch (e) {
      if (stale()) return;
      if (fallback) browse('');
      else {
        el.querySelector('.path').textContent = '请重新选择文件夹';
        errEl.textContent = e.message;
        st.failed = true;
        st.onpick?.();
      }
    }
  }
  el.onclick = (e) => {
    const t = e.target.closest('[data-p]');
    if (t) browse(t.dataset.p);
  };
  el.onkeydown = (e) => {
    const at = e.target.closest('.dir');
    if (!at) return;
    const to = { ArrowUp: at.previousElementSibling, ArrowDown: at.nextElementSibling }[e.key];
    if (e.key === 'Enter' || e.key === ' ') at.click();
    else if (to?.tabIndex === 0) to.focus();
    else return;
    e.preventDefault();
  };
  browse(start || '', true); // 起点打不开时（比如移动硬盘没接上）从个人文件夹开始
  return st;
}

const parentDir = (p) => (p || '').replace(/[\\/][^\\/]+[\\/]?$/, '');

// checkFolder 在用一个已有的文件夹之前，把后果说清楚。用户不同意时返回 false。
// about 是另外要说的，比如更换共享文件夹时原来的批注怎么办
async function checkFolder(picker, about = '') {
  if (!picker?.path) return false;
  if (picker.system) {
    await tell(`请在${picker.system}里新建一个这个项目专用的文件夹，免得把别的文件也分享出去。`);
    return false;
  }
  const note = picker.movable ? `文件夹里的 ${picker.movable} 项会移到“分享”里面，剪辑工程可能要重新链接素材。\n\n` : '';
  return askConfirm('用这个文件夹当共享文件夹？', `${picker.path}\n\n${about && `${about}\n\n`}${note}同项目的人能浏览和备份这里的所有文件，包括子文件夹里的。请确认里面没有别的项目，也没有私人文件。`, '使用', 'check');
}
