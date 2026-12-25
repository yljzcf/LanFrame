'use strict';

const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

async function api(path, opts = {}) {
  const r = await fetch(path, opts);
  const text = await r.text();
  if (!r.ok) throw Object.assign(new Error(text.trim() || r.statusText), { status: r.status });
  return text ? JSON.parse(text) : null;
}
const post = (path, body) => api(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body ?? {}) });

// 每个项目各有自己的接口，inP 是正在看的项目里的（见"项目和标签页"）
let pid = '';
try { pid = localStorage.getItem('project') || ''; } catch { /* 存不了就从第一个项目开始 */ }
const inP = (path) => `/api/p/${pid}${path}`;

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
let videoOffline = false;
let lastListKey = '';
let modalKind = null;

// ---------- 小工具 ----------

// 能审的文件按扩展名分成三类，和程序里的 media.KindOf 一样
const KIND_EXTS = {
  video: ['mp4', 'm4v', 'mov'],
  image: ['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'avif'],
  audio: ['mp3', 'wav', 'm4a', 'aac', 'flac', 'ogg', 'oga', 'opus'],
};
const kindOf = (name) => {
  const ext = (String(name).match(/\.([^.]+)$/)?.[1] || '').toLowerCase();
  return Object.keys(KIND_EXTS).find((k) => KIND_EXTS[k].includes(ext)) || 'video';
};
const kindOfV = (v) => v?.kind || kindOf(v?.name || '');
const NOUN = { video: '视频', image: '图片', audio: '音频' };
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
function fmtSize(n) {
  if (n > 1 << 30) return (n / (1 << 30)).toFixed(1) + ' GB';
  return (n / (1 << 20)).toFixed(1) + ' MB';
}
function fmtTime(ms) {
  const d = new Date(ms);
  return `${d.getMonth() + 1}-${d.getDate()} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}
const round4 = (x) => Math.round(Math.min(1, Math.max(0, x)) * 10000) / 10000;
// 按钮一律是"图标 + 两个字"，图标在 index.html 的 <symbol> 里；完整意思写在 title 里
// 写成和 innerHTML 读回来一样的形式（</use> 闭合、class 没有多余空格），比较 innerHTML 时才不会每次轮询都重画
const ico = (name, cls = '') => `<svg class="${cls ? `ico ${cls}` : 'ico'}"><use href="#i-${name}"></use></svg>`;
const btn = (icon, text, attrs = '') => `<button ${attrs}>${ico(icon)}<span>${text}</span></button>`;
function setBtn(el, icon, text) {
  const html = `${ico(icon)}<span>${text}</span>`;
  if (el.innerHTML !== html) el.innerHTML = html;
}

// ---------- 成员 ----------
// 一台电脑就是一个人。S.people 是程序给的成员目录：见过的同事、批注里出现过的人（不含自己）。
let peopleById = new Map();
let dupNames = new Set(); // 重名的昵称：显示时带上设备码区分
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
// rawName 是这个人现在的昵称（改过名的，旧批注也显示新名字）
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
const myAddrs = () => (S.addrs || []).map((a) => `<code>http://${a}:${S.port}</code>`).join(' ') || '（没有检测到局域网地址）';

// ---------- 状态轮询 ----------

async function refresh() {
  const asked = pid;
  let s;
  try { s = await api(`/api/state?p=${pid}${document.hidden ? '' : '&v=1'}`); } catch { return; }
  if (asked !== pid) return; // 问的时候换了标签页
  if (s.project && s.project.id !== pid) enterProject(s.project.id); // 第一次打开，或者正在看的项目归档、移除了
  setState(s);
  renderTabs();
  if (!s.me.name || !s.project) {
    if (cur) leaveVideo();
    renderVideos();
    if (modalKind === 'perms') pollPerms();
    else if (!modalKind) { if (S.perms.need) openPerms(); else openAdd(); }
    return;
  }
  indexPeople();
  $('#me').textContent = `${s.me.name} · 设备码 ${s.me.code}`;
  $('#paused-bar').hidden = !s.paused;
  renderPermBar();
  if (renderUpdate()) return;
  urgeUpdate();
  renderUpdateSettings();
  renderAutoHint();
  $('#share-error').hidden = !S.shareError;
  if ($('#share-error-text').textContent !== (S.shareError || '')) $('#share-error-text').textContent = S.shareError || '';
  renderVideos();
  renderDownloads();
  checkInbox();
  if (modalKind === 'people') renderPeopleList();
  tryOpenLink();
  openInvite();
  autoStartTour();
  if (cur?.placeholder && findVideo(cur.owner, cur.fp).v && !editor) {
    // 从提醒打开的、当时找不到的视频，现在出现了：按正常的视频重新打开
    selectVideo(cur.owner, cur.fp);
  } else if (cur) {
    // 版本信息可能变了（比如刚确认了新版本），同步到当前视频
    const fresh = findVideo(cur.owner, cur.fp).v;
    if (fresh) Object.assign(cur, { name: fresh.name, title: fresh.title, group: fresh.group, version: fresh.version, versions: fresh.versions, fileVer: fresh.fileVer, missing: fresh.missing, suggest: fresh.suggest, holders: fresh.holders, backup: fresh.backup, local: fresh.local });
    renderTitle();
    renderVersionBar();
    if (videoOffline && sourceOnline(cur.fp)) reloadVideo();
  }
  if (cur && S.annVersion !== annVersion) await loadAnns();
}

// setState 记下程序的状态。正在看的项目的东西（列表、成员、批注数……）直接放在 S 上，名称、验证码这些在 S.project 里
function setState(s) {
  const p = s.project || {};
  S = {
    ...s, mine: p.mine || [], peers: p.peers || [], people: p.people || [], counts: p.counts || {},
    annVersion: p.annVersion, shareError: p.shareError, fileShare: p.fileShare,
  };
}

// sourceOnline 判断现在能不能播放：自己有、原主人在线，或者有人（包括本机）存着备份在线
function sourceOnline(fp) {
  const ok = (v, online) => v.fp === fp && ((online && !v.missing) || v.holders?.length);
  if ((S.mine || []).some((v) => ok(v, true))) return true;
  return (S.peers || []).some((p) => (p.videos || []).some((v) => ok(v, p.online)));
}

// ---------- 项目和标签页 ----------
// 一个验证码是一个项目，各有自己的文件夹、批注、成员和提醒。所有项目都在后台同步，标签页只切换看哪个。

const views = new Map(); // 项目 -> 离开时在看什么，切回来接着看：{ owner, fp, frame }
let tabsKey = '';

const activeProjects = () => (S?.projects || []).filter((p) => !p.archived);
const projectName = (id) => (S.projects || []).find((p) => p.id === id)?.name || '';

function renderTabs() {
  const list = activeProjects();
  const key = JSON.stringify([pid, list.map((p) => [p.id, p.name, p.unread, p.error])]);
  if (key === tabsKey) return;
  tabsKey = key;
  $('#tabs').innerHTML = list.map((p) => `<div class="tab ${p.id === pid ? 'active' : ''}" role="tab" tabindex="0" aria-selected="${p.id === pid}" data-pid="${p.id}"
      title="${esc(p.name)}${p.error ? '（共享文件夹打不开）' : ''}${p.unread ? `，${p.unread} 条新提醒` : ''}"><span class="tab-name">${esc(p.name)}</span>${p.error ? '<span class="tab-warn">!</span>' : ''}${p.unread ? `<span class="badge">${p.unread > 99 ? '99+' : p.unread}</span>` : ''}<span class="tab-acts"><button data-tab-act="menu" title="更多：分享项目" aria-haspopup="menu">${ico('more')}</button><button data-tab-act="close" title="退出这个项目">${ico('x')}</button></span></div>`).join('');
  closeTabMenu();
  $('#tabs .tab.active')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

const onTab = (e) => {
  const t = e.target.closest('[data-pid]');
  if (!t) return;
  const act = e.target.closest('[data-tab-act]');
  if (!act) switchProject(t.dataset.pid);
  else if (act.dataset.tabAct === 'close') removeProject(t.dataset.pid);
  else openTabMenu(t.dataset.pid, act);
};
$('#tabs').addEventListener('click', onTab);
$('#tabs').addEventListener('keydown', (e) => {
  if (e.key !== 'Enter' && e.key !== ' ') return;
  e.stopPropagation(); // 空格不要同时播放视频
  if (e.target.closest('[data-tab-act]')) return; // 按钮自己会响应
  e.preventDefault();
  onTab(e);
});
// 标签页上三个点的菜单
let tabMenuFor = '';
function openTabMenu(id, at) {
  const same = tabMenuFor === id;
  closeTabMenu();
  if (same) return; // 再点一次收起
  tabMenuFor = id;
  const el = $('#tab-menu');
  el.innerHTML = btn('share', '分享', 'role="menuitem" data-menu="share" title="复制邀请链接，同事点开就能加入这个项目"');
  el.hidden = false;
  const r = at.getBoundingClientRect();
  el.style.left = `${Math.max(8, Math.min(r.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${r.bottom + 6}px`;
  at.classList.add('open');
  el.querySelector('button').focus();
}
function closeTabMenu() {
  if (!tabMenuFor) return;
  tabMenuFor = '';
  $('#tab-menu').hidden = true;
  $('#tabs .open')?.classList.remove('open');
}
$('#tab-menu').addEventListener('click', (e) => {
  const act = e.target.closest('[data-menu]')?.dataset.menu;
  const id = tabMenuFor;
  closeTabMenu();
  if (act === 'share') shareProject(id);
});
document.addEventListener('pointerdown', (e) => { if (!e.target.closest('#tab-menu, [data-tab-act=menu]')) closeTabMenu(); });
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeTabMenu(); });
$('#tabs').addEventListener('scroll', closeTabMenu);

// 标签太多时横向滚动，普通鼠标的滚轮也能滚
$('#tabs').addEventListener('wheel', (e) => {
  if (e.deltaX || e.shiftKey) return;
  e.preventDefault();
  $('#tabs').scrollLeft += e.deltaY;
}, { passive: false });
$('#btn-add').onclick = () => S && openAdd();

// enterProject 把网页换到另一个项目，正在看的文件先收起来。内容等下一次 refresh 拿到
function enterProject(id) {
  if (cur) leaveVideo();
  pid = id;
  try { localStorage.setItem('project', id); } catch { /* 下次从第一个项目开始 */ }
  lastListKey = '';
  namesKey = '';
}

// switchProject 切换标签页。resume 为真时接着看上次离开时看的文件。用户不想丢下没发布的批注时返回 false
async function switchProject(id, resume = true) {
  if (id === pid) return true;
  if (editor && !confirm('正在写的批注还没发布，确定离开吗？')) return false;
  if (cur) views.set(pid, { owner: cur.owner, fp: cur.fp, frame });
  enterProject(id);
  setState({ ...S, project: null }); // 旧项目的列表马上清掉，新的还没到时点不到
  renderTabs();
  await refresh();
  const v = views.get(id);
  if (resume && pid === id && v && !cur && selectVideo(v.owner, v.fp) && v.frame) pendingSeek = { fp: v.fp, frame: v.frame };
  return pid === id;
}

// leaveVideo 收起正在看的文件，回到什么都没选的样子
function leaveVideo() {
  closeEditor();
  cur = null;
  focused = null;
  frame = 0;
  anns = { items: [], deleted: [] };
  annVersion = null;
  videoOffline = false;
  pendingSeek = null;
  clearMedia();
  $('#player').hidden = true;
  $('#empty-hint').hidden = false;
  renderComments();
}

let pendingSeek = null; // 切回标签页时，视频加载出来后跳回离开时的那一帧
video.addEventListener('loadedmetadata', () => {
  const p = pendingSeek;
  pendingSeek = null;
  if (p && cur?.fp === p.fp && cur.kind !== 'image') seekFrame(p.frame);
});

// ---------- 视频列表 ----------

// 按版本组归并，每组最新版本排第一
function groupVersions(list) {
  const groups = new Map();
  for (const v of list) {
    if (!groups.has(v.group)) groups.set(v.group, []);
    groups.get(v.group).push(v);
  }
  const out = [...groups.values()].map((vs) => vs.sort((a, b) => b.version - a.version));
  return out.sort((a, b) => videoName(a[0]).localeCompare(videoName(b[0]), 'zh'));
}

// 文件名去掉扩展名和末尾的版本号，比如 LAX43_EP03_v02.mp4 → LAX43_EP03
const baseName = (name) => name.replace(/\.[^.]+$/, '').replace(/[\s_\-.]*v\d+$/i, '');
// 视频名称：分享者起过名就用名称，否则用文件名去掉扩展名和末尾的版本号
const videoName = (v) => v.title || baseName(v.name) || v.name;
const verLabel = (n) => `v${pad2(n)}`;
// 文件名末尾的版本号，和程序里的 media.FileVersion 一样（_v03、 V3、-ver2，最多 3 位数字）
const VER_MARK = /(^|[\s_\-.])(?:v|ver|version)\s*\d{1,3}$/i;
// withVersion 把文件名（不含扩展名）末尾的版本号换成 n，和程序里的 media.WithVersion 一样
const withVersion = (base, n) => (VER_MARK.test(base) ? base.replace(VER_MARK, `$1${verLabel(n)}`) : `${base}_${verLabel(n)}`);
// 带版本号的名称，比如 LAX43_EP03_v02，列表和标题都用它。
// 起过名的用"名称_v版本号"；没起名的，文件名里的号就是版本号时照用文件名，
// 不一样（文件名的号偏小，见 renderVersionBar）或者没带号时，显示程序编的号
function versionedName(v) {
  if (v.title) return `${v.title}_${verLabel(v.version)}`;
  const base = v.name.replace(/\.[^.]+$/, '');
  return v.fileVer === v.version ? base : withVersion(base, v.version);
}

// unreadOf 是一个文件还没看的提醒数。红色只表示没看过，批注总数是灰色的
const unreadOf = (fp) => inboxItems().filter((it) => !it.read && it.video.fp === fp).length;

// 最新版本是主行，旧版本缩进列在下面。原主人那边已经没有这个文件、显示的是备份时，名字下面标"备份版"
function videoRow(v, ownerId, sub) {
  const n = S.counts?.[v.fp] || 0;
  const fresh = unreadOf(v.fp);
  const active = cur && cur.fp === v.fp && cur.owner === ownerId;
  const path = v.dir && v.dir !== '.' ? `${v.dir}/${v.name}` : v.name;
  const holders = v.holders?.length ? `，备份在${v.holders.join('、')}` : '';
  return `<div class="video-item ${sub ? 'sub' : ''} ${active ? 'active' : ''} ${v.missing ? 'missing' : ''}" data-owner="${esc(ownerId)}" data-fp="${v.fp}">
    <span class="name-col"><span class="name" title="${NOUN[kindOfV(v)]}，本地文件：${esc(path)}${esc(holders)}">${ico(KIND_ICON[kindOfV(v)], 'kind-ico')}${esc(versionedName(v))}</span>
      ${v.backup ? `<span class="sub-note" title="原主人那边已经没有这个文件，这是同事存着的备份${esc(holders)}">备份版</span>` : ''}</span>
    ${v.missing ? '<span class="ver">文件已不在</span>' : ''}${tooBig(v, ownerId) ? `<span class="ver" title="超过 ${S.project.autoBackup.limitMB} MB，不自动备份；要的话选中它，点“备份”">${fmtSize(v.size)}</span>` : ''}
    ${v.suggest ? '<span class="tag">新版本？</span>' : ''}
    ${fresh ? `<span class="new-dot" title="${fresh} 条新提醒，打开就算看过"></span>` : ''}
    ${n ? `<span class="badge count" title="${n} 条批注和回复">${n}</span>` : ''}</div>
    ${active ? `<div class="video-tools">${backupButton(v, ownerId)}
      ${btn('share', '分享', `data-vtool="share" title="分享${noun(v)}：复制一个直接打开这个${noun(v)}的链接"`)}
      ${btn('export', '导出', `data-vtool="export" title="导出批注：把这个版本的所有批注导出成一个${kindOfV(v) === 'audio' ? '' : '带截图的'}网页表格"`)}</div>` : ''}`;
}

// tooBig：开着自动备份时，这个文件是不是因为太大没有自动备份
function tooBig(v, ownerId) {
  const ab = S.project?.autoBackup;
  return !!ab?.on && ownerId !== S.me.id && !v.missing && !v.local && v.size > ab.limitMB * (1 << 20);
}

// backupButton 是同事的视频下面的"备份"：拿一份存到本机共享文件夹的"备份"里，原主人不在时别人也能从你这里看。
// 自己的视频没有这个按钮；已经备份过（对勾）、正在备份（转圈）时按钮变灰。
function backupButton(v, ownerId) {
  if (ownerId === S.me.id || v.missing) return '';
  if (v.local) return `<button disabled title="已经备份在你共享文件夹的“备份”里">${ico('check')}<span>备份</span></button>`;
  if ((S.downloads || []).some((d) => d.project === pid && d.fp === v.fp && dlActive(d) && d.state !== 'nospace')) return `<button disabled title="正在备份，点左上角“下载”能看进度">${ico('spinner', 'spin')}<span>备份</span></button>`;
  return btn('backup', '备份', `data-vtool="backup" title="备份${noun(v)}：拿一份原文件存到你共享文件夹的“备份”里，原主人不在时同事也能从你这里看，批注是同一套"`);
}

function renderVideos() {
  if (!S.project) {
    lastListKey = '';
    $('#video-list').innerHTML = '';
    return;
  }
  const groups = [{ id: S.me.id, name: '我的分享', online: true, videos: S.mine || [], mine: true }];
  for (const p of S.peers || []) groups.push({ id: p.id, name: personName(p.id, p.name), online: p.online, videos: p.videos || [], files: p.files });
  const backing = (S.downloads || []).filter((d) => d.project === pid && d.fp && dlActive(d)).map((d) => d.fp); // "备份中…"的按钮跟着变
  const fresh = inboxItems().filter((it) => !it.read).map((it) => it.video.fp);
  const key = JSON.stringify([groups, S.counts, fresh, cur?.fp, cur?.owner, backing, tourDemo, S.project.autoBackup?.on, S.project.autoBackup?.limitMB]);
  if (key === lastListKey) return;
  lastListKey = key;
  let html = groups.map((g) => {
    let items = groupVersions(g.videos).map((vs) => vs.map((v, i) => videoRow(v, g.id, i > 0)).join('')).join('');
    if (!items) {
      const why = g.mine ? '"分享"里还没有视频、图片或音频' : '没有分享视频、图片或音频';
      items = `<div class="empty-group">${why}</div>`;
    }
    const files = g.mine ? btn('folder', '文件', 'class="mini files-btn" data-open-share title="打开共享文件夹里的“分享”，要给同事看的视频、图片、音频和其他文件放在这里"')
      : g.online && g.files
        ? btn('folder', '文件', `class="mini files-btn" data-files="${esc(g.id)}" title="浏览和下载 ${esc(g.name)} 共享文件夹里的文件"`) : '';
    return `<div class="group-head"><span class="dot ${g.online ? 'on' : ''}"></span>${esc(g.name)}${!g.mine && !g.online ? '（离线）' : ''}${files}</div>${items}`;
  }).join('');
  if (tourDemo) { // 讲"说明"时的示例，见 tour.js
    if (!cur || !html.includes('data-vtool="backup"') || !html.includes('data-files=')) html += demoListHTML();
  } else if (!(S.peers || []).length) {
    html += '<div class="empty-group">这个项目里还没有同事。点标签页上的三个点、"分享"，把邀请链接发给他们，加入后会自动出现在这里；没出现的话，点右上角"成员"看看。</div>';
  }
  $('#video-list').innerHTML = html;
}

$('#video-list').addEventListener('click', (e) => {
  const files = e.target.closest('[data-files]')?.dataset.files;
  if (files) { openFiles(files, ''); return; }
  if (e.target.closest('[data-open-share]')) { post(inP('/open-share')).catch((err) => alert(err.message)); return; }
  // 当前视频名下面的"备份""分享""导出"
  const tool = e.target.closest('[data-vtool]')?.dataset.vtool;
  if (tool === 'share') { shareVideo(); return; }
  if (tool === 'export') { exportAnnotations(); return; }
  if (tool === 'backup') { backupVideo(); return; }
  const el = e.target.closest('.video-item');
  if (el) selectVideo(el.dataset.owner, el.dataset.fp);
});

function findVideo(ownerId, fp) {
  if (ownerId === S.me.id) return { v: (S.mine || []).find((x) => x.fp === fp), ownerName: S.me.name };
  const p = (S.peers || []).find((x) => x.id === ownerId);
  return { v: p?.videos?.find((x) => x.fp === fp), ownerName: p && personName(p.id, p.name) };
}

// selectVideo 打开一个视频。ref 是批注里记的视频信息（从提醒打开时给）：谁的列表里都找不到这个视频时
// （比如主人离线、这次运行没见过他），用它打开一个只能看批注的占位，视频出现后 refresh 会重新打开。
function selectVideo(ownerId, fp, ref) {
  if (editor && !confirm('正在写的批注还没发布，确定离开吗？')) return false;
  closeEditor();
  let { v, ownerName } = findVideo(ownerId, fp);
  if (!v && ref) {
    v = { fp, name: ref.name, fps: ref.fps, size: 0, versions: 1, version: 1, placeholder: true };
    ownerName = personName(ownerId, ref.ownerName);
  }
  if (!v) return false;
  cur = { ...v, kind: kindOfV(v), owner: ownerId, ownerName };
  focused = null;
  frame = 0;
  annVersion = null;
  anns = { items: [], deleted: [] };
  $('#empty-hint').hidden = true;
  $('#player').hidden = false;
  applyKind();
  renderTitle();
  renderMeta();
  if (v.placeholder) {
    videoOffline = true;
    clearMedia();
    showMsg(`${noun()}所在的电脑不在线，只能看批注${cur.kind === 'audio' ? '' : '和截图'}。${ownerName || '对方'}上线后会自动加载。`);
  } else if (v.missing) {
    videoOffline = false;
    clearMedia();
    showMsg(`这个版本的文件已经不在${ownerName}的电脑上了，只能查看批注${cur.kind === 'audio' ? '' : '和截图'}。`);
  } else {
    reloadVideo();
  }
  renderVersionBar();
  lastListKey = '';
  renderVideos();
  renderComments();
  onFrameChanged();
  loadAnns();
  return true;
}

// reloadVideo 打开当前文件：视频、音频交给 <video>，图片交给 <img>
function reloadVideo() {
  videoOffline = false;
  showMsg('');
  const src = inP(`/stream/${cur.fp}?owner=${encodeURIComponent(cur.owner)}`);
  if (cur.kind === 'image') {
    clearMedia();
    still.dataset.fp = cur.fp;
    still.src = src;
  } else {
    still.removeAttribute('src');
    video.src = src;
  }
}

function clearMedia() {
  video.removeAttribute('src');
  video.load();
  still.removeAttribute('src');
  delete still.dataset.fp;
}

// applyKind 按当前文件的类型切换播放区（见 style.css 里的 #player[data-kind]）和按钮说明
function applyKind() {
  $('#player').dataset.kind = cur.kind;
  wave = null;
  $('#btn-annotate').title = cur.kind === 'image' ? '在图上标注（快捷键 C）' : cur.kind === 'audio' ? '批注这个时间点（快捷键 C）' : '批注这一帧（快捷键 C）';
  $('#btn-play').title = cur.kind === 'audio' ? '播放 / 暂停（空格）；← → 前后 1 秒，按住 Shift 一次 10 秒' : '播放 / 暂停（空格）；← → 逐帧，按住 Shift 一次 10 帧';
}

// renderMeta 是控制栏中间灰字：视频的分辨率、帧率、编码；图片的尺寸；音频的格式。图片尺寸和音频时长要等浏览器读出来
function renderMeta() {
  if (!cur) return;
  const v = cur;
  const meta = [];
  let warn = '';
  const fmt = extOf(v.name).slice(1).toUpperCase();
  if (v.kind === 'image') {
    if (still.naturalWidth && still.dataset.fp === v.fp) meta.push(`${still.naturalWidth}×${still.naturalHeight}`);
    meta.push(fmt);
  } else if (v.kind === 'audio') {
    meta.push(fmt);
  } else {
    if (v.width) meta.push(`${v.width}×${v.height}`);
    if (v.fps) meta.push(`${Math.round(v.fps * 100) / 100} fps`);
    if (v.codec) meta.push(v.codec);
    if (!v.fps) warn = '读不到帧率，按 25fps 计算';
    else if (v.vfr) warn = '可变帧率素材，帧号可能不准';
  }
  $('#video-meta').textContent = meta.join(' · ') + (warn ? ` · ${warn}` : '');
  $('#video-meta').classList.toggle('warn', !!warn);
}

// 标题：先是带版本号的名称，后面灰字是本地文件名
// 控制栏左边：带版本号的名称（自己的视频后面跟着"改名""版本"），下面灰字是本地文件名、分享者、大小、版本数
function renderTitle() {
  const mine = cur.owner === S.me.id;
  const title = `<span class="vname" title="${esc(versionedName(cur))}">${esc(versionedName(cur))}</span>`
    + (mine ? btn('rename', '改名', `class="mini" data-ver="rename" title="修改${noun()}名称"`) + btn('layers', '版本', `class="mini" data-ver="adjust" title="调整版本：归到别的${noun()}下面，或者单独拆出来"`) : '');
  const sub = [cur.name, `${personName(cur.owner, cur.ownerName)} 分享${cur.backup ? '（备份版）' : ''}`];
  if (cur.size) sub.push(fmtSize(cur.size));
  if (cur.holders?.length) sub.push(`备份在${cur.holders.join('、')}`);
  if (cur.versions > 1) sub.push(`共 ${cur.versions} 个版本`);
  if ($('#video-title').innerHTML !== title) $('#video-title').innerHTML = title;
  $('#video-sub').textContent = sub.join(' · ');
  $('#video-sub').title = $('#video-sub').textContent;
}

// 视频上方的提示，只给分享者自己看：疑似新版本、需要确认时；文件名里的版本号比按顺序该有的小时
function renderVersionBar() {
  const bar = $('#version-bar');
  let html = '';
  if (cur && cur.owner === S.me.id && cur.suggest) {
    html += `<div class="vb-row"><span>这个文件和「${esc(cur.suggest)}」名字相近，是它的新版本吗？</span>
      ${btn('check', '是的', 'class="primary" data-ver="yes" title="是，归为新版本"')}${btn('x', '不是', 'data-ver="no"')}</div>`;
  }
  if (cur && cur.owner === S.me.id && !cur.missing && cur.fileVer && cur.fileVer !== cur.version) {
    // 上一个版本：同组里号比它小的最大的那个
    const prev = Math.max(...(S.mine || []).filter((v) => v.group === cur.group && v.version < cur.version).map((v) => v.version));
    html += `<div class="vb-row"><span>文件名里是 ${verLabel(cur.fileVer)}，但它比 ${verLabel(prev)} 新，按顺序应该是 ${verLabel(cur.version)}。</span>
      ${btn('rename', '改正', `class="primary" data-ver="fixname" title="把文件名改成 ${esc(fixedName(cur))}"`)}</div>`;
  }
  if (bar.innerHTML !== html) bar.innerHTML = html;
  bar.hidden = !html;
}

// fixedName 是"改正"以后的文件名：把文件名里偏小的版本号换成程序编的号
const fixedName = (v) => withVersion(v.name.replace(/\.[^.]+$/, ''), v.version) + extOf(v.name);

async function fixVersionName() {
  const to = fixedName(cur);
  const ok = await askConfirm('改正文件名', `「${cur.name}」改成「${to}」。\n\n剪辑软件工程里引用了这个文件的，会显示素材离线。批注不受影响。`, '改正', 'rename');
  if (!ok) return;
  try {
    await post(inP('/versions/fixname'), { fp: cur.fp });
    lastListKey = '';
    await refresh();
    toast(`已改成「${to}」`);
  } catch (err) {
    alert(err.message);
  }
}

$('#player').addEventListener('click', async (e) => {
  const act = e.target.closest('button')?.dataset.ver;
  if (!act || !cur) return;
  if (act === 'adjust') { openAdjustVersion(); return; }
  if (act === 'rename') { openRename(); return; }
  if (act === 'fixname') { fixVersionName(); return; }
  try {
    await post(inP('/versions/answer'), { fp: cur.fp, yes: act === 'yes' });
    lastListKey = '';
    await refresh();
  } catch (err) {
    alert(err.message);
  }
});

function openAdjustVersion() {
  // 视频、图片、音频之间不能互相归成版本
  const others = groupVersions(S.mine || []).filter((vs) => vs[0].group !== cur.group && kindOfV(vs[0]) === cur.kind);
  const options = (cur.versions > 1 ? `<option value="">单独作为一个${noun()}</option>` : '')
    + others.map((vs) => `<option value="${vs[0].group}">${esc(videoName(vs[0]))}（${vs[0].versions} 个版本）</option>`).join('');
  openModal('version', `
    <h2>调整版本</h2>
    <p class="muted">把「${esc(cur.name)}」归到哪个${noun()}下面，作为它的一个版本？版本号按文件修改时间排列，每个版本的批注各自独立。</p>
    <div class="field">${options ? `<select id="vm-group">${options}</select>` : `<p>你没有其他${noun()}可以归入。</p>`}</div>
    <div class="modal-actions"><span class="error" id="vm-err"></span>${btn('x', '取消', 'id="vm-cancel"')}
      ${btn('check', '确定', `class="primary" id="vm-ok" ${options ? '' : 'disabled'}`)}</div>`);
  $('#vm-cancel').onclick = closeModal;
  $('#vm-ok').onclick = async () => {
    try {
      await post(inP('/versions/move'), { fp: cur.fp, group: $('#vm-group').value });
      closeModal();
      lastListKey = '';
      await refresh();
    } catch (e) {
      $('#vm-err').textContent = e.message;
    }
  };
}

const extOf = (name) => (name.match(/\.[^.]+$/) || [''])[0];
const BAD_CHARS = /[\\/:*?"<>|\u0000-\u001f]/;

// 改名：视频名称是整个版本组的名称；可以顺便把本机文件改成"名称_v版本号"
function openRename() {
  const members = (S.mine || []).filter((v) => v.group === cur.group).sort((a, b) => a.version - b.version);
  const latest = members[members.length - 1] || cur;
  // 默认值：已有名称，否则用最新版本的文件名去掉扩展名和末尾的版本号
  const initial = cur.title || baseName(latest.name);
  openModal('rename', `
    <h2>修改${noun()}名称</h2>
    <div class="field"><label>${noun()}名称（同事看到的名字），例如 LAX43_EP03</label>
      <input type="text" id="rn-name" maxlength="100" value="${esc(initial)}"></div>
    <label class="row"><input type="checkbox" id="rn-files" checked> 同时把我电脑上的文件改名为"名称_v版本号"</label>
    <div id="rn-preview" class="muted" style="margin-top:8px"></div>
    <p class="muted">改名不影响批注。如果这个文件被剪辑软件的工程引用，改名后工程里会显示素材离线。</p>
    <div class="modal-actions"><span class="error" id="rn-err"></span>${btn('x', '取消', 'id="rn-cancel"')}${btn('save', '保存', 'class="primary" id="rn-ok"')}</div>`);
  const check = () => {
    const name = $('#rn-name').value.trim();
    let err = '';
    if (!name) err = '名称不能为空';
    else if (BAD_CHARS.test(name) || name.endsWith('.')) err = '名称不能包含 \\ / : * ? " < > |，也不能以句点结尾';
    $('#rn-err').textContent = err;
    $('#rn-preview').innerHTML = !err && $('#rn-files').checked
      ? members.map((v) => (v.missing
        ? `<div>${verLabel(v.version)}：文件已经不在了，跳过</div>`
        : `<div>${esc(v.name)} → <b>${esc(`${name}_${verLabel(v.version)}${extOf(v.name)}`)}</b></div>`)).join('')
      : '';
    return !err;
  };
  $('#rn-name').addEventListener('input', check);
  $('#rn-files').addEventListener('change', check);
  $('#rn-cancel').onclick = closeModal;
  $('#rn-ok').onclick = async () => {
    if (!check()) return;
    try {
      const r = await post(inP('/versions/rename'), { group: cur.group, name: $('#rn-name').value.trim(), renameFiles: $('#rn-files').checked });
      closeModal();
      lastListKey = '';
      await refresh();
      if (r.failed?.length) alert(`${noun()}名称已修改，但有文件没能改名：\n${r.failed.join('\n')}`);
    } catch (e) {
      $('#rn-err').textContent = e.message;
    }
  };
  check();
  $('#rn-name').select();
}

function showMsg(t) {
  $('#video-msg').hidden = !t;
  $('#video-msg').textContent = t;
}

// 放不了、显示不了：先看是对方不在线，还是浏览器不支持这个格式
async function onMediaError(src) {
  if (!cur) return;
  const fp = cur.fp;
  let offline = false;
  try {
    const r = await fetch(src, { headers: { Range: 'bytes=0-0' } });
    offline = !r.ok;
  } catch { offline = true; }
  if (!cur || cur.fp !== fp) return;
  videoOffline = offline;
  const cannot = {
    video: `浏览器无法播放这个文件${cur.codec ? `（编码 ${cur.codec}）` : ''}。目前只支持浏览器能直接解码的格式，比如 H.264 编码的 MP4。`,
    image: '浏览器无法显示这张图片，文件可能损坏了，或者扩展名和实际格式不一样。',
    audio: '浏览器无法播放这个音频，文件可能损坏了，或者扩展名和实际格式不一样。',
  };
  showMsg(offline
    ? `${noun()}所在的电脑不在线，暂时${cur.kind === 'image' ? '看不了' : '不能播放'}。对方上线后会自动恢复，批注${cur.kind === 'audio' ? '' : '和截图'}仍然可以查看。`
    : cannot[cur.kind]);
}
video.addEventListener('error', () => { if (cur && cur.kind !== 'image' && video.error) onMediaError(video.src); });
still.addEventListener('error', () => { if (cur && cur.kind === 'image' && still.dataset.fp === cur.fp && still.getAttribute('src')) onMediaError(still.src); });
still.addEventListener('load', () => { layoutVideo(); renderMeta(); mediaTour(); });

// ---------- 画面尺寸 ----------

function layoutVideo() {
  if (!cur) {
    if (tourDemo) layoutDemo();
    return;
  }
  const area = $('#video-area');
  let w = area.clientWidth;
  let h;
  if (cur.kind === 'audio') {
    // 音频：波形占满宽度，高度不超过宽度的 3/10
    h = Math.min(area.clientHeight, Math.max(120, w * 0.3));
  } else {
    let ratio = cur.width && cur.height ? cur.width / cur.height : 16 / 9;
    if (cur.kind === 'image' && still.naturalWidth && still.dataset.fp === cur.fp) ratio = still.naturalWidth / still.naturalHeight;
    else if (cur.kind === 'video' && video.videoWidth && video.videoHeight) ratio = video.videoWidth / video.videoHeight;
    h = w / ratio;
    if (h > area.clientHeight) {
      h = area.clientHeight;
      w = h * ratio;
    }
  }
  const wrap = $('#video-wrap');
  wrap.style.width = `${w}px`;
  wrap.style.height = `${h}px`;
  const dpr = window.devicePixelRatio || 1;
  overlay.width = Math.round(w * dpr);
  overlay.height = Math.round(h * dpr);
  if (cur.kind === 'audio') {
    waveCv.width = Math.round(w * dpr);
    waveCv.height = Math.round(h * dpr);
    drawWave();
  }
  drawOverlay();
}
new ResizeObserver(layoutVideo).observe($('#video-area'));
video.addEventListener('loadedmetadata', layoutVideo);

// ---------- 帧和播放 ----------

function setFrame(f) {
  if (f === frame) return;
  frame = f;
  onFrameChanged();
}

function onFrameChanged() {
  $('#tc').textContent = tc(frame);
  const total = totalFrames();
  // 音频这里写总时长
  $('#frame-no').textContent = !total ? '' : cur?.kind === 'audio' ? `共 ${tc(total)}` : `帧 ${frame} / ${total - 1}`;
  $('#tl-progress').style.width = total ? `${Math.min(100, ((frame + 1) / total) * 100)}%` : '0';
  drawOverlay();
  drawWave();
}

// requestVideoFrameCallback 能拿到真正显示出来的那一帧的时间
let rvfc = null;
function onVideoFrame(now, meta) {
  setFrame(Math.round(meta.mediaTime * fps()));
  rvfc = video.requestVideoFrameCallback(onVideoFrame);
}
if ('requestVideoFrameCallback' in HTMLVideoElement.prototype) {
  video.addEventListener('loadedmetadata', () => {
    if (rvfc !== null) video.cancelVideoFrameCallback(rvfc);
    rvfc = video.requestVideoFrameCallback(onVideoFrame);
  });
} else {
  const sync = () => setFrame(Math.floor(video.currentTime * fps() + 1e-6));
  video.addEventListener('timeupdate', sync);
  video.addEventListener('seeked', sync);
}

function seekFrame(f) {
  if (!cur) return;
  if (cur.kind === 'image') { setFrame(0); return; }
  const total = totalFrames();
  f = Math.max(0, total ? Math.min(f, total - 1) : f);
  video.pause();
  // 跳到这一帧显示区间的中间，避免浮点误差落到前一帧
  video.currentTime = (f + 0.5) / fps();
  setFrame(f);
}

function togglePlay() {
  if (!cur || editor || cur.kind === 'image') return;
  if (video.paused) {
    focused = null;
    video.play().catch(() => {});
  } else {
    video.pause();
  }
}

const frameAtTime = () => Math.floor(video.currentTime * fps() + 1e-4);

video.addEventListener('play', () => { setBtn($('#btn-play'), 'pause', '暂停'); drawOverlay(); audioTick(); });

// 音频没有画面帧，requestVideoFrameCallback 不会触发：播放时每次刷新屏幕读一次当前时间，波形上的播放位置跟着走
let audioRAF = null;
function audioTick() {
  if (audioRAF !== null || cur?.kind !== 'audio') return;
  const step = () => {
    audioRAF = null;
    if (cur?.kind !== 'audio') return;
    setFrame(frameAtTime());
    if (!video.paused) audioRAF = requestAnimationFrame(step);
  };
  audioRAF = requestAnimationFrame(step);
}
for (const ev of ['seeked', 'timeupdate', 'durationchange']) {
  video.addEventListener(ev, () => {
    if (cur?.kind !== 'audio') return;
    setFrame(frameAtTime());
    if (ev === 'durationchange') { onFrameChanged(); renderComments(); } // 时长出来了：总时长、时间轴上的批注位置
  });
}
// 播放中的帧回调可能被节流，暂停时以当前时间为准对齐到整帧，保证画面和帧号一致
video.addEventListener('pause', () => {
  setBtn($('#btn-play'), 'play', '播放');
  if (!video.seeking) seekFrame(frameAtTime());
});
$('#btn-play').onclick = togglePlay;
$('#btn-annotate').onclick = () => openEditor('create');

$('#timeline').addEventListener('click', (e) => {
  const m = e.target.closest('.marker');
  if (m) { focusAnn(m.dataset.id); return; }
  if (editor) return;
  const r = e.currentTarget.getBoundingClientRect();
  seekFrame(Math.floor(((e.clientX - r.left) / r.width) * totalFrames()));
});

document.addEventListener('keydown', (e) => {
  if (e.target.matches('input, textarea') || !cur || modalKind) return;
  // 视频一次一帧（Shift 10 帧），音频一次 1 秒（Shift 10 秒），图片没有
  const step = (cur.kind === 'audio' ? AUDIO_FPS : 1) * (e.shiftKey ? 10 : 1);
  if (e.key === ' ') { e.preventDefault(); togglePlay(); }
  else if (e.key === 'ArrowLeft' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame - step); }
  else if (e.key === 'ArrowRight' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame + step); }
  else if ((e.key === 'c' || e.key === 'C') && !editor) { e.preventDefault(); openEditor('create'); }
  else if (e.key === 'Escape' && editor) closeEditor();
});

// ---------- 音频波形 ----------
// 浏览器把整个音频读下来解码，按画布宽度取每一段的峰值画成竖条；播放过的部分换个颜色。
// 解码结果降到 8000Hz，只为看个大概的起伏。浏览器解码时先按原采样率整个解出来，48kHz 立体声一分钟要 23MB 内存，
// 所以太长（超过 20 分钟）、太大的不画，只画一条线，照样能点、能拖。

const WAVE_RATE = 8000;
const WAVE_BARS = 2000;              // 存下来的峰值个数，画的时候再按画布宽度合并
const WAVE_MAX_BYTES = 400 << 20;
const WAVE_MAX_SECONDS = 20 * 60;
const waveCache = new Map();         // 指纹 -> { peaks } 或 { note }，切回来不用重新解码
let wave = null;                     // 当前音频的波形：{ fp, peaks } 或 { fp, note }
let waveLayers = null;               // 画好的两层（没播放的、播放过的），画布大小或波形变了才重画

async function loadWave() {
  if (cur?.kind !== 'audio' || !video.duration) return;
  const fp = cur.fp;
  if (wave?.fp === fp) return;
  if (waveCache.has(fp)) {
    wave = { fp, ...waveCache.get(fp) };
    drawWave();
    return;
  }
  const done = (w) => {
    if (!w.note || w.keep) waveCache.set(fp, w);
    if (cur?.fp === fp) { wave = { fp, ...w }; drawWave(); }
  };
  if (video.duration > WAVE_MAX_SECONDS || cur.size > WAVE_MAX_BYTES) {
    done({ note: '音频超过 20 分钟，不显示波形', keep: true });
    return;
  }
  wave = { fp, note: '正在读取波形…' };
  drawWave();
  try {
    const buf = await (await fetch(video.src)).arrayBuffer();
    if (cur?.fp !== fp) return;
    const audio = await new OfflineAudioContext(1, 1, WAVE_RATE).decodeAudioData(buf);
    const chans = [...Array(audio.numberOfChannels).keys()].map((i) => audio.getChannelData(i));
    const n = Math.min(WAVE_BARS, audio.length);
    const peaks = new Float32Array(n);
    let top = 0;
    for (let i = 0; i < n; i++) {
      const from = Math.floor((i * audio.length) / n);
      const to = Math.floor(((i + 1) * audio.length) / n);
      let m = 0;
      for (const c of chans) for (let j = from; j < to; j++) m = Math.max(m, Math.abs(c[j]));
      peaks[i] = m;
      top = Math.max(top, m);
    }
    // 按最响的地方放大，声音小的录音也看得出起伏
    if (top > 0) for (let i = 0; i < n; i++) peaks[i] /= top;
    done({ peaks });
  } catch {
    done({ note: '读不出波形' });
  }
}
video.addEventListener('loadedmetadata', () => { renderMeta(); loadWave(); mediaTour(); });

function waveLayer(peaks, W, H, color) {
  const c = document.createElement('canvas');
  c.width = W;
  c.height = H;
  const g = c.getContext('2d');
  g.fillStyle = color;
  const dpr = window.devicePixelRatio || 1;
  const bar = Math.max(1, Math.round(2 * dpr));
  const gap = Math.max(1, Math.round(dpr));
  for (let x = 0; x < W; x += bar + gap) {
    const i0 = Math.floor((x / W) * peaks.length);
    const i1 = Math.max(i0 + 1, Math.floor(((x + bar) / W) * peaks.length));
    let m = 0;
    for (let i = i0; i < i1 && i < peaks.length; i++) m = Math.max(m, peaks[i]);
    const h = Math.max(dpr, m * H * 0.86);
    g.fillRect(x, (H - h) / 2, bar, h);
  }
  return c;
}

function drawWave() {
  if (cur?.kind !== 'audio') return;
  const W = waveCv.width;
  const H = waveCv.height;
  if (!W || !H) return;
  const g = waveCv.getContext('2d');
  const dpr = window.devicePixelRatio || 1;
  g.clearRect(0, 0, W, H);
  const total = totalFrames();
  const x = total ? Math.min(1, frame / total) * W : 0;
  if (wave?.peaks) {
    if (waveLayers?.fp !== wave.fp || waveLayers.W !== W || waveLayers.H !== H) {
      waveLayers = { fp: wave.fp, W, H, base: waveLayer(wave.peaks, W, H, '#4a5568'), played: waveLayer(wave.peaks, W, H, '#5aa9ff') };
    }
    g.drawImage(waveLayers.base, 0, 0);
    g.save();
    g.beginPath();
    g.rect(0, 0, x, H);
    g.clip();
    g.drawImage(waveLayers.played, 0, 0);
    g.restore();
  } else {
    g.fillStyle = '#4a5568';
    g.fillRect(0, H / 2 - dpr, W, 2 * dpr);
    g.fillStyle = '#5aa9ff';
    g.fillRect(0, H / 2 - dpr, x, 2 * dpr);
    if (wave?.note) {
      g.fillStyle = '#8b8f98';
      g.font = `${12 * dpr}px -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif`;
      g.textAlign = 'center';
      g.fillText(wave.note, W / 2, H / 2 - 12 * dpr);
    }
  }
  // 批注的位置：顶上一个小三角
  if (total) {
    g.fillStyle = '#ffcc00';
    for (const a of anns.items) {
      if (a.replyTo) continue;
      const mx = ((a.content.frame + 0.5) / total) * W;
      g.beginPath();
      g.moveTo(mx - 4 * dpr, 0);
      g.lineTo(mx + 4 * dpr, 0);
      g.lineTo(mx, 6 * dpr);
      g.fill();
    }
  }
  g.fillStyle = '#fff';
  g.fillRect(Math.round(x - dpr / 2), 0, Math.max(1, Math.round(dpr)), H);
}

// 在波形上点一下或者拖动，跳到那个位置（写批注时不动）
function scrubWave(e) {
  const r = waveCv.getBoundingClientRect();
  seekFrame(Math.floor(Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)) * totalFrames()));
}
waveCv.addEventListener('pointerdown', (e) => {
  if (!cur || editor || !totalFrames()) return;
  waveCv.setPointerCapture(e.pointerId);
  scrubWave(e);
});
waveCv.addEventListener('pointermove', (e) => { if (waveCv.hasPointerCapture(e.pointerId)) scrubWave(e); });

// ---------- 画标注 ----------

function drawStrokes(ctx, strokes, w, h) {
  for (const s of strokes || []) {
    ctx.save();
    ctx.strokeStyle = ctx.fillStyle = s.color || '#ff3b30';
    ctx.lineWidth = Math.max(1.5, ((s.width || 4) * w) / 1000);
    ctx.lineCap = ctx.lineJoin = 'round';
    const P = (s.points || []).map(([x, y]) => [x * w, y * h]);
    if (s.kind === 'pen' && P.length) {
      ctx.beginPath();
      ctx.moveTo(...P[0]);
      for (const p of P.slice(1)) ctx.lineTo(...p);
      if (P.length === 1) ctx.lineTo(P[0][0] + 0.1, P[0][1]);
      ctx.stroke();
    } else if (s.kind === 'rect' && P.length === 2) {
      ctx.strokeRect(P[0][0], P[0][1], P[1][0] - P[0][0], P[1][1] - P[0][1]);
    } else if (s.kind === 'arrow' && P.length === 2) {
      const [[x1, y1], [x2, y2]] = P;
      const ang = Math.atan2(y2 - y1, x2 - x1);
      const head = Math.max(10, ctx.lineWidth * 4);
      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.lineTo(x2, y2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(x2, y2);
      ctx.lineTo(x2 - head * Math.cos(ang - 0.45), y2 - head * Math.sin(ang - 0.45));
      ctx.lineTo(x2 - head * Math.cos(ang + 0.45), y2 - head * Math.sin(ang + 0.45));
      ctx.closePath();
      ctx.fill();
    } else if (s.kind === 'text' && P.length && s.text) {
      const size = Math.max(10, h * 0.045);
      ctx.font = `600 ${size}px -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif`;
      ctx.textBaseline = 'top';
      const lines = s.text.split('\n');
      const lw = Math.max(...lines.map((l) => ctx.measureText(l).width));
      ctx.fillStyle = 'rgba(0,0,0,.55)';
      ctx.fillRect(P[0][0] - size * 0.2, P[0][1] - size * 0.15, lw + size * 0.4, lines.length * size * 1.25 + size * 0.1);
      ctx.fillStyle = s.color;
      lines.forEach((l, i) => ctx.fillText(l, P[0][0], P[0][1] + i * size * 1.25));
    }
    ctx.restore();
  }
}

function drawOverlay() {
  octx.clearRect(0, 0, overlay.width, overlay.height);
  let strokes = null;
  if (editor) {
    strokes = editor.draft ? editor.strokes.concat([editor.draft]) : editor.strokes;
  } else if (focused && video.paused) {
    const a = anns.items.find((x) => x.id === focused);
    if (a && a.content.frame === frame) strokes = a.content.strokes;
  }
  if (strokes) drawStrokes(octx, strokes, overlay.width, overlay.height);
}

function normPoint(e) {
  const r = overlay.getBoundingClientRect();
  return [round4((e.clientX - r.left) / r.width), round4((e.clientY - r.top) / r.height)];
}

overlay.addEventListener('pointerdown', (e) => {
  if (!editor) return;
  const p = normPoint(e);
  if (editor.tool === 'text') {
    e.preventDefault();
    placeTextInput(e, p);
    return;
  }
  overlay.setPointerCapture(e.pointerId);
  editor.draft = { kind: editor.tool, color: editor.color, width: 4, points: editor.tool === 'pen' ? [p] : [p, p] };
  drawOverlay();
});
overlay.addEventListener('pointermove', (e) => {
  const d = editor?.draft;
  if (!d) return;
  const p = normPoint(e);
  if (d.kind === 'pen') {
    const last = d.points[d.points.length - 1];
    if (Math.hypot(p[0] - last[0], p[1] - last[1]) > 0.002) d.points.push(p);
  } else {
    d.points[1] = p;
  }
  drawOverlay();
});
overlay.addEventListener('pointerup', () => {
  const d = editor?.draft;
  if (!d) return;
  editor.draft = null;
  const a = d.points[0];
  const b = d.points[d.points.length - 1];
  if (d.kind === 'pen' || Math.hypot(a[0] - b[0], a[1] - b[1]) > 0.005) editor.strokes.push(d);
  drawOverlay();
});

let textInput = null;
function placeTextInput(e, p) {
  removeTextInput();
  const wrap = $('#video-wrap');
  const r = wrap.getBoundingClientRect();
  const input = document.createElement('input');
  input.className = 'text-input';
  input.placeholder = '输入文字，回车确定';
  input.style.left = `${Math.min(e.clientX - r.left, r.width - 220)}px`;
  input.style.top = `${e.clientY - r.top}px`;
  wrap.appendChild(input);
  textInput = input;
  input.focus();
  const commit = () => {
    if (textInput !== input) return;
    const t = input.value.trim();
    removeTextInput();
    if (t && editor) {
      editor.strokes.push({ kind: 'text', color: editor.color, width: 4, points: [p], text: t });
      drawOverlay();
    }
  };
  input.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Enter') commit();
    if (ev.key === 'Escape') removeTextInput();
  });
  input.addEventListener('blur', commit);
}
function removeTextInput() {
  if (!textInput) return;
  const t = textInput;
  textInput = null;
  t.remove();
}

// ---------- 写批注 ----------

// mediaReady：文件加载出来了才能批注（视频要有画面截图，图片要有尺寸，音频要有时长）
const mediaReady = () => (cur.kind === 'image' ? still.naturalWidth > 0 && still.dataset.fp === cur.fp
  : cur.kind === 'audio' ? video.duration > 0 : video.videoWidth > 0);

function openEditor(mode, ann) {
  if (!cur || editor) return;
  if (mode === 'create' && !mediaReady()) {
    alert(`${noun()}还没加载出来，暂时不能批注。`);
    return;
  }
  if (mode === 'edit') seekFrame(ann.content.frame);
  else if (!video.paused) seekFrame(frameAtTime());
  editor = {
    mode,
    ann: ann?.id,
    frame: mode === 'edit' ? ann.content.frame : frame,
    strokes: structuredClone(ann?.content.strokes || []),
    attachments: [...(ann?.content.attachments || [])],
    tool: 'pen',
    color: '#ff3b30',
    draft: null,
    mentions: mentionsOf(ann?.content),
  };
  $('#ed-text').value = ann?.content.text || '';
  const where = { video: `${tc(editor.frame)}（帧 ${editor.frame}）`, audio: tc(editor.frame), image: '' }[cur.kind];
  $('#ed-frame').textContent = `${mode === 'edit' ? '修改' : '批注'} ${where}`;
  if (mode === 'edit') setBtn($('#ed-save'), 'save', '保存');
  else setBtn($('#ed-save'), 'send', '发布');
  $('#ed-save').title = mode === 'edit' ? '保存修改' : '发布批注';
  $('#ed-error').textContent = '';
  $('#editor').hidden = false;
  $('#btn-annotate').disabled = true;
  if (cur.kind !== 'audio') overlay.classList.add('drawing'); // 音频没有画面可画
  renderAttachments();
  updateTools();
  drawOverlay();
  $('#ed-text').focus();
  editorTour();
}

function closeEditor() {
  editor = null;
  closeMention();
  removeTextInput();
  $('#editor').hidden = true;
  $('#btn-annotate').disabled = false;
  overlay.classList.remove('drawing');
  drawOverlay();
}

function updateTools() {
  if (!editor) return;
  document.querySelectorAll('.tool').forEach((b) => b.classList.toggle('active', b.dataset.tool === editor.tool));
  document.querySelectorAll('.color').forEach((b) => b.classList.toggle('active', b.dataset.color === editor.color));
}
document.querySelectorAll('.tool').forEach((b) => { b.onclick = () => { editor.tool = b.dataset.tool; updateTools(); }; });
document.querySelectorAll('.color').forEach((b) => { b.onclick = () => { editor.color = b.dataset.color; updateTools(); }; });
$('#ed-undo').onclick = () => { editor?.strokes.pop(); drawOverlay(); };
$('#ed-cancel').onclick = closeEditor;

async function uploadImage(blob) {
  return (await api(inP('/images'), { method: 'POST', body: blob })).name;
}

// 逐张上传图片，传好一张交给 add；add 返回 false 表示已经用不上了（比如编辑框关了），后面的不再上传
async function uploadImages(files, add, fail) {
  for (const f of files) {
    if (!f.type.startsWith('image/')) continue;
    try {
      if (add(await uploadImage(f)) === false) return;
    } catch (e) {
      fail(e.message);
    }
  }
}

const addAttachments = (files) => uploadImages(files, (name) => {
  if (!editor) return false;
  editor.attachments.push(name);
  renderAttachments();
}, (msg) => { $('#ed-error').textContent = msg; });
$('#ed-file').onchange = (e) => { addAttachments([...e.target.files]); e.target.value = ''; };
$('#ed-text').addEventListener('paste', (e) => {
  const files = [...(e.clipboardData?.files || [])];
  if (files.length) { e.preventDefault(); addAttachments(files); }
});

function renderAttachments() {
  $('#ed-attachments').innerHTML = editor.attachments
    .map((n, i) => `<div class="att"><img src="${inP(`/images/${n}`)}"><button data-i="${i}" title="移除">×</button></div>`).join('');
}
$('#ed-attachments').addEventListener('click', (e) => {
  const b = e.target.closest('button');
  if (b && editor) { editor.attachments.splice(+b.dataset.i, 1); renderAttachments(); }
});

// captureShot 是批注的截图：视频是当前帧，图片是原图，音频没有
async function captureShot() {
  if (cur.kind === 'audio') return '';
  if (cur.kind === 'image') return imageShot();
  return captureFrame();
}

const canvasBlob = (c, type, q) => new Promise((res) => c.toBlob(res, type, q));

// 图片的截图就用原图：同一张图的批注共用一份（图片按内容去重），原主人不在时也看得到批注画在哪。
// 程序不收的格式（BMP、AVIF）或者超过 30MB 的，画成 PNG；还是太大就缩到长边 4096 像素存成 JPEG
async function imageShot() {
  try {
    const blob = await (await fetch(still.src)).blob();
    if (blob.size <= 30 << 20) return await uploadImage(blob);
  } catch { /* 下面重新画一张 */ }
  const draw = (scale) => {
    const c = document.createElement('canvas');
    c.width = Math.round(still.naturalWidth * scale);
    c.height = Math.round(still.naturalHeight * scale);
    c.getContext('2d').drawImage(still, 0, 0, c.width, c.height);
    return c;
  };
  let blob = await canvasBlob(draw(1), 'image/png');
  if (blob.size > 30 << 20) blob = await canvasBlob(draw(Math.min(1, 4096 / Math.max(still.naturalWidth, still.naturalHeight))), 'image/jpeg', 0.92);
  return uploadImage(blob);
}

// 截图取视频原始分辨率的当前帧，存成无损 PNG
async function captureFrame() {
  if (video.seeking) await new Promise((r) => video.addEventListener('seeked', r, { once: true }));
  const c = document.createElement('canvas');
  c.width = video.videoWidth;
  c.height = video.videoHeight;
  c.getContext('2d').drawImage(video, 0, 0);
  const blob = await new Promise((res) => c.toBlob(res, 'image/png'));
  return uploadImage(blob);
}

$('#ed-save').onclick = async () => {
  if (!editor) return;
  const btn = $('#ed-save');
  btn.disabled = true;
  $('#ed-error').textContent = '';
  try {
    const text = $('#ed-text').value.trim();
    const content = { text, strokes: editor.strokes, attachments: editor.attachments, mentions: pickMentions(text, editor.mentions) };
    if (!content.text && !content.strokes.length && !content.attachments.length) {
      throw new Error(cur.kind === 'audio' ? '批注是空的：写点文字或者加一张图' : '批注是空的：写点文字、画一笔或者加一张图');
    }
    if (editor.mode === 'create') {
      const shot = await captureShot();
      const r = await post(inP('/annotations'), {
        video: { fp: cur.fp, name: cur.name, owner: cur.owner, ownerName: cur.ownerName, fps: fps() },
        content: { ...content, frame: editor.frame, seconds: editor.frame / fps(), ...(shot ? { shot } : {}) },
      });
      focused = r.id;
    } else {
      await post(inP(`/annotations/${editor.ann}/edit`), { content });
      focused = editor.ann;
    }
    closeEditor();
    await loadAnns();
  } catch (e) {
    $('#ed-error').textContent = e.message;
  } finally {
    btn.disabled = false;
  }
};

// ---------- 批注列表 ----------

async function loadAnns() {
  if (!cur) return;
  const fp = cur.fp;
  try {
    const r = await api(inP(`/annotations?fp=${fp}`));
    if (!cur || cur.fp !== fp) return;
    anns = r;
    annVersion = r.version;
    renderComments();
    drawOverlay();
    applyPendingFocus();
    readCurrentVideo();
  } catch { /* 下次轮询再试 */ }
}

function renderComments() {
  const list = $('#comment-list');
  if (!cur) {
    list.innerHTML = tourDemo ? demoCommentHTML() : '<div class="muted pad">还没有选视频、图片或音频</div>';
    $('#tl-markers').innerHTML = '';
    return;
  }
  drawWave(); // 波形上也标着批注的位置
  const { roots, replies, orphans } = threads();
  const total = totalFrames();
  $('#tl-markers').innerHTML = total
    ? roots.map((a) => `<div class="marker" data-id="${a.id}"
        style="left:${((a.content.frame + 0.5) / total) * 100}%"
        title="${esc(nameOf(a.author, a.authorName))}：${esc(a.content.text.slice(0, 40))}"></div>`).join('')
    : '';
  if (!anns.items.length && !anns.deleted.length) {
    list.innerHTML = `<div class="muted pad">${{
      video: '这个视频还没有批注。暂停到想说的那一帧，点"批注"或按 C。',
      image: '这张图片还没有批注。点"批注"或按 C，在图上标出位置、写下意见。',
      audio: '这段音频还没有批注。播放或者在波形上点到想说的地方，点"批注"或按 C。',
    }[cur.kind]}</div>`;
    return;
  }
  // 重画前记下回复框的输入位置，重画后还原，同步刷新时不打断正在写的回复
  const box = document.activeElement?.closest?.('.reply-box') ? document.activeElement : null;
  const caret = box ? [box.selectionStart, box.selectionEnd] : null;
  list.innerHTML = sortRoots(roots).map((a) => cardHTML(a, replies.get(a.id) || [])).join('')
    + [...orphans].map(([key, rs]) => orphanHTML(key, rs)).join('')
    + anns.deleted.map((d) => `<div class="deleted-row">${esc(d.authorName)} 删除了一条批注 · ${fmtTime(d.time)}</div>`).join('');
  list.querySelectorAll('canvas[data-id]').forEach(drawThumb);
  if (caret) {
    const ta = list.querySelector('.reply-box textarea');
    ta?.focus();
    ta?.setSelectionRange(...caret);
  }
  // 回复框重画过，@ 的列表跟到新的输入框上
  if (mentionPop.ta && !mentionPop.ta.isConnected) {
    const ta = list.querySelector('.reply-box textarea');
    if (ta && ta === document.activeElement) onMentionInput(ta);
    else closeMention();
  }
}

// 批注排序：默认按时间码（程序给的顺序就是），也可以按批注时间。回复始终按时间先后挂在原批注下面
function sortRoots(roots) {
  const mode = $('#sort-anns').value;
  if (mode === 'tc') return roots;
  const dir = mode === 'new' ? -1 : 1;
  return [...roots].sort((x, y) => dir * (x.created - y.created));
}

// 记住这台电脑上选的排序方式（浏览器存不了时就用默认的）
try {
  const saved = localStorage.getItem('annSort');
  if (saved && [...$('#sort-anns').options].some((o) => o.value === saved)) $('#sort-anns').value = saved;
} catch { /* 用默认排序 */ }
$('#sort-anns').addEventListener('change', () => {
  try { localStorage.setItem('annSort', $('#sort-anns').value); } catch { /* 不影响排序 */ }
  renderComments();
});

// 主批注和回复分开：回复挂在原批注下面；原批注被删了，回复归到"原批注已被删除"下面
function threads() {
  const ids = new Set(anns.items.map((a) => a.id));
  const roots = [];
  const replies = new Map();
  const orphans = new Map();
  for (const a of anns.items) {
    if (!a.replyTo) roots.push(a);
    else {
      const m = ids.has(a.replyTo) ? replies : orphans;
      if (!m.has(a.replyTo)) m.set(a.replyTo, []);
      m.get(a.replyTo).push(a);
    }
  }
  for (const m of [replies, orphans]) for (const rs of m.values()) rs.sort((x, y) => x.created - y.created);
  return { roots, replies, orphans };
}

const expanded = new Set(); // 展开了完整内容的卡片
let replyDraft = null;       // 正在写的回复：{ root, to, edit, text, atts, mentions }，to 是在回复哪一条回复，回复原批注时是 null

// 收起来的、写了内容的回复，再点"回复"或"修改"时接着写。键是在改的那条回复，或者回复所在的原批注
const replyDrafts = new Map();

// draftWritten：除了默认带上的 @，写了东西没有；修改时看有没有改动
function draftWritten(d) {
  const text = d.text.trim();
  if (d.edit) return text !== d.was.text.trim() || d.atts.join() !== d.was.atts.join();
  return !!d.atts.length || (!!text && text !== d.to?.at.trim());
}

// stashReply 收起回复框：没写东西就算取消，写了的留着
function stashReply() {
  const d = replyDraft;
  replyDraft = null;
  if (!d || !draftWritten(d)) return;
  replyDrafts.set(d.edit || d.root, d);
  toast(`没写完的内容留着，再点“${d.edit ? '修改' : '回复'}”接着写`);
}

// takeReply 打开回复框：有留着的就接着写，没有就用 fresh
function takeReply(key, fresh) {
  stashReply();
  replyDraft = replyDrafts.get(key) || fresh;
  replyDrafts.delete(key);
}

// repliedTo：r 回复的是别的回复时，返回被回复的人；回复的是原批注时返回 null。
// 记录里带着被回复的内容（quote），和原批注的作者、各个版本的文字对得上的，就是在回复原批注
function repliedTo(r) {
  const q = r.quote;
  const root = anns.items.find((x) => x.id === r.replyTo);
  if (!q || (root && q.author === root.author && root.history.some((h) => h.content.text === q.text))) return null;
  // 默认是"@昵称"开头的，前面只用再加"回复"两个字
  const at = [rawName(q.author, q.authorName), q.authorName].some((n) => n && r.content.text.startsWith(`@${n}`));
  // 原批注删了的，不再显示被回复的内容
  return { lead: at ? '回复 ' : `回复 ${nameOf(q.author, q.authorName)}：`, text: root ? q.text : '' };
}

// replyTo 把正在写的回复换成回复 a 这一条（a 是空的就是回复原批注），默认 @ 对方。写到一半换人，写好的内容留着
function replyTo(a) {
  const d = replyDraft;
  if (d.to?.at && d.text.startsWith(d.to.at)) {
    d.text = d.text.slice(d.to.at.length);
    d.mentions = d.mentions.filter((m) => m.id !== d.to.author || d.text.includes(`@${m.name}`));
  }
  d.to = a ? { id: a.id, author: a.author, name: nameOf(a.author, a.authorName), at: '' } : null;
  const name = a && a.author !== S.me.id && rawName(a.author, a.authorName);
  if (!name || d.text.includes(`@${name}`)) return;
  d.to.at = `@${name} `;
  d.text = d.to.at + d.text;
  d.mentions = [...d.mentions.filter((m) => m.id !== a.author), { id: a.author, name }];
}

// textHTML 是批注文字，@ 的人加上高亮（@ 我的更醒目）。文字里写的是 @ 时的昵称，对方改过名的就不高亮了
function textHTML(c) {
  const html = esc(c.text);
  const names = new Map();
  for (const id of c.mentions || []) {
    const name = rawName(id);
    if (name) names.set(esc('@' + name), id === S.me.id);
  }
  if (!names.size) return html;
  // 长的先匹配，"@小王子"不会被当成"@小王"
  const re = new RegExp([...names.keys()].sort((a, b) => b.length - a.length)
    .map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|'), 'g');
  return html.replace(re, (t) => `<span class="at ${names.get(t) ? 'me' : ''}">${t}</span>`);
}

// 批注内容：收起时附图只显示成 [图片]；展开时显示全文和附图
function contentHTML(c, open, emptyText) {
  const imgs = c.attachments || [];
  const text = c.text ? textHTML(c) : (imgs.length ? '' : `<span class="muted">${emptyText}</span>`);
  if (!open) return `${imgs.length ? `<span class="img-mark">[图片${imgs.length > 1 ? ` ×${imgs.length}` : ''}]</span> ` : ''}${text}`;
  return `${text}${imgs.length ? `<div class="atts">${imgs.map((n) => `<a href="${inP(`/images/${n}`)}" target="_blank" title="查看原图"><img src="${inP(`/images/${n}`)}"></a>`).join('')}</div>` : ''}`;
}

// 卡片：上面是批注人和时间；下面左边缩略图，右边依次是批注内容、时间码、按钮；回复在截图和内容下面，只缩进一点，占满整行。
function cardHTML(a, replies) {
  const open = expanded.has(a.id);
  const edited = a.history.length > 1
    ? btn('history', '历史', 'class="mini" data-act="history" title="改过，点开看修改历史"') : '';
  return `<div class="card ${open ? 'expanded' : ''} ${focused === a.id ? 'active' : ''}" data-id="${a.id}">
    <div class="card-head">
      <span class="author">${esc(nameOf(a.author, a.authorName))}</span>
      <span class="spacer"></span>${edited}
      <span class="muted">${fmtTime(a.created)}</span>
    </div>
    <div class="card-body ${cur.kind === 'audio' ? 'no-thumb' : ''}">
      ${cur.kind === 'audio' ? '' : `<div class="thumb">${a.content.shot ? `<canvas data-id="${a.id}"></canvas>` : '<div class="no-shot">没有截图</div>'}</div>`}
      <div class="card-main">
        <div class="text" data-act="expand" title="${open ? '点击收起' : '点击展开完整批注'}">${contentHTML(a.content, open, '（只有画面标注）')}${open ? '<div class="fold">收起</div>' : ''}</div>
        ${cur.kind === 'image' ? '' : `<div class="tc">${tc(a.content.frame)}</div>`}
        <div class="actions">${a.canEdit ? btn('edit', '修改', 'data-act="edit"') + btn('trash', '删除', 'data-act="delete" class="danger"') : ''}${btn('reply', '回复', 'data-act="reply"')}</div>
        <div class="history" hidden></div>
      </div>
    </div>
    ${replies.length ? `<div class="replies">${replies.map((r) => replyHTML(r, open)).join('')}</div>` : ''}
    ${replyDraft?.root === a.id ? replyBoxHTML() : ''}
  </div>`;
}

function replyHTML(r, open) {
  const to = repliedTo(r);
  return `<div class="reply" data-id="${r.id}">
    <div class="reply-head"><span class="author">${esc(nameOf(r.author, r.authorName))}</span>
      <span class="muted">${fmtTime(r.created)}${r.history.length > 1 ? ' · 已修改' : ''}</span></div>
    <div class="text" data-act="expand">${to ? `<span class="reply-to" title="${esc(to.text.slice(0, 120))}">${esc(to.lead)}</span>` : ''}${contentHTML(r.content, open, '')}</div>
    <div class="actions">${r.canEdit ? btn('edit', '修改', 'data-act="edit"') + btn('trash', '删除', 'data-act="delete" class="danger"') : ''}${btn('reply', '回复', `data-act="reply" title="回复 ${esc(nameOf(r.author, r.authorName))} 的这一条"`)}</div>
  </div>`;
}

// 原批注被删了的回复，单独归成一组
function orphanHTML(key, replies) {
  const open = expanded.has(key);
  return `<div class="card orphan ${open ? 'expanded' : ''}" data-orphan="${key}">
    <div class="orphan-head">原批注已被作者删除</div>
    <div class="replies">${replies.map((r) => replyHTML(r, open)).join('')}</div>
    ${replyDraft?.root === key ? replyBoxHTML() : ''}
  </div>`;
}

function replyBoxHTML() {
  const d = replyDraft;
  return `<div class="reply-box">
    ${d.to ? `<div class="reply-to">回复 ${esc(d.to.name)}</div>` : ''}
    <textarea placeholder="写回复（输入 @ 提醒同事，可以直接粘贴图片），Ctrl+Enter 发送">${esc(d.text)}</textarea>
    ${d.atts.length ? `<div class="reply-atts">${d.atts.map((n, i) => `<div class="att"><img src="${inP(`/images/${n}`)}"><button data-rb="unatt" data-i="${i}" title="移除">×</button></div>`).join('')}</div>` : ''}
    <div class="row"><span class="error" id="rb-err"></span><span class="spacer"></span>
      <label class="btn" title="添加图片，也可以直接粘贴">${ico('image')}<span>图片</span><input type="file" accept="image/*" multiple hidden data-rb="file"></label>
      ${d.edit ? btn('save', '保存', 'class="primary" data-rb="send"') : btn('send', '发送', 'class="primary" data-rb="send"')}</div>
  </div>`;
}

const imgCache = new Map();
function loadImg(name) {
  if (!imgCache.has(name)) {
    imgCache.set(name, new Promise((res, rej) => {
      const i = new Image();
      i.onload = () => res(i);
      i.onerror = () => { imgCache.delete(name); rej(new Error('图片还没同步过来')); };
      i.src = inP(`/images/${name}`);
    }));
  }
  return imgCache.get(name);
}

async function drawThumb(cv) {
  const a = anns.items.find((x) => x.id === cv.dataset.id);
  if (!a) return;
  try {
    const img = await loadImg(a.content.shot);
    // 缩略图显示得很小，画 360 宽就够清楚
    const w = 360;
    const h = Math.round((w * img.height) / img.width);
    cv.width = w;
    cv.height = h;
    const ctx = cv.getContext('2d');
    ctx.drawImage(img, 0, 0, w, h);
    drawStrokes(ctx, a.content.strokes, w, h);
  } catch {
    cv.remove();
  }
}

function focusAnn(id) {
  const a = anns.items.find((x) => x.id === id);
  if (!a || editor) return;
  focused = id;
  seekFrame(a.content.frame);
  document.querySelectorAll('.card').forEach((c) => c.classList.toggle('active', c.dataset.id === id));
  drawOverlay();
}

$('#comment-list').addEventListener('click', async (e) => {
  const card = e.target.closest('.card');
  if (!card || e.target.closest('a')) return;
  if (e.target.closest('.reply-box')) { onReplyBoxClick(e); return; }
  const root = anns.items.find((x) => x.id === card.dataset.id); // 原批注被删了的那组回复没有 root
  const a = anns.items.find((x) => x.id === e.target.closest('.reply')?.dataset.id) || root;
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (!act) {
    if (root) focusAnn(root.id);
    return;
  }
  try {
    if (act === 'expand') {
      const key = card.dataset.id || card.dataset.orphan;
      if (expanded.has(key)) expanded.delete(key);
      else expanded.add(key);
      renderComments();
      return;
    }
    if (act === 'history') {
      const box = card.querySelector('.history');
      box.hidden = !box.hidden;
      box.innerHTML = a.history.slice(0, -1).reverse()
        .map((h) => `<div>${fmtTime(h.time)}：${esc(h.content.text || '（没有文字）')}</div>`).join('');
      return;
    }
    if (act === 'reply') {
      const key = card.dataset.id || card.dataset.orphan;
      if (!replyDraft || replyDraft.edit || replyDraft.root !== key) takeReply(key, { root: key, edit: null, text: '', atts: [], mentions: [] });
      replyTo(a === root ? null : a);
      renderComments();
      const ta = $('#comment-list .reply-box textarea');
      ta?.focus();
      ta?.setSelectionRange(ta.value.length, ta.value.length);
      return;
    }
    if (act === 'edit') {
      if (a.replyTo) {
        // 回复就在卡片里改，不进画面标注编辑器
        const was = { text: a.content.text, atts: a.content.attachments || [] };
        if (replyDraft?.edit !== a.id) takeReply(a.id, { root: a.replyTo, edit: a.id, text: was.text, atts: [...was.atts], mentions: mentionsOf(a.content), was });
        renderComments();
        $('#comment-list .reply-box textarea')?.focus();
        return;
      }
      if (editor) return;
      focusAnn(a.id);
      openEditor('edit', a);
      return;
    }
    if (act === 'delete') {
      const what = a.replyTo ? '回复' : '批注';
      const preview = (a.content.text || '（没有文字）').slice(0, 60);
      const ok = await askConfirm(`删除这条${what}？`,
        `「${preview}」\n\n删除后，所有电脑上的这条${what}${a.replyTo || cur.kind === 'audio' ? '' : '和截图'}都会被清除，不能恢复。`, '删除');
      if (!ok) return;
      await post(inP(`/annotations/${a.id}/delete`));
      await loadAnns();
    }
  } catch (err) {
    alert(err.message);
  }
});

// ---------- 回复框 ----------

async function onReplyBoxClick(e) {
  const btn = e.target.closest('[data-rb]');
  if (!btn || !replyDraft) return;
  if (btn.dataset.rb === 'unatt') {
    replyDraft.atts.splice(+btn.dataset.i, 1);
    renderComments();
  } else if (btn.dataset.rb === 'send') {
    sendReply();
  }
}

// 点回复框外面、按 Esc 就收起。写了内容时点播放器不收，方便边看边写；
// 在框里按下、拖到外面才松开的（选文字）也不算点外面
let pressedInReply = false;
document.addEventListener('pointerdown', (e) => { pressedInReply = !!e.target.closest('.reply-box'); });
document.addEventListener('click', (e) => {
  if (!replyDraft || pressedInReply || e.target.closest('.reply-box, [data-act=reply], [data-act=edit], #mention-pop, #modal')) return;
  if (e.target.closest('#stage') && draftWritten(replyDraft)) return;
  stashReply();
  renderComments();
});

async function sendReply() {
  const d = replyDraft;
  const text = d.text.trim();
  if ((!text || text === d.to?.at.trim()) && !d.atts.length) { // 只有默认带上的 @ 也算没写
    $('#rb-err').textContent = '写点文字或者加一张图';
    return;
  }
  try {
    const mentions = pickMentions(text, d.mentions);
    if (d.edit) await post(inP(`/annotations/${d.edit}/edit`), { content: { text, attachments: d.atts, mentions } });
    else await post(inP('/annotations'), { replyTo: d.to?.id || d.root, content: { text, attachments: d.atts, mentions } });
    replyDraft = null;
    await loadAnns();
  } catch (err) {
    $('#rb-err').textContent = err.message;
  }
}

const addReplyImages = (files) => uploadImages(files, (name) => {
  if (!replyDraft) return false;
  replyDraft.atts.push(name);
  renderComments();
}, (msg) => { $('#rb-err').textContent = msg; });

$('#comment-list').addEventListener('input', (e) => {
  if (replyDraft && e.target.matches('.reply-box textarea')) replyDraft.text = e.target.value;
  if (e.target.matches('.reply-box textarea')) onMentionInput(e.target);
});
$('#comment-list').addEventListener('change', (e) => {
  if (e.target.matches('[data-rb=file]')) {
    addReplyImages([...e.target.files]);
    e.target.value = '';
  }
});
$('#comment-list').addEventListener('paste', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  const files = [...(e.clipboardData?.files || [])];
  if (files.length) {
    e.preventDefault();
    addReplyImages(files);
  }
});
$('#comment-list').addEventListener('keydown', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    sendReply();
  } else if (e.key === 'Escape') {
    stashReply();
    renderComments();
  }
});

// ---------- @ 同事 ----------
// 写批注、回复时输入 @ 弹出成员列表，选中后插入"@昵称 "，并记下这个人的设备 ID。
// 发布时只留下文字里还在的 @（pickMentions），删掉"@昵称"就等于不 @ 了。

const mentionPop = { el: $('#mention-pop'), ta: null, start: 0, items: [], sel: 0 };

// mentionsOf 是修改批注时草稿里已有的 @：设备 ID 和现在的昵称
const mentionsOf = (c) => (c?.mentions || []).map((id) => ({ id, name: rawName(id) })).filter((m) => m.name);
const pickMentions = (text, picked) => [...new Set((picked || []).filter((m) => text.includes(`@${m.name}`)).map((m) => m.id))];
const draftOf = (ta) => (ta.id === 'ed-text' ? editor : ta.closest('.reply-box') ? replyDraft : null);

function onMentionInput(ta) {
  const before = ta.value.slice(0, ta.selectionStart);
  const m = before.match(/@([^\s@]{0,20})$/);
  if (!m || !draftOf(ta)) { closeMention(); return; }
  const q = m[1].toLowerCase();
  // 在线的在前，名字开头就对上的在前
  const items = (S.people || []).filter((p) => p.name.toLowerCase().includes(q))
    .sort((a, b) => (b.online - a.online) || (b.name.toLowerCase().startsWith(q) - a.name.toLowerCase().startsWith(q)) || a.name.localeCompare(b.name, 'zh'))
    .slice(0, 8);
  if (!items.length) { closeMention(); return; }
  Object.assign(mentionPop, { ta, start: before.length - m[0].length, items, sel: 0 });
  renderMention();
}

function renderMention() {
  const { el, ta, items, sel } = mentionPop;
  el.innerHTML = items.map((p, i) => `<div class="mp-item ${i === sel ? 'sel' : ''}" data-i="${i}">
    <span class="dot ${p.online ? 'on' : ''}"></span>${esc(p.name)}<span class="muted">${esc(p.code)}</span></div>`).join('');
  el.hidden = false;
  // 放在输入框下面，下面放不下就放上面
  const r = ta.getBoundingClientRect();
  const h = el.offsetHeight;
  el.style.left = `${Math.max(8, Math.min(r.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${r.bottom + 4 + h > innerHeight ? r.top - h - 4 : r.bottom + 4}px`;
}

function closeMention() {
  mentionPop.el.hidden = true;
  mentionPop.ta = null;
}

function pickMention(i) {
  const { ta, start, items } = mentionPop;
  const p = items[i];
  const d = ta && draftOf(ta);
  if (!p || !d) { closeMention(); return; }
  const ins = `@${p.name} `;
  ta.value = ta.value.slice(0, start) + ins + ta.value.slice(ta.selectionStart);
  const caret = start + ins.length;
  ta.setSelectionRange(caret, caret);
  d.mentions = [...(d.mentions || []).filter((m) => m.id !== p.id), { id: p.id, name: p.name }];
  if (d === replyDraft) replyDraft.text = ta.value;
  closeMention();
  ta.focus();
}

$('#ed-text').addEventListener('input', (e) => onMentionInput(e.target));
// 捕获阶段处理，列表开着时上下键、回车、Tab、Esc 只给列表用（回车不换行，Ctrl+Enter 也不发送）
document.addEventListener('keydown', (e) => {
  if (mentionPop.el.hidden || e.target !== mentionPop.ta) return;
  const n = mentionPop.items.length;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    mentionPop.sel = (mentionPop.sel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
    renderMention();
  } else if (e.key === 'Enter' || e.key === 'Tab') {
    pickMention(mentionPop.sel);
  } else if (e.key === 'Escape') {
    closeMention();
  } else {
    return;
  }
  e.preventDefault();
  e.stopPropagation();
}, true);
mentionPop.el.addEventListener('mousedown', (e) => {
  e.preventDefault(); // 不让输入框失去焦点
  const item = e.target.closest('[data-i]');
  if (item) pickMention(+item.dataset.i);
});
document.addEventListener('focusout', (e) => { if (e.target === mentionPop.ta) closeMention(); });

// ---------- 提醒 ----------
// 我分享的文件收到的批注、@ 我的、回复我的。程序从批注记录算出来，已读状态记在本机。
// 侧栏顶部"提醒"上是这个项目的未读数，别的项目的在标签页上；网页开着时新来的弹浏览器通知（网页在前台时只在页面上提示）。

// 每个项目各记各的：key 是上次看到的概况，变了才再取列表；known 是已经见过的提醒，只给之后新来的弹通知，打开网页时已有的不弹
const inboxes = new Map();
const inboxItems = () => inboxes.get(pid)?.items || [];
let pendingFocus = null;    // 从提醒打开视频后，批注加载完要跳到哪一条
let pendingInbox = false;   // 从托盘的"N 条新提醒"打开网页，设置好后打开提醒窗口

const kindText = (it) => (it.kind === 'mention' ? (it.isReply ? '在回复里 @了你' : '@了你')
  : it.kind === 'reply' ? '回复了你' : it.isReply ? `在你的${NOUN[kindOf(it.video.name)]}里回复了` : `批注了你的${NOUN[kindOf(it.video.name)]}`);

// inboxVideoName 是提醒里的视频名称：优先用现在列表里的（带版本号），找不到用批注里记的文件名
function inboxVideoName(it) {
  const lists = [S.mine || [], ...(S.peers || []).map((p) => p.videos || [])];
  for (const l of lists) {
    const v = l.find((x) => x.fp === it.video.fp);
    if (v) return versionedName(v);
  }
  return it.video.name.replace(/\.[^.]+$/, '');
}

// inboxWhere 是提醒里的"哪个文件、什么时间"：图片没有时间
function inboxWhere(it) {
  const t = tc(it.frame, kindOf(it.video.name), it.video.fps > 0 ? it.video.fps : 25);
  return `${inboxVideoName(it)}${t ? ` · ${t}` : ''}`;
}

async function checkInbox() {
  const here = S.projects.find((p) => p.id === pid) || {};
  const badge = $('#btn-inbox .badge');
  badge.hidden = !here.unread;
  badge.textContent = here.unread > 99 ? '99+' : here.unread;
  $('#btn-inbox').title = here.unread ? `${here.unread} 条新提醒：我分享的文件收到的批注、@ 我的、回复我的` : '我分享的文件收到的批注、@ 我的、回复我的';
  await Promise.all(activeProjects().map(loadInbox));
  if (pendingInbox && !modalKind) {
    pendingInbox = false;
    // 从托盘来的：这个项目没有新提醒的话，换到有新提醒的那个
    const to = here.unread ? pid : activeProjects().find((p) => p.unread)?.id || pid;
    if (await switchProject(to)) openInbox();
  }
}

// loadInbox 看一个项目有没有新提醒，有的话取列表、弹通知
async function loadInbox(p) {
  const key = `${p.newest}|${p.unread}`;
  const ib = inboxes.get(p.id) || { key: '', items: [], known: null };
  if (key === ib.key) return;
  ib.key = key;
  inboxes.set(p.id, ib);
  try { ib.items = (await api(`/api/p/${p.id}/inbox`)).items || []; } catch { ib.key = ''; return; }
  if (ib.known === null) {
    ib.known = new Set(ib.items.map((it) => it.id));
  } else {
    const fresh = ib.items.filter((it) => !ib.known.has(it.id));
    fresh.forEach((it) => ib.known.add(it.id));
    fresh.slice(0, 3).reverse().forEach((it) => announce(it, p)); // 一下子来很多时只弹最新的几条
  }
  if (p.id !== pid) return;
  if (modalKind === 'inbox') renderInboxList();
  renderVideos();
  // 正在看的视频来了新批注：批注和提醒是分开取的，批注先到的话，要等提醒到了再记成看过
  if (annVersion !== null) readCurrentVideo();
}

// announce 告诉用户来了新提醒：网页在后台时弹浏览器通知（点通知跳过去），在前台时页面上提示一下
function announce(it, p) {
  const elsewhere = p.id !== pid;
  const who = elsewhere ? it.authorName : personName(it.author, it.authorName);
  const title = `${elsewhere ? `[${p.name}] ` : ''}${who} ${kindText(it)}`;
  if (!document.hidden && document.hasFocus()) {
    if (elsewhere || !cur || cur.fp !== it.video.fp) toast(`${title}：${it.text}`);
    return;
  }
  if (!('Notification' in window) || Notification.permission !== 'granted') return;
  // tag 用记录 ID：开着几个标签页也只弹一次
  const n = new Notification(title, { body: `${it.text}\n${inboxWhere(it)}`, tag: it.id, icon: '/favicon.png' });
  n.onclick = () => { window.focus(); n.close(); openInboxItem(it, p.id); };
}

function openInbox() {
  openModal('inbox', `<h2>提醒</h2>
    <div class="row"><span class="muted">我分享的文件收到的批注、@ 我的、回复我的</span><span class="spacer"></span><span id="ib-actions" class="row"></span></div>
    <div id="inbox-list" class="inbox-list"></div>
    <div class="modal-actions"><span class="error" id="ib-err"></span>${btn('x', '关闭', 'id="ib-close"')}</div>`);
  $('#ib-close').onclick = closeModal;
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-ib]')?.dataset.ib;
    const item = e.target.closest('.inbox-item');
    try {
      if (act === 'all') {
        await post(inP('/inbox/read'), { all: true });
        await refresh();
      } else if (act === 'notify') {
        await Notification.requestPermission();
        renderInboxList();
      } else if (item) {
        const it = inboxItems().find((x) => x.id === item.dataset.id);
        if (it) openInboxItem(it);
      }
    } catch (err) {
      $('#ib-err').textContent = err.message;
    }
  };
  renderInboxList();
}

function renderInboxList() {
  const box = $('#inbox-list');
  if (!box) return;
  const unread = inboxItems().filter((it) => !it.read).length;
  const canAsk = 'Notification' in window && Notification.permission === 'default';
  const actions = (canAsk ? btn('bell', '通知', 'data-ib="notify" title="开启桌面通知：网页开着、在后台时，新提醒弹出系统通知"') : '')
    + btn('check-all', '已读', `data-ib="all" title="全部标为已读" ${unread ? '' : 'disabled'}`);
  if ($('#ib-actions').innerHTML !== actions) $('#ib-actions').innerHTML = actions;
  const html = inboxItems().map((it) => `<div class="inbox-item ${it.read ? '' : 'unread'}" data-id="${esc(it.id)}">
      <div class="ib-head"><b>${esc(personName(it.author, it.authorName))}</b><span>${kindText(it)}</span><span class="muted" title="${fmtTime(it.time)}">${fmtAgo(it.time)}</span></div>
      <div class="ib-text">${esc(it.text)}</div>
      <div class="muted ib-where">${esc(inboxWhere(it))}</div>
    </div>`).join('') || '<div class="muted pad">还没有提醒。同事批注你分享的文件、@ 你、回复你时会出现在这里。</div>';
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

// openInboxItem 打开提醒对应的视频，批注加载完后跳到那一条（applyPendingFocus）
async function openInboxItem(it, project = pid) {
  if (!await switchProject(project, false)) return;
  post(inP('/inbox/read'), { ids: [it.id] }).then(refresh).catch(() => {});
  if (modalKind === 'inbox') closeModal();
  const v = it.video;
  pendingFocus = { fp: v.fp, root: it.root, id: it.ann };
  if (cur && cur.fp === v.fp) {
    applyPendingFocus();
    return;
  }
  // 原主人的列表里有就打开他的；没有的话找任何有这个视频的人（比如存着备份的同事）
  const owners = [{ id: S.me.id, videos: S.mine || [] }, ...(S.peers || []).map((p) => ({ id: p.id, videos: p.videos || [] }))];
  const hit = owners.find((o) => o.id === v.owner && o.videos.some((x) => x.fp === v.fp))
    || owners.find((o) => o.videos.some((x) => x.fp === v.fp));
  if (!selectVideo(hit?.id || v.owner, v.fp, v)) pendingFocus = null;
}

function applyPendingFocus() {
  const p = pendingFocus;
  if (!p || !cur || cur.fp !== p.fp || annVersion === null) return;
  pendingFocus = null;
  const root = anns.items.find((a) => a.id === p.root);
  if (!root) {
    toast('这条批注已经被作者删除了');
    return;
  }
  expanded.add(root.id);
  focusAnn(root.id);
  renderComments();
  const card = $(`.card[data-id="${root.id}"]`);
  const target = (p.id !== p.root && card?.querySelector(`.reply[data-id="${p.id}"]`)) || card;
  if (!target) return;
  target.scrollIntoView({ block: 'center', behavior: 'smooth' });
  target.classList.remove('flash');
  void target.offsetWidth; // 重新触发动画
  target.classList.add('flash');
}

// readCurrentVideo 打开了一个视频、批注也加载出来了，这个视频的提醒就算看过（网页在后台时不算）
function readCurrentVideo() {
  if (!cur || document.hidden || !inboxItems().some((it) => !it.read && it.video.fp === cur.fp)) return;
  const fp = cur.fp;
  inboxItems().forEach((it) => { if (it.video.fp === fp) it.read = true; });
  renderVideos();
  post(inP('/inbox/read'), { fp }).then(refresh).catch(() => {});
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) readCurrentVideo(); });

$('#btn-inbox').onclick = () => S?.project && openInbox();

// ---------- 系统权限 ----------
// 询问框由系统一个个弹，程序只能触发、看结果、打开对应的设置，见 perms.go

const PERMS = {
  folder: { name: '共享文件夹', why: '读取放在桌面等位置的共享文件夹', path: '隐私与安全性 → 文件与文件夹 → 局域网审片', off: '打不开共享文件夹' },
  firewall: { name: '传入连接', why: '让同事能连到这台电脑，看你的视频', path: '网络 → 防火墙 → 选项', off: '同事连不到这台电脑' },
  network: { name: '本地网络', why: '找到同事，拿他们的视频和批注', path: '隐私与安全性 → 本地网络', off: '连不上同事，看不到他们的视频和新批注' },
};
const permPath = (id) => (S.os === 'windows' ? '控制面板 → Windows 防火墙 → 允许应用通过防火墙，专用和公用两项都勾上' : `系统设置 → ${PERMS[id].path}`);
let permsAsked = false; // 引导页上点过"允许"了

function renderPermBar() {
  const off = S.paused ? [] : S.perms.items.filter((p) => p.state === 'denied');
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
    <div class="modal-actions"><span class="error" id="pm-err"></span><span id="pm-actions" class="row"></span></div>`);
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-pm]')?.dataset;
    if (!act) return;
    $('#pm-err').textContent = '';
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
      $('#pm-err').textContent = err.message;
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
    else if (!ask && p.state !== 'ok') tip = `${p.state === 'unknown' ? `用手机连同一个 WiFi，打开 ${myAddrs()}，能打开就是通的。` : ''}位置：${esc(permPath(p.id))}`;
    return `<div class="perm"><div class="p-what"><b>${PERMS[p.id].name}</b> <span class="muted">${PERMS[p.id].why}</span>${tip ? `<div class="hint">${tip}</div>` : ''}</div>
      <span class="p-state ${cls}">${ico(icon)}${word}</span>${tip ? btn('settings', '设置', `data-pm="open" data-id="${p.id}" title="打开系统设置"`) : ''}</div>`;
  }).join(''));
  put('#pm-actions', !permsAsked ? btn('check', '允许', 'class="primary" data-pm="ask" title="让系统依次询问这几项权限"')
    : waiting ? btn('spinner', '等待', 'disabled')
      : S.me.name ? btn('x', '关闭', 'data-pm="next"') : btn('start', '继续', 'class="primary" data-pm="next" title="填用户名，加入项目"'));
}

// ---------- 成员 ----------

function openPeople() {
  openModal('people', `<h2>成员</h2>
    <p class="muted">项目「${esc(S.project.name)}」里的人，一台电脑就是一个人，绿点表示在线。同事打开程序、加入这个项目后会自动出现。</p>
    <div id="people-list" class="people-list"></div>
    <div id="outsiders"></div>
    <div class="section">
      <div class="section-title">按 IP 添加电脑 <span class="hint">（同事过一会儿还没出现，比如不在同一网段）</span></div>
      <div class="add-peer"><input type="text" id="ap-addr" placeholder="对方电脑的 IP，例如 192.168.1.20">${btn('plus', '添加', 'class="primary" id="ap-ok" title="按 IP 添加电脑"')}</div>
      <p class="muted">你的地址：${myAddrs()}</p>
    </div>
    <div class="modal-actions"><span class="error" id="ap-err"></span>${btn('x', '关闭', 'id="ap-close"')}</div>`);
  $('#ap-close').onclick = closeModal;
  const ok = async () => {
    try {
      const r = await post('/api/peers', { addr: $('#ap-addr').value });
      $('#ap-addr').value = '';
      $('#ap-err').textContent = '';
      lastListKey = '';
      await refresh();
      toast(`已添加：${r.name}`);
    } catch (e) {
      $('#ap-err').textContent = e.message;
    }
  };
  $('#ap-ok').onclick = ok;
  $('#ap-addr').addEventListener('keydown', (e) => { if (e.key === 'Enter') ok(); });
  $('#people-list').onclick = (e) => {
    const id = e.target.closest('[data-rm]')?.dataset.rm;
    if (id) removePerson(id);
  };
  renderPeopleList();
}

// removePerson 把离线的人从成员列表里移除。确认窗口会盖住成员窗口，确认或取消后再打开成员窗口。
async function removePerson(id) {
  const name = personName(id);
  const ok = await askConfirm('移除成员', `从成员列表里移除「${name}」？\n\n写过的批注不受影响。对方再上线时，会自动回到列表里。`, '移除', 'x');
  let err = '';
  if (ok) {
    try {
      await post(inP('/people/remove'), { id });
      lastListKey = '';
      await refresh();
    } catch (e) {
      err = e.message;
    }
  }
  openPeople();
  if (err) $('#ap-err').textContent = err;
  else if (ok) toast(`已移除「${name}」`);
}

function renderPeopleList() {
  const box = $('#people-list');
  if (!box) return;
  const row = (p, me) => {
    const info = [];
    if (me) info.push('本机');
    else if (p.online) info.push(p.addr ? p.addr.replace(/:\d+$/, '') : '', '在线');
    else info.push(p.lastSeen ? `最后在线 ${fmtAgo(p.lastSeen)}` : '只在批注里出现过');
    if (p.version) info.push(p.version);
    const rm = me || p.online ? '' : btn('x', '移除', `class="mini" data-rm="${esc(p.id)}" title="从成员列表里移除，比如离职的同事、不再用的电脑；对方再上线时会自动回来"`);
    return `<div class="person"><span class="dot ${me || p.online ? 'on' : ''}"></span>
      <b>${esc(me ? nameOf(S.me.id) : personName(p.id, p.name))}</b>${p.id === S.project.info?.lead ? '<span class="tag lead">负责人</span>' : ''}<span class="muted p-code">${esc(p.code)}</span>
      <span class="muted p-info">${esc(info.filter(Boolean).join(' · '))}</span>${rm}</div>`;
  };
  const html = row({ ...S.me, version: S.version }, true) + (S.people || []).map((p) => row(p, false)).join('');
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
  // 附近开着程序、不在这个项目里的：同事没出现时，看得出他是没开程序，还是没加入（或者输错了码）
  const out = S.project.outsiders || [];
  const near = out.length ? `<p class="muted">附近还有 ${out.length} 台电脑开着程序，但不在这个项目里：${out.map((d) => `<span title="设备码 ${esc(d.code)}，${esc(d.addr.replace(/:\d+$/, ''))}${d.version ? `，${esc(d.version)}` : ''}">${esc(d.name || '还没起名')}</span>`).join('、')}。是同事的话，请他用这个项目的验证码加入。</p>` : '';
  if ($('#outsiders').innerHTML !== near) $('#outsiders').innerHTML = near;
}

$('#btn-people').onclick = () => S?.project && openPeople();

// ---------- 分享视频链接 ----------
// 链接用这台电脑的局域网地址，同事点开后由这台电脑的引导页转到他自己电脑上的程序，
// 直接跳到这个视频的这个版本；他还没装程序的话，引导页上能下载。

async function shareVideo() {
  if (!cur) return;
  const addr = (S.addrs || [])[0];
  if (!addr) {
    alert('这台电脑没连上局域网，同事打不开分享链接。');
    return;
  }
  // n 是项目名称：对方在几个项目里都有这个文件时分得清，还没加入时告诉他是哪个项目（验证码不写在链接里）。k 只给引导页用，标题写"分享了一张图片""一段音频"
  const link = `http://${addr}:${S.port}/#${new URLSearchParams({ v: cur.fp, o: cur.owner, n: S.project.name, ...(cur.kind === 'video' ? {} : { k: cur.kind }) })}`;
  const what = versionedName(cur);
  await copyShare(`${S.me.name} 分享了${noun()}「${what}」（项目「${S.project.name}」）：\n${link}\n（在同一个局域网里的电脑上打开，用局域网审片程序看；还没装的话，打开链接按提示下载）`,
    '链接已复制，可以直接粘贴到飞书、微信');
}

// copyShare 复制一段要发给同事的文字。浏览器不让写剪贴板时，显示出来让用户自己复制
async function copyShare(text, done, note = '') {
  try {
    await navigator.clipboard.writeText(text);
    toast(done, note ? 5000 : 2500);
  } catch {
    openModal('share', `<h2>复制分享链接</h2><textarea class="share-text" readonly>${esc(text)}</textarea>${note ? `<p class="muted">${note}</p>` : ''}
      <div class="modal-actions">${btn('x', '关闭', 'class="primary" id="sh-ok"')}</div>`);
    $('.share-text').select();
    $('#sh-ok').onclick = closeModal;
  }
}

// shareProject 复制邀请链接：对方点开就填好验证码，确认后加入。验证码写在 # 后面，打开链接时不会发到网络上，
// 但拿到链接的人都能加入，所以提醒一句
async function shareProject(id) {
  const addr = (S.addrs || [])[0];
  if (!addr) {
    alert('这台电脑没连上局域网，同事打不开邀请链接。');
    return;
  }
  let p = S.project;
  if (p?.id !== id) { // 不是正在看的项目，验证码要另外问
    try { p = (await api(`/api/state?p=${id}`)).project; } catch (e) { alert(e.message); return; }
    if (p?.id !== id) return;
  }
  const link = `http://${addr}:${S.port}/#${new URLSearchParams({ c: p.code, n: p.name })}`;
  const note = '链接里带着验证码，拿到的人都能加入，只发给要加入的人';
  await copyShare(`${S.me.name} 邀请你加入项目「${p.name}」：\n${link}\n（在同一个局域网里的电脑上打开，确认后就能加入；还没装局域网审片的话，打开链接按提示下载）`,
    `邀请链接已复制。${note}`, note);
}


// ---------- 导出批注 ----------
// 在网页里把截图和画面标注合成好，生成一个独立的 .html 文件（图片都嵌在里面），浏览器打开就能看，也能打印成 PDF。

// 图片缩到最宽 960 像素、存成 JPEG，导出文件不会太大
async function imageDataURL(name, strokes) {
  const img = await loadImg(name);
  const w = Math.min(960, img.width);
  const h = Math.round((w * img.height) / img.width);
  const c = document.createElement('canvas');
  c.width = w;
  c.height = h;
  const ctx = c.getContext('2d');
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, w, h);
  ctx.drawImage(img, 0, 0, w, h);
  if (strokes) drawStrokes(ctx, strokes, w, h);
  return c.toDataURL('image/jpeg', 0.85);
}

async function exportImgs(names) {
  const out = [];
  for (const n of names || []) {
    try {
      out.push(`<img src="${await imageDataURL(n)}">`);
    } catch {
      out.push('<span class="muted">（图片还没同步过来）</span>');
    }
  }
  return out.length ? `<div class="atts">${out.join('')}</div>` : '';
}

async function exportReplies(rs) {
  const out = [];
  for (const r of rs || []) {
    const to = repliedTo(r);
    out.push(`<div class="reply"><b>${esc(nameOf(r.author, r.authorName))}</b> <span class="muted">${fmtTime(r.created)}</span>
      <div class="text">${to ? `<span class="muted">${esc(to.lead)}</span>` : ''}${esc(r.content.text)}</div>${await exportImgs(r.content.attachments)}</div>`);
  }
  return out.join('');
}

let exporting = false;

async function exportAnnotations() {
  if (!cur || exporting) return;
  const { roots, replies, orphans } = threads();
  if (!roots.length && !orphans.size) {
    toast('这个版本还没有批注');
    return;
  }
  exporting = true;
  toast('正在生成导出文件…');
  try {
    // 列：视频有时间码和截图；图片只有截图（画着标注的原图），没有时间；音频只有时间，没有截图
    const hasTC = cur.kind !== 'image';
    const hasShot = cur.kind !== 'audio';
    const tcCell = (f) => (!hasTC ? '' : `<td class="tc">${tc(f)}${cur.kind === 'video' ? `<div class="muted">帧 ${f}</div>` : ''}</td>`);
    const rows = [];
    for (const [i, a] of roots.entries()) {
      let shot = '<span class="muted">没有截图</span>';
      if (a.content.shot) {
        try {
          shot = `<img src="${await imageDataURL(a.content.shot, a.content.strokes)}">`;
        } catch {
          shot = '<span class="muted">（截图还没同步过来）</span>';
        }
      }
      rows.push(`<tr><td>${i + 1}</td>
        ${tcCell(a.content.frame)}
        ${hasShot ? `<td class="shot">${shot}</td>` : ''}
        <td><div class="text">${esc(a.content.text)}</div>${await exportImgs(a.content.attachments)}</td>
        <td>${esc(nameOf(a.author, a.authorName))}<div class="muted">${fmtTime(a.created)}${a.history.length > 1 ? ' 已修改' : ''}</div></td>
        <td>${await exportReplies(replies.get(a.id))}</td></tr>`);
    }
    // 原批注被删了的回复：导出时带上回复里存着的原批注内容
    for (const rs of orphans.values()) {
      const q = rs[0].quote;
      rows.push(`<tr><td>—</td>${tcCell(rs[0].content.frame)}${hasShot ? '<td class="shot"><span class="muted">—</span></td>' : ''}
        <td><span class="muted">原批注已被删除${q ? `。原文（${esc(q.authorName)}）：` : ''}</span><div class="text">${q ? esc(q.text) : ''}</div></td>
        <td>${q ? esc(q.authorName) : ''}</td><td>${await exportReplies(rs)}</td></tr>`);
    }
    const title = `${versionedName(cur)} 批注`;
    const now = new Date();
    const html = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>${esc(title)}</title>
<style>
  body { font: 14px/1.5 -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif; color: #222; margin: 24px; }
  h1 { font-size: 20px; margin: 0 0 4px; }
  .meta, .muted { color: #888; font-size: 12px; }
  .meta { margin-bottom: 16px; }
  table { border-collapse: collapse; width: 100%; }
  th, td { border: 1px solid #d0d0d0; padding: 8px; vertical-align: top; text-align: left; }
  th { background: #f3f4f6; white-space: nowrap; }
  tr { page-break-inside: avoid; }
  .tc { font-family: Menlo, Consolas, monospace; white-space: nowrap; }
  .shot img { max-width: 320px; max-height: 360px; display: block; }
  .text { white-space: pre-wrap; word-break: break-word; }
  .atts img { max-width: 200px; max-height: 200px; margin: 6px 6px 0 0; vertical-align: top; }
  .reply + .reply { margin-top: 8px; padding-top: 8px; border-top: 1px dashed #ddd; }
  @media print { body { margin: 0; } }
</style></head><body>
<h1>${esc(title)}</h1>
<div class="meta">本地文件：${esc(cur.name)} · 分享者：${esc(cur.ownerName)} · 共 ${roots.length} 条批注 · ${esc(S.me.name)} 导出于 ${now.getFullYear()}-${fmtTime(now.getTime())}</div>
<table><thead><tr><th>#</th>${hasTC ? `<th>${cur.kind === 'audio' ? '时间' : '时间码'}</th>` : ''}${hasShot ? `<th>${cur.kind === 'image' ? '标注' : '截图'}</th>` : ''}<th>批注</th><th>批注人</th><th>回复</th></tr></thead>
<tbody>${rows.join('\n')}</tbody></table>
</body></html>`;
    const stamp = `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}-${pad2(now.getHours())}${pad2(now.getMinutes())}`;
    const filename = `${versionedName(cur)}_批注_${stamp}.html`;
    const url = URL.createObjectURL(new Blob([html], { type: 'text/html' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
    toast(`已导出：${filename}`);
  } catch (err) {
    alert(`导出失败：${err.message}`);
  } finally {
    exporting = false;
  }
}

let pendingLink = null; // 打开的分享链接要跳到哪个视频
let pendingInvite = null; // 打开的邀请链接：{ code, name }，添加项目的窗口打开时用掉

function parseLink() {
  if (location.hash === '#inbox') { // 托盘菜单里的"N 条新提醒"
    pendingInbox = true;
    history.replaceState(null, '', location.pathname);
    return;
  }
  const p = new URLSearchParams(location.hash.slice(1));
  if (p.get('c')) {
    pendingInvite = { code: p.get('c').slice(0, 80), name: (p.get('n') || '').slice(0, 40) };
    history.replaceState(null, '', location.pathname);
    return;
  }
  if (!p.get('v')) return;
  pendingLink = { fp: p.get('v'), owner: p.get('o') || '', project: p.get('n') || '', since: Date.now() };
  history.replaceState(null, '', location.pathname);
}

// 刚打开程序时同事的电脑可能还没发现，找不到就等几秒再试
async function tryOpenLink() {
  const L = pendingLink;
  if (!L || L.busy || !S?.project || modalKind) return;
  L.busy = true;
  try {
    const { project } = await api(`/api/find?${new URLSearchParams({ v: L.fp, o: L.owner, n: L.project })}`);
    if (pendingLink !== L) return;
    if (!project) {
      if (Date.now() - L.since < 20000) { toast('正在查找分享的文件…'); return; }
      pendingLink = null;
      const known = S.projects.find((p) => p.name === L.project);
      alert(L.project && !known ? `找不到分享的文件。你可能还没加入项目「${L.project}」：找分享的人要验证码，点标签页旁边的"添加"加入，再打开链接。`
        : known?.archived ? `找不到分享的文件。项目「${L.project}」归档了，点标签页旁边的"添加"恢复它，再打开链接。`
          : '找不到分享的文件：分享者可能不在线，或者你们不在同一个局域网。');
      return;
    }
    pendingLink = null;
    if (!await switchProject(project, false)) return;
    const owners = [{ id: S.me.id, videos: S.mine }, ...S.peers.map((p) => ({ id: p.id, videos: p.videos || [] }))];
    const hit = owners.find((o) => o.id === L.owner && o.videos.some((v) => v.fp === L.fp))
      || owners.find((o) => o.videos.some((v) => v.fp === L.fp));
    if (hit && (!cur || cur.fp !== L.fp || cur.owner !== hit.id)) selectVideo(hit.id, L.fp);
  } catch { /* 下次轮询再试 */ } finally {
    L.busy = false;
  }
}

// openInvite 打开了邀请链接：弹出添加项目的窗口，填好验证码。开着别的窗口时等它关了再说
function openInvite() {
  if (!pendingInvite || !S?.me || S.perms.need || (modalKind && modalKind !== 'add' && modalKind !== 'add-first')) return;
  openAdd();
}

window.addEventListener('hashchange', () => { parseLink(); tryOpenLink(); openInvite(); });
parseLink();

let toastTimer = null;
function toast(msg, ms = 2500) {
  const t = $('#toast');
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, ms);
}

$('#btn-share-retry').onclick = async () => {
  const btn = $('#btn-share-retry');
  btn.disabled = true;
  try {
    await post(inP('/rescan'));
    toast('共享文件夹已恢复');
  } catch (e) {
    toast('还是打不开，请按上面的说明操作后再试');
  } finally {
    btn.disabled = false;
    lastListKey = '';
    await refresh();
  }
};
$('#btn-share-change').onclick = () => openSetup(true);

$('#btn-resume').onclick = async () => {
  try {
    await post('/api/toggle', { name: 'running', on: true });
    await refresh();
  } catch (e) {
    alert(e.message);
  }
};

// ---------- 自动更新 ----------
// 程序在后台检查、下载新版本，下载好后在顶部提示，用户点"更新"才换上（程序会重启几秒钟）。

let seenVersion = null; // 打开网页时程序的版本，变了说明程序已经换成新版本
let updateLater = '';   // 点过"稍后"的版本，这次打开网页期间不再提示
let updatingTo = '';    // 点了"更新"、正在等的版本
let updatingSince = 0;
let updateBarKey = '';

function setUpdateBar(text, buttons = '') {
  $('#update-bar').hidden = false;
  if (updateBarKey === text + buttons) return; // 每次轮询都重画的话，按钮会闪
  updateBarKey = text + buttons;
  $('#update-text').textContent = text;
  $('#update-actions').innerHTML = buttons;
}

// renderUpdate 显示顶部的更新提示。程序已经换成新版本时刷新网页，返回 true。
function renderUpdate() {
  if (seenVersion === null) seenVersion = S.version;
  if (S.version !== seenVersion) {
    // 旧网页的脚本可能和新程序对不上，刷新一下。正在写批注或回复时不打断
    const typing = replyDrafts.size || [...document.querySelectorAll('textarea')].some((t) => t.offsetParent && t.value.trim());
    if (!typing) {
      location.reload();
      return true;
    }
    setUpdateBar(`程序已经更新到 ${S.version}。发布完手上的批注后，请刷新页面。`, btn('retry', '刷新', 'class="primary" data-act="reload" title="刷新页面"'));
    return false;
  }
  const u = S.update || {};
  if (updatingTo) {
    setUpdateBar(Date.now() - updatingSince > 60000
      ? `更新到 ${updatingTo} 好像没有完成。请退出程序后重新打开；还是不行的话，到配置文件夹的 log.txt 里看原因。`
      : `正在更新到 ${updatingTo}，程序会重启几秒钟，请稍候…`);
  } else if (u.ready && u.latest !== updateLater) {
    const later = btn('clock', '稍后', 'data-act="later" title="这次打开网页期间不再提示"');
    if (u.blocked) {
      setUpdateBar(`新版本 ${u.latest} 已经下载好，但不能自动换上：${u.blocked}。`,
        (u.download ? `<a class="btn" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>` : '') + later);
    } else {
      setUpdateBar(`新版本 ${u.latest} 已经下载好。更新时程序会重启几秒钟，正在看你视频的同事会短暂中断。`,
        btn('update', '更新', 'class="primary" data-act="apply" title="立即更新，程序会重启几秒钟"') + later);
    }
  } else {
    $('#update-bar').hidden = true;
  }
  return false;
}

// urgeUpdate：有同事已经更新、这台还没更新时弹窗提醒，点"稍后"过 4 小时再提醒（时间由程序记）。
// 正在写批注、播放、看引导，或者开着别的窗口时先不打断，忙完再弹。网页没开着时由程序弹系统的提示框
function urgeUpdate() {
  const u = S.update || {};
  if (modalKind === 'urge') {
    if (!u.urge) closeModal(); // 在别的地方点过"稍后"了
    return;
  }
  if (!u.urge || updatingTo || modalKind || editor || replyDraft || tour || document.hidden || !$('#video').paused) return;
  const by = u.by || [];
  const who = by.slice(0, 3).map((n) => `「${esc(n)}」`).join('') + (by.length > 3 ? `等 ${by.length} 人` : '');
  openModal('urge', `<h2>有新版本 ${esc(u.latest)}</h2>
    <p>${who}已经更新了，你这台还是 ${esc(S.version)}。大家用同一个版本，新功能才都能用。</p>
    <p class="muted">${u.blocked ? `新版本已经下载好，但不能自动换上：${esc(u.blocked)}。` : '新版本已经下载好。更新时程序会重启几秒钟，正在看你视频的同事会短暂中断。'}</p>
    <div class="modal-actions">${btn('clock', '稍后', 'data-urge="later" title="4 小时后再提醒"')}${u.blocked
    ? (u.download ? `<a class="btn primary" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>` : '')
    : btn('update', '更新', 'class="primary" data-urge="apply" title="立即更新，程序会重启几秒钟"')}</div>`);
  $('#modal-box').onclick = (e) => {
    const act = e.target.closest('[data-urge]')?.dataset.urge;
    if (act === 'later') postponeUpdate();
    if (act === 'apply') applyUpdate();
  };
}

// postponeUpdate 是"稍后"：提示条这次打开网页期间不再出现，弹窗过 4 小时再弹
function postponeUpdate() {
  updateLater = S.update?.latest || '';
  $('#update-bar').hidden = true;
  if (S.update) S.update.urge = false;
  if (modalKind === 'urge') closeModal();
  post('/api/update/later').catch(() => {});
}

// renderUpdateSettings 更新"设置"里程序版本那一行（窗口开着时每次轮询都会刷新）。
function renderUpdateSettings() {
  const box = $('#su-update');
  if (!box) return;
  const u = S.update || {};
  let status;
  let buttons = '';
  if (!u.supported) {
    status = '开发版，不检查更新';
  } else if (updatingTo) {
    status = `正在更新到 ${updatingTo}…`;
  } else if (u.ready) {
    status = `新版本 ${u.latest} 已经下载好${u.blocked ? `，但不能自动换上：${u.blocked}` : ''}`;
    if (!u.blocked) buttons = btn('update', '更新', 'class="primary" data-act="apply" title="立即更新，程序会重启几秒钟"');
    else if (u.download) buttons = `<a class="btn" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>`;
  } else {
    if (u.busy) status = `${u.busy}…`;
    else if (u.error) status = u.error;
    else status = u.checked ? `已是最新（${fmtTime(u.checked)} 检查过）` : '已是最新';
    buttons = btn('search', '检查', `data-act="check" title="检查更新" ${u.busy ? 'disabled' : ''}`);
  }
  const html = `<span>${esc(S.version)}</span><span class="muted">${esc(status)}</span><span class="spacer"></span>${buttons}`;
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

async function applyUpdate() {
  const to = S.update?.latest;
  try {
    await post('/api/update/apply');
  } catch (e) {
    alert(`更新失败：${e.message}`);
    return;
  }
  updatingTo = to;
  updatingSince = Date.now();
  if (modalKind === 'setup' || modalKind === 'urge') closeModal();
  renderUpdate();
  // 程序重启期间轮询都会失败，到时间了也要提示"好像没有完成"
  setTimeout(renderUpdate, 61000);
}

async function updateAction(e) {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (act === 'apply') applyUpdate();
  else if (act === 'reload') location.reload();
  else if (act === 'later') {
    postponeUpdate();
  } else if (act === 'check') {
    try {
      await post('/api/update/check');
      await refresh();
    } catch (err) {
      $('#su-err').textContent = err.message;
    }
  }
}
$('#update-actions').onclick = updateAction;

// ---------- 弹窗：设置（说明和引导卡片在 tour.js）----------

function openModal(kind, html) {
  modalKind = kind;
  $('#modal-box').onclick = null;
  $('#modal-box').classList.toggle('wide', kind === 'files' || kind === 'downloads');
  $('#modal-box').innerHTML = html;
  $('#modal').hidden = false;
}
function closeModal() {
  modalKind = null;
  $('#modal').hidden = true;
  if (confirmResolve) {
    confirmResolve(false);
    confirmResolve = null;
  }
}

// askConfirm 是程序里自己的确认窗口（比浏览器自带的确认框清楚），点确认返回 true，取消或点外面返回 false。
let confirmResolve = null;
function askConfirm(title, body, okText, okIcon = 'trash', okTitle = '') {
  return new Promise((resolve) => {
    openModal('confirm', `<h2>${esc(title)}</h2><p class="confirm-body">${esc(body)}</p>
      <div class="modal-actions">${btn('x', '取消', 'id="cf-no"')}${btn(okIcon, esc(okText), `class="danger-solid" id="cf-yes" title="${esc(okTitle || okText)}"`)}</div>`);
    confirmResolve = resolve;
    $('#cf-no').onclick = closeModal;
    $('#cf-yes').onclick = () => {
      confirmResolve = null;
      closeModal();
      resolve(true);
    };
    $('#cf-no').focus();
  });
}
$('#modal').addEventListener('click', (e) => {
  if (e.target.id === 'modal' && modalKind !== 'add-first' && !(modalKind === 'perms' && !S.me.name)) {
    if (modalKind === 'urge') postponeUpdate(); // 点外面关掉也是"稍后"
    else closeModal();
  }
});

// pickerHTML 和 mountPicker：网页里的文件夹选择器。浏览器拿不到本地路径，由程序列出目录（/api/fs）。
// mountPicker 返回的对象里，path 是当前选中的文件夹，roots 是可选的根目录（个人文件夹、各个磁盘）。
const pickerHTML = (id) => `<div class="picker" id="${id}"><div class="path"></div><div class="roots"></div><div class="dirs"></div></div>`;
function mountPicker(id, start, errEl) {
  const el = $('#' + id);
  const st = { path: start || '', roots: [] };
  async function browse(p, fallback) {
    try {
      const r = await api(`/api/fs?path=${encodeURIComponent(p || '')}`);
      st.path = r.path;
      st.roots = r.roots;
      st.movable = r.movable;
      errEl.textContent = '';
      el.querySelector('.path').textContent = `当前选中：${r.path}`;
      st.onpick?.();
      el.querySelector('.roots').innerHTML = r.roots.map((x) => `<button data-p="${esc(x.path)}">${esc(x.label)}</button>`).join('');
      el.querySelector('.dirs').innerHTML = (r.parent ? `<div class="dir" data-p="${esc(r.parent)}">⬆ 上一级</div>` : '')
        + (r.dirs.map((d) => `<div class="dir" data-p="${esc(d.path)}">📁 ${esc(d.name)}</div>`).join('') || '<div class="dir muted">（没有子文件夹）</div>');
    } catch (e) {
      if (fallback) browse('');
      else errEl.textContent = e.message;
    }
  }
  el.onclick = (e) => {
    const t = e.target.closest('[data-p]');
    if (t) browse(t.dataset.p);
  };
  browse(st.path, true); // 起点打不开时（比如移动硬盘没接上）从个人文件夹开始
  return st;
}

const parentDir = (p) => (p || '').replace(/[\\/][^\\/]+[\\/]?$/, '');

// checkFolder 在用一个已有的文件夹之前，把后果说清楚。用户不同意时返回 false
function checkFolder(picker) {
  if (picker.roots.some((x) => x.path === picker.path) && !confirm('选的是整个个人文件夹或磁盘，里面所有文件同事都能下载。建议新建一个专门的文件夹。仍然继续吗？')) return false;
  return !(picker.movable > 0) || confirm(`里面原有的 ${picker.movable} 项会挪进"分享"，剪辑工程里引用了它们的要重新链接素材。继续吗？`);
}

// openAdd 是"添加项目"：输入验证码，先查一下是谁的项目，再选文件夹。新建和加入是同一个入口，有没有在线的人在用这个码就看得出来。
// 一个项目都没有时（包括第一次打开程序）它就是欢迎页，不能关掉。归档的项目也在这里恢复。
function openAdd() {
  const invite = pendingInvite && { ...pendingInvite, since: Date.now() }; // 从邀请链接来的
  pendingInvite = null;
  const first = !activeProjects().length;
  const archived = S.projects.filter((p) => p.archived);
  openModal(first ? 'add-first' : 'add', `
    <h2>${S.me.name ? '添加项目' : '欢迎使用局域网审片'}</h2>
    ${S.me.name ? '' : `<p class="muted">视频留在各自电脑上，同事通过局域网直接看原片、写批注。</p>
    <div class="field"><label>用户名 <span class="hint">（同事看到的名字）</span></label><input type="text" id="ad-nick" maxlength="20"></div>`}
    <div class="field"><label>项目验证码 <span class="hint">（验证码相同就是同一个项目）</span></label>
      <div class="add-peer"><input type="text" id="ad-code" maxlength="80" autocomplete="off" spellcheck="false" placeholder="至少 6 位，字母、数字、汉字都行">${btn('search', '查找', 'class="primary" id="ad-find" title="看看有没有人在用这个验证码"')}</div>
      <p class="muted">加入同事的项目：找他要验证码。新建项目：自己定一个，定了不能改，别用 123456 这类一猜就中的。</p></div>
    <div id="ad-found"></div>
    <div id="ad-rest" hidden>
      <div class="field"><label>共享文件夹 <span class="hint">（自动建"分享""备份""批注"三个子文件夹）</span></label>
        ${pickerHTML('ad-picker')}
        <label class="toggle ad-new" title="取消勾选就直接用选中的文件夹"><input type="checkbox" id="ad-new" checked><span>在这里新建文件夹</span></label>
        <div class="muted ad-dir" id="ad-dir"></div></div>
    </div>
    ${archived.length ? `<div class="section"><div class="section-title">归档的项目</div>${archived.map((p) => `<div class="person"><b>${esc(p.name)}</b><span class="muted p-info">${esc(p.shareDir)}</span>
      ${btn('retry', '恢复', `class="mini" data-restore="${p.id}" title="恢复这个项目，继续分享和同步"`)}${btn('x', '退出', `class="mini" data-remove="${p.id}" title="退出这个项目，文件夹不删"`)}</div>`).join('')}</div>` : ''}
    <div class="modal-actions"><span class="error" id="ad-err"></span>${first ? '' : btn('x', '取消', 'id="ad-cancel"')}${btn('start', '开始', 'class="primary" id="ad-ok" disabled')}</div>`);
  const err = $('#ad-err');
  let found = null; // 查到的结果；改了验证码就作废
  let busy = false;
  let picker = null;
  const nameNow = () => (found?.members?.length ? found.name : $('#ad-name')?.value.trim() || '');
  const sync = () => {
    const joining = !!found?.members?.length;
    const ready = found && !found.have && !busy;
    $('#ad-rest').hidden = !found || !!found.have;
    $('#ad-ok').disabled = !ready;
    setBtn($('#ad-ok'), joining ? 'start' : 'plus', joining ? '加入' : found ? '新建' : '开始');
    if (picker?.path) {
      const sep = picker.path.includes('\\') ? '\\' : '/';
      $('#ad-dir').textContent = `共享文件夹：${picker.path}${$('#ad-new').checked ? `${picker.path.endsWith(sep) ? '' : sep}${nameNow() || '项目名称'}` : ''}`;
    }
  };
  const find = async () => {
    const code = $('#ad-code').value;
    if (busy || !code.trim()) return;
    busy = true;
    err.textContent = '';
    const invited = invite?.code === code;
    $('#ad-found').innerHTML = `<p class="muted">${invited ? `正在找项目「${esc(invite.name)}」里在线的人…` : '正在查找…'}</p>`;
    sync();
    let again = false;
    try {
      const r = await post('/api/projects/find', { code });
      if ($('#ad-code')?.value !== code) return;
      if (invited && r.have && !r.archived) {
        closeModal();
        toast(`你已经在项目「${r.name}」里了`);
        switchProject(r.id);
        return;
      }
      // 刚打开程序时还没发现同事，过一会儿再找，别急着说没有
      again = invited && !r.have && !r.members?.length && !r.paused && Date.now() - invite.since < 20000;
      if (again) return;
      found = r;
      const box = $('#ad-found');
      if (r.have) {
        box.innerHTML = `<p class="ad-hit">${r.archived ? `这是归档了的项目「${esc(r.name)}」，在下面点"恢复"。` : `你已经在这个项目里了：「${esc(r.name)}」。`}</p>`;
      } else if (r.members?.length) {
        box.innerHTML = `<p class="ad-hit">找到项目「<b>${esc(r.name || '还不知道名称')}</b>」，${esc(r.members.join('、'))} 在线。是你要加入的项目，就选好文件夹点"加入"。</p>`;
      } else {
        box.innerHTML = `<p class="ad-miss">${r.paused ? '服务已暂停，没法查找谁在用这个验证码。' : '现在没有在线的人用这个验证码。'}要加入同事的项目的话，检查一下验证码有没有输错、他的程序有没有打开，再点"查找"。</p>
          <div class="field"><label>要新建的话，给项目起个名称</label><input type="text" id="ad-name" maxlength="40" placeholder="例如 LAX43"></div>`;
        if (invited) $('#ad-name').value = invite.name;
        $('#ad-name').addEventListener('input', sync);
        $('#ad-name').focus();
      }
      // 默认放在上一个项目的文件夹旁边
      if (!r.have && !picker) {
        picker = mountPicker('ad-picker', parentDir(activeProjects().at(-1)?.shareDir), err);
        picker.onpick = sync;
      }
    } catch (e) {
      $('#ad-found').innerHTML = '';
      err.textContent = e.message;
    } finally {
      busy = false;
      if ($('#ad-ok')) sync();
      if (again) setTimeout(() => { if (!found && $('#ad-code')?.value === code) find(); }, 2000);
    }
  };
  $('#ad-find').onclick = find;
  $('#ad-code').addEventListener('keydown', (e) => { if (e.key === 'Enter') find(); });
  $('#ad-code').addEventListener('input', () => { found = null; $('#ad-found').innerHTML = ''; sync(); });
  $('#ad-new').onchange = sync;
  $('#ad-cancel')?.addEventListener('click', closeModal);
  $('#ad-ok').onclick = async () => {
    const nick = $('#ad-nick');
    if (nick && !nick.value.trim()) { err.textContent = '先填一个用户名'; nick.focus(); return; }
    if (!nameNow()) { err.textContent = '给项目起个名称'; $('#ad-name')?.focus(); return; }
    const newFolder = $('#ad-new').checked;
    if (!newFolder && !checkFolder(picker)) return;
    busy = true;
    err.textContent = '';
    sync();
    try {
      if (nick) await post('/api/setup', { nickname: nick.value });
      const r = await post('/api/projects', { code: $('#ad-code').value, name: nameNow(), dir: picker.path, newFolder, join: !!found.members?.length });
      closeModal();
      if (!await switchProject(r.id)) await refresh();
      if (r.note) alert(r.note);
      toast(`已添加项目「${S.project?.name || ''}」`);
      startTour(!!found.members?.length);
    } catch (e) {
      busy = false;
      if (e.status === 409) await find(); // 刚刚发现有人在用这个码，把是谁的项目给用户看
      err.textContent = e.message;
      sync();
    }
  };
  $('#modal-box').onclick = async (e) => {
    const restore = e.target.closest('[data-restore]')?.dataset.restore;
    const remove = e.target.closest('[data-remove]')?.dataset.remove;
    if (remove) removeProject(remove, openAdd);
    if (!restore) return;
    try {
      await post(`/api/projects/${restore}/restore`);
      closeModal();
      if (!await switchProject(restore)) await refresh();
    } catch (ex) {
      err.textContent = ex.message;
    }
  };
  sync();
  (S.me.name ? $('#ad-code') : $('#ad-nick')).focus();
  if (invite) {
    $('#ad-code').value = invite.code;
    find();
  }
}

async function archiveProject() {
  const { id, name } = S.project;
  const ok = await askConfirm('归档项目', `归档「${name}」？\n\n标签页会收起来，不再分享和同步，同事那边显示你离线。文件夹、批注、备份都留着，随时能点标签页旁边的"添加"恢复。`, '归档', 'backup');
  if (!ok) { openSetup(); return; }
  try {
    await post(`/api/projects/${id}/archive`);
    await refresh();
    toast(`已归档「${name}」`);
  } catch (e) {
    alert(e.message);
  }
}

// removeProject 退出项目：从这台电脑上拿掉，文件夹不动。back 是取消时回到哪个窗口
async function removeProject(id, back) {
  const p = S.projects.find((x) => x.id === id);
  if (!p) return;
  const typing = id === pid && (editor || replyDraft || replyDrafts.size);
  const ok = await askConfirm('退出项目', `要退出「${p.name}」吗？\n\n退出后，看不到这个项目里同事分享的内容和批注，也不再分享你的。没下完的下载会取消。${typing ? '正在写的批注还没发布，会丢掉。' : ''}\n\n你电脑上的文件夹不删，里面的视频、批注、备份都留着：\n${p.shareDir}\n\n以后用同一个验证码、选同一个文件夹，能加回来。${p.archived ? '' : '只是暂时不看的话，可以在“设置”里归档。'}`, '退出', 'x');
  if (!ok) { back?.(); return; }
  try {
    await post(`/api/projects/${id}/remove`);
    views.delete(id);
    inboxes.delete(id);
    await refresh();
    toast(`已退出「${p.name}」`);
  } catch (e) {
    alert(e.message);
  }
}

// openSetup 是"设置"：上面是正在看的项目，下面是这台电脑的。
// 名称、负责人、共享文件夹、用户名点"保存"才生效；开关改了立即生效。folder 为真时直接打开换文件夹
function openSetup(folder) {
  const pj = S.project;
  const info = pj.info || {};
  const ab = pj.autoBackup;
  const ips = (S.addrs || []).map((a) => `<code>${esc(a)}</code>`).join(' ') || '<span class="muted">没有检测到局域网地址</span>';
  const people = [{ id: S.me.id, name: nameOf(S.me.id) }, ...S.people.map((p) => ({ id: p.id, name: personName(p.id, p.name) }))];
  if (info.lead && !people.some((p) => p.id === info.lead)) people.push({ id: info.lead, name: info.leadName });
  // 说明尽量放在鼠标悬停的提示里，界面上只留名字
  openModal('setup', `
    <h2>设置</h2>
    <div class="section-title">当前项目 <span class="hint">${info.clock > 1 ? `（${esc(rawName(info.by, info.byName))} ${fmtTime(info.time)} 改过名称或负责人）` : ''}</span></div>
    <div class="field-row">
      <label class="inline-field" title="谁都能改，改了所有成员都会看到">项目名称<input type="text" id="su-pname" maxlength="40" value="${esc(pj.name)}" ${pj.info ? '' : 'disabled'}></label>
      <label class="inline-field" title="告诉大家有事找谁，没有特殊权限">负责人<select id="su-lead" ${pj.info ? '' : 'disabled'}>${people.map((p) => `<option value="${esc(p.id)}" ${p.id === info.lead ? 'selected' : ''}>${esc(p.name)}</option>`).join('')}</select></label>
    </div>
    <div class="info-row"><span class="muted">验证码</span><code id="su-code">${esc(pj.code)}</code>${btn('copy', '复制', 'class="mini" id="su-copy" title="复制验证码，发给要加入的同事"')}<span class="hint">把它告诉同事就能加入，不能改</span></div>
    <div class="info-row"><span class="muted">共享文件夹</span><span class="su-dir">${esc(pj.shareDir)}</span>${btn('swap', '更换', 'class="mini" id="su-change" title="换一个文件夹，原来的留着不动"')}</div>
    <div id="su-folder" hidden>${pickerHTML('su-picker')}</div>
    <label class="toggle" title="同事能浏览、下载你在这个项目里的“分享”和“备份”，也能备份你分享的视频、图片、音频；只能拿，不能改、不能删。关掉后同事仍然能看你分享的东西"><input type="checkbox" data-toggle="fileShare" ${S.fileShare ? 'checked' : ''}><span>允许同事下载我共享文件夹里的所有文件</span></label>
    <label class="toggle" title="关掉后，同事的程序不会自动把你分享的文件存一份；他们自己点“备份”照常能用"><input type="checkbox" data-toggle="allowAuto" ${ab.allow ? 'checked' : ''}><span>允许同事自动备份我分享的文件</span></label>
    <div class="toggle auto-row"><input type="checkbox" id="su-auto" data-toggle="autoBackup" ${ab.on ? 'checked' : ''}><span><label for="su-auto" title="同事分享的视频、图片、音频，自动拿一份存到你的“备份”里：对方不在线时也能看，播放更流畅。只备份最新的版本">自动备份同事分享的文件</label>，每个不超过 <input type="text" inputmode="numeric" id="su-limit" maxlength="7" value="${ab.limitMB}" title="超过这个大小的不自动备份，要的话选中它点“备份”"> MB
      <div class="hint" id="su-auto-hint"></div></span></div>
    <div class="row">${btn('backup', '归档', 'id="su-archive" title="收起标签页，不再分享和同步；文件夹留着，随时能恢复"')}${btn('x', '退出', 'id="su-remove" title="退出这个项目；文件夹不删"')}</div>
    <div class="section">
      <div class="section-title">本机 <span class="hint">（所有项目共用）</span></div>
      <div class="field-row"><label class="inline-field">用户名<input type="text" id="su-name" maxlength="20" placeholder="同事看到的名字" value="${esc(S.me.name)}"></label></div>
      <div class="toggle-row">
        <label class="toggle"><input type="checkbox" data-toggle="autostart" ${S.toggles?.autostart ? 'checked' : ''} ${S.toggles?.autostartSupported ? '' : 'disabled'}>开机启动</label>
        <label class="toggle" title="开机启动时不打开浏览器，只在托盘里待命"><input type="checkbox" data-toggle="silentStart" ${S.toggles?.silentStart ? 'checked' : ''} ${S.toggles?.autostart ? '' : 'disabled'}>静默运行</label>
        <label class="toggle" title="关掉后所有项目都不分享、不同步，同事那边显示你离线"><input type="checkbox" data-toggle="running" ${S.paused ? '' : 'checked'}>启动服务</label>
      </div>
      <div class="info-row"><span class="kv"><span class="muted">设备代码</span><b>${esc(S.me.code)}</b></span>
        <span class="kv"><span class="muted">本机 IP</span><span>${ips}</span></span></div>
      <div class="info-row"><span class="muted">程序版本</span><div class="row" id="su-update"></div></div>
    </div>
    <div class="modal-actions"><span class="error" id="su-err"></span>${btn('x', '取消', 'id="su-cancel"')}${btn('save', '保存', 'class="primary" id="su-ok"')}</div>`);
  const err = $('#su-err');
  let picker = null;
  const change = () => {
    $('#su-folder').hidden = false;
    $('#su-change').hidden = true;
    picker = mountPicker('su-picker', pj.shareDir, err);
  };
  $('#su-change').onclick = change;
  if (folder) change();
  $('#su-copy').onclick = copyCode;
  $('#su-archive').onclick = archiveProject;
  $('#su-remove').onclick = () => removeProject(pj.id, openSetup);
  $('#su-cancel').onclick = closeModal;
  $('#su-update').addEventListener('click', updateAction);
  renderUpdateSettings();
  renderAutoHint();
  $('#su-limit').addEventListener('change', async (e) => {
    const limitMB = Number(e.target.value.trim());
    try {
      if (!Number.isInteger(limitMB) || limitMB < 1) throw new Error('大小填一个整数，单位是 MB');
      await post(`/api/p/${pj.id}/autobackup`, { limitMB });
      await refresh();
      err.textContent = '';
    } catch (ex) {
      e.target.value = S.project.autoBackup.limitMB;
      err.textContent = ex.message;
    }
  });
  document.querySelectorAll('[data-toggle]').forEach((box) => box.addEventListener('change', async () => {
    try {
      if (box.dataset.toggle === 'fileShare') await post(`/api/p/${pj.id}/fileshare`, { on: box.checked });
      else if (box.dataset.toggle === 'autoBackup') await post(`/api/p/${pj.id}/autobackup`, { on: box.checked });
      else if (box.dataset.toggle === 'allowAuto') await post(`/api/p/${pj.id}/autobackup`, { allow: box.checked });
      else await post('/api/toggle', { name: box.dataset.toggle, on: box.checked });
      await refresh();
      const silent = document.querySelector('[data-toggle=silentStart]');
      if (silent) silent.disabled = !S.toggles?.autostart;
      err.textContent = '';
    } catch (e) {
      box.checked = !box.checked;
      err.textContent = e.message;
    }
  }));
  $('#su-ok').onclick = async () => {
    const nickname = $('#su-name').value.trim();
    const move = picker?.path && picker.path !== pj.shareDir;
    if (move && !checkFolder(picker)) return;
    try {
      if (nickname !== S.me.name) await post('/api/setup', { nickname });
      const edit = { name: $('#su-pname').value.trim(), lead: $('#su-lead').value };
      if (pj.info && (edit.name !== pj.name || edit.lead !== (info.lead || ''))) await post(`/api/p/${pj.id}/info`, edit);
      const r = move ? await post(`/api/p/${pj.id}/folder`, { dir: picker.path }) : {};
      closeModal();
      lastListKey = '';
      await refresh();
      if (r.note) alert(r.note);
    } catch (e) {
      err.textContent = e.message;
    }
  };
}

// ---------- 从同事电脑拿文件 ----------
// 同事共享文件夹里的文件都能浏览和下载（只读）。下载由程序在后台做：网页关了也继续，断了从断点接着下。

let fileSel = null; // 文件窗口：{ peer, path, checked: 路径 -> 条目 }，在不同文件夹里勾的都算

const fmtBytes = (n) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : n >= 1024 ? `${Math.round(n / 1024)} KB` : `${n} B`);

async function openFiles(peerId, dir) {
  const peer = (S.peers || []).find((p) => p.id === peerId);
  if (!peer) return;
  if (!fileSel || fileSel.peer !== peerId || modalKind !== 'files') fileSel = { peer: peerId, checked: new Map() };
  fileSel.path = dir;
  if (modalKind !== 'files') {
    openModal('files', `<h2>${esc(peer.name)} 的文件</h2>
      <div class="crumbs" id="fl-crumbs"></div>
      <div class="file-list" id="fl-list"></div>
      <p class="muted">存到你共享文件夹的"备份/${esc(peer.name)}"里。视频、图片、音频会成为备份，${esc(peer.name)}不在时同事也能从你这里看。</p>
      <div class="modal-actions"><span class="muted" id="fl-sum"></span><span class="error" id="fl-err"></span>${btn('x', '关闭', 'id="fl-close"')}${btn('download', '下载', 'class="primary" id="fl-ok" disabled title="下载勾选的文件和文件夹"')}</div>`);
    $('#fl-close').onclick = closeModal;
    $('#fl-ok').onclick = startDownload;
    $('#fl-crumbs').onclick = (e) => {
      const c = e.target.closest('[data-crumb]');
      if (c) openFiles(fileSel.peer, c.dataset.crumb);
    };
    $('#fl-list').onclick = (e) => {
      const row = e.target.closest('[data-path]');
      if (!row) return;
      const entry = fileSel.entries.find((x) => x.path === row.dataset.path);
      // 点文件夹的名字进入；点勾选框或者文件的名字是勾选
      if (entry.dir && !e.target.closest('input')) { openFiles(fileSel.peer, entry.path); return; }
      if (!e.target.closest('input')) row.querySelector('input').checked = !row.querySelector('input').checked;
      if (row.querySelector('input').checked) fileSel.checked.set(entry.path, entry);
      else fileSel.checked.delete(entry.path);
      renderFileSel();
    };
  }
  const parts = dir ? dir.split('/') : [];
  $('#fl-crumbs').innerHTML = [`<span class="crumb" data-crumb="">共享文件夹</span>`,
    ...parts.map((name, i) => `<span class="crumb" data-crumb="${esc(parts.slice(0, i + 1).join('/'))}">${esc(name)}</span>`)].join('<span class="muted"> / </span>');
  $('#fl-list').innerHTML = '<div class="muted pad">正在读取…</div>';
  $('#fl-err').textContent = '';
  try {
    fileSel.entries = await api(inP(`/peer-files?peer=${encodeURIComponent(peerId)}&path=${encodeURIComponent(dir)}`));
  } catch (e) {
    fileSel.entries = [];
    $('#fl-list').innerHTML = '';
    $('#fl-err').textContent = e.message;
    return;
  }
  if (modalKind !== 'files' || fileSel.path !== dir) return; // 读的时候已经关了窗口或者换了文件夹
  $('#fl-list').innerHTML = fileSel.entries.map((f) => `<div class="file-row ${f.dir ? 'is-dir' : ''}" data-path="${esc(f.path)}">
      <input type="checkbox" ${fileSel.checked.has(f.path) ? 'checked' : ''}>
      <span class="fname" title="${f.dir ? '点名字打开这个文件夹' : esc(f.name)}">${f.dir ? '📁' : '📄'} ${esc(f.name)}</span>
      <span class="muted fsize">${f.dir ? '' : fmtBytes(f.size)}</span>
      <span class="muted ftime">${fmtTime(f.mtime)}</span></div>`).join('')
    || '<div class="muted pad">这个文件夹是空的</div>';
  renderFileSel();
}

function renderFileSel() {
  const items = [...fileSel.checked.values()];
  const dirs = items.filter((f) => f.dir).length;
  const bytes = items.reduce((n, f) => n + (f.dir ? 0 : f.size), 0);
  $('#fl-ok').disabled = !items.length;
  $('#fl-sum').textContent = !items.length ? ''
    : `已选 ${items.length} 项${dirs ? `（含 ${dirs} 个文件夹）` : `（${fmtBytes(bytes)}）`}`;
}

async function startDownload() {
  const paths = [...fileSel.checked.keys()];
  $('#fl-ok').disabled = true;
  $('#fl-err').textContent = '正在准备…';
  try {
    await post(inP('/downloads'), { peer: fileSel.peer, paths });
  } catch (e) {
    $('#fl-err').textContent = e.message;
    renderFileSel();
    return;
  }
  closeModal();
  await refresh();
  toast(`开始下载 ${paths.length} 项，点左上角"下载"能看进度`);
}

const dlStates = {
  queued: '排队中', running: '下载中', waiting: '等对方上线，上线后自动接着下', paused: '服务已暂停，恢复后接着下',
  archived: '项目已归档，恢复后接着下', nospace: '磁盘快满了，先停下', retrying: '网络不稳，正在重试', done: '已下载', partial: '部分文件没下载成功', failed: '下载失败', canceled: '已取消',
};
const dlActive = (d) => ['queued', 'running', 'waiting', 'paused', 'archived', 'nospace', 'retrying'].includes(d.state);

function fmtLeft(sec) {
  if (sec < 60) return `${Math.ceil(sec)} 秒`;
  if (sec < 3600) return `${Math.ceil(sec / 60)} 分钟`;
  return `${(sec / 3600).toFixed(1)} 小时`;
}

let dlSeen = null; // 已经提示过"下载完了"的下载

// renderDownloads 在每次轮询时更新：侧栏顶部"下载"上的数字、下载完的提示、开着的下载列表。
function renderDownloads() {
  const list = (S.downloads || []).filter((d) => !d.auto); // 自动备份的不打扰，只在下载列表里看得到
  const active = list.filter(dlActive).length;
  // 侧栏顶部的"下载"：下载中的是蓝色数字，没下载成功的是红色数字
  const failed = list.filter((d) => d.state === 'failed' || d.state === 'partial').length;
  const badge = $('#btn-downloads .badge');
  badge.hidden = !active && !failed;
  badge.className = `badge ${active ? 'blue' : ''}`;
  badge.textContent = active || failed;
  $('#btn-downloads').title = active ? `下载中 ${active} 项，点开看进度` : failed ? `${failed} 项没下载成功，点开看看` : '从同事那里拿的文件';
  // 刚打开网页时已经下完的不再提示
  if (dlSeen === null) dlSeen = new Set(list.filter((d) => d.doneAt).map((d) => d.id));
  const done = list.filter((d) => d.doneAt && !dlSeen.has(d.id));
  if (done.length) {
    done.forEach((d) => dlSeen.add(d.id));
    const fresh = done.find((d) => d.state !== 'done') || done[0]; // 有没下载成功的先说它
    const ok = fresh.state === 'done';
    const more = done.length > 1 ? `等 ${done.length} 项` : '';
    $('#dl-done-text').textContent = ok ? `已从 ${fresh.peerName} 拿到「${fresh.name}」${more}` : `从 ${fresh.peerName} 拿「${fresh.name}」${dlStates[fresh.state]}`;
    $('#dl-done-actions').innerHTML = (ok ? btn('open', '打开', `class="primary" data-dl-act="reveal" data-id="${esc(fresh.id)}" title="打开所在文件夹"`)
      : btn('search', '查看', `class="primary" data-dl-act="reveal" data-id="${esc(fresh.id)}" title="打开所在文件夹看看"`)) + btn('x', '关闭', 'data-dl-act="hide"');
    $('#dl-done-bar').hidden = false;
  }
  if (modalKind === 'downloads') renderDownloadList();
  // 自动备份因为磁盘快满停下时提示一次，腾出空间、下次再停时再提示
  const ab = S.project.autoBackup;
  if (!ab.low) autoLowSeen = '';
  $('#auto-bar').hidden = !ab.low || autoLowSeen === pid;
  if (ab.low) $('#auto-text').textContent = lowText(ab);
}

let autoLowSeen = ''; // 关掉过提示的项目
const lowText = (ab) => `磁盘只剩 ${fmtBytes(ab.free)}，自动备份先停下了。至少要留 20 GB，腾出空间后会自动接着备份。`;
$('#auto-actions').onclick = (e) => {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (!act) return;
  autoLowSeen = pid;
  $('#auto-bar').hidden = true;
  if (act === 'settings') openSetup();
};

// renderAutoHint 是"设置"里自动备份下面的一行：还有多少没备份、磁盘剩多少（窗口开着时跟着变）
function renderAutoHint() {
  const el = $('#su-auto-hint');
  const ab = S.project?.autoBackup;
  if (!el || !ab) return;
  const many = `${ab.todo} 个，共 ${fmtBytes(ab.bytes)}`;
  const text = ab.on && ab.low ? lowText(ab)
    : `${ab.on ? (ab.todo ? `还有 ${many}没备份，一次下一个` : '在线同事分享的都备份好了') : (ab.todo ? `现在打开的话，会备份 ${many}` : '现在没有要备份的')}。${ab.free ? `磁盘剩余 ${fmtBytes(ab.free)}，不到 20 GB 时先停下。` : ''}`;
  if (el.textContent !== text) el.textContent = text;
  el.classList.toggle('warn', !!(ab.on && ab.low));
}

function openDownloads() {
  openModal('downloads', `<h2>下载</h2>
    <div class="row"><span class="muted">存在各个项目共享文件夹的"备份"里，按来源分文件夹</span><span class="spacer"></span>${btn('folder', '打开', 'data-dl-act="open-dir" title="打开这个项目的“备份”文件夹"')}</div>
    <div id="dl-list" class="dl-list"></div>
    <div class="modal-actions"><span class="error" id="dl-err"></span>${btn('clear', '清除', 'data-dl-act="clear" title="清除已结束的下载记录（文件不删）"')}${btn('x', '关闭', 'class="primary" id="dl-close"')}</div>`);
  $('#dl-close').onclick = closeModal;
  $('#modal-box').onclick = dlAction;
  renderDownloadList();
}

function renderDownloadList() {
  const list = S.downloads || [];
  const html = list.map((d) => {
    const pct = d.size ? Math.min(100, (d.got / d.size) * 100) : (d.state === 'done' ? 100 : 0);
    const info = [`${fmtBytes(d.got)} / ${fmtBytes(d.size)}`];
    if (d.dir) info.push(`${d.done} / ${d.files} 个文件`);
    if (d.state === 'running' && d.speed > 0) info.push(`${fmtBytes(Math.round(d.speed))}/秒`, `还要 ${fmtLeft((d.size - d.got) / d.speed)}`);
    const btns = [];
    const id = `data-id="${esc(d.id)}"`;
    if (dlActive(d)) btns.push(btn('x', '取消', `data-dl-act="cancel" ${id} title="${d.auto ? '不备份这个，以后也不自动下' : '取消下载'}"`));
    if (['failed', 'partial', 'canceled'].includes(d.state)) btns.push(btn('retry', '重试', `data-dl-act="retry" ${id}`));
    if (d.state !== 'canceled') btns.push(btn('open', '打开', `data-dl-act="reveal" ${id} title="打开所在文件夹"`));
    if (!dlActive(d)) btns.push(btn('trash', '删除', `class="danger" data-dl-act="delete" ${id} title="拿来的文件移到${S.os === 'windows' ? '回收站' : '废纸篓'}，这条记录也删掉"`));
    const errs = [d.err, ...(d.failed || [])].filter(Boolean);
    return `<div class="dl-item ${d.state}">
      <div class="row"><b class="dl-name">${d.dir ? '📁' : '📄'} ${esc(d.name)}</b>${d.auto ? '<span class="tag auto" title="自动备份的">自动</span>' : ''}<span class="muted">来自 ${esc(d.peerName)}${S.projects.length > 1 ? ` · ${esc(projectName(d.project))}` : ''}</span><span class="spacer"></span><span class="dl-state">${dlStates[d.state] || d.state}</span></div>
      <div class="progress"><div style="width:${pct.toFixed(1)}%"></div></div>
      <div class="row"><span class="muted">${info.join(' · ')}</span><span class="spacer"></span>${btns.join('')}</div>
      ${errs.map((e) => `<div class="error dl-err">${esc(e)}</div>`).join('')}
    </div>`;
  }).join('') || '<div class="muted pad">还没有下载过文件。在左边同事名字旁点"文件"，就能浏览和下载他共享文件夹里的文件。</div>';
  const box = $('#dl-list');
  if (box && box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

async function dlAction(e) {
  const btn = e.target.closest('[data-dl-act]');
  if (!btn) return;
  const act = btn.dataset.dlAct;
  if (act === 'hide') { $('#dl-done-bar').hidden = true; return; }
  if (act === 'delete') { deleteDownload(btn.dataset.id); return; }
  try {
    if (act === 'open-dir') await post(inP('/open-backup'));
    else if (act === 'clear') await post('/api/downloads/clear');
    else await post(`/api/downloads/${encodeURIComponent(btn.dataset.id)}/${act}`);
    if (act === 'reveal' && btn.closest('#dl-done-bar')) $('#dl-done-bar').hidden = true;
    await refresh();
  } catch (err) {
    if ($('#dl-err')) $('#dl-err').textContent = err.message;
    else alert(err.message);
  }
}
$('#dl-done-actions').onclick = dlAction;

// deleteDownload 把一项下载拿到的东西移到废纸篓（Windows 是回收站），这条下载记录也拿掉。
// 确认窗口会盖住下载列表，确认或取消后再把下载列表打开。
async function deleteDownload(id) {
  const d = (S.downloads || []).find((x) => x.id === id);
  if (!d) return;
  const trash = S.os === 'windows' ? '回收站' : '废纸篓';
  let body = !d.done ? '还没有下载到文件，只删掉这条下载记录。'
    : `${d.dir ? `文件夹「${d.name}」里已经下好的 ${d.done} 个文件` : `「${d.name}」`}会移到${trash}，需要时可以从${trash}里找回来。这条下载记录也一起删掉。`;
  if (d.fp && d.done) body += `\n\n这是 ${d.peerName} 分享的${NOUN[kindOf(d.name || '')]}的备份，删除后，${d.peerName} 不在时同事就不能从你这里看了。`;
  const ok = await askConfirm('删除下载的文件', body, '删除', 'trash', d.done ? `移到${trash}` : '删除记录');
  let err = '';
  if (ok) {
    try {
      await post(`/api/downloads/${encodeURIComponent(id)}/delete`);
      lastListKey = '';
      await refresh();
    } catch (e) {
      err = e.message;
    }
  }
  openDownloads();
  if (err) $('#dl-err').textContent = err;
  else if (ok && d.done) toast(`已移到${trash}`);
}

async function backupVideo() {
  if (!cur) return;
  try {
    await post(inP('/backup'), { owner: cur.owner, fp: cur.fp });
  } catch (e) {
    alert(e.message);
    return;
  }
  lastListKey = '';
  await refresh();
  toast(`开始备份，存到你共享文件夹的"备份/${cur.ownerName}"里，点左上角"下载"能看进度`);
}
$('#btn-downloads').onclick = () => S?.project && openDownloads();

$('#btn-help').onclick = () => S?.project && openHelp();
$('#btn-settings').onclick = () => S?.project && openSetup();

$('#tour').addEventListener('click', onTourClick);
$('#help').addEventListener('click', onHelpClick);
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  if (!$('#help').hidden) closeHelp();
  else if (tour?.topic) closeTour();
});

refresh();
setInterval(refresh, 2000);
