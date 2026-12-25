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
let videoOffline = false;
let lastListKey = '';
let modalKind = null;
let modalId = 0;

// ---------- 小工具 ----------

// 扫描、界面图标与帮助使用同一份格式清单。
const formats = (kind) => (S.formats[kind] || []).join('、').toUpperCase();
const kindOf = (name) => {
  const ext = (String(name).match(/\.([^.]+)$/)?.[1] || '').toLowerCase();
  return Object.keys(S.formats).find((k) => S.formats[k].includes(ext)) || 'video';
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
const fmtBytes = (n) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : n >= 1024 ? `${Math.round(n / 1024)} KB` : `${n} B`);
function fmtTime(ms) {
  const d = new Date(ms);
  return `${d.getMonth() + 1}-${d.getDate()} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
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

let stateSeq = 0, appliedState = 0;
async function refresh() {
  const seq = ++stateSeq;
  const asked = pid;
  const view = viewQuery();
  let s;
  try { s = await api(`/api/state?p=${pid}${document.hidden ? '' : '&v=1'}${modalKind === 'setup' ? '' : '&brief=1'}${view}`); } catch { return; }
  // 只丢弃比已显示结果更早的响应。请求慢于轮询间隔时，仍能持续显示更新。
  if (asked !== pid || view !== viewQuery() || seq <= appliedState) return;
  appliedState = seq;
  if (!s.project && pid) enterProject(''); // 问的时候换了标签页
  if (s.project && s.project.id !== pid) enterProject(s.project.id); // 第一次打开，或者正在看的项目已退出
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
    annVersion: p.annVersion, shareError: p.shareError,
  };
}

// sourceOnline 判断现在能不能播放：自己有、原主人在线，或者有人（包括本机）存着备份在线
function sourceOnline(fp) {
  const ok = (v, online) => v.fp === fp && ((online && !v.missing) || v.holders?.length);
  if ((S.mine || []).some((v) => ok(v, true))) return true;
  return (S.peers || []).some((p) => (p.videos || []).some((v) => ok(v, p.online)));
}

// ---------- 共用弹窗与目录选择 ----------

function openModal(kind, html) {
  modalId++;
  modalKind = kind;
  $('#modal-box').onclick = null;
  $('#modal-box').classList.toggle('wide', kind === 'files' || kind === 'downloads' || kind === 'setup');
  $('#modal-box').innerHTML = html;
  $('#modal').hidden = false;
}
function closeModal() {
  modalId++;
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
  const st = { path: '', roots: [] };
  const modal = modalId;
  let request = 0;
  async function browse(p, fallback) {
    const seq = ++request;
    const stale = () => modalId !== modal || seq !== request;
    st.path = '';
    el.querySelector('.path').textContent = '正在读取文件夹…';
    st.onpick?.();
    try {
      const r = await api(`/api/fs?path=${encodeURIComponent(p || '')}`);
      if (stale()) return;
      st.path = r.path;
      st.roots = r.roots;
      st.movable = r.movable;
      st.system = r.system;
      errEl.textContent = '';
      el.querySelector('.path').textContent = `当前选中：${r.path}`;
      st.onpick?.();
      el.querySelector('.roots').innerHTML = r.roots.map((x) => `<button data-p="${esc(x.path)}">${esc(x.label)}</button>`).join('');
      el.querySelector('.dirs').innerHTML = (r.parent ? `<div class="dir" data-p="${esc(r.parent)}">⬆ 上一级</div>` : '')
        + (r.dirs.map((d) => `<div class="dir" data-p="${esc(d.path)}">📁 ${esc(d.name)}</div>`).join('') || '<div class="dir muted">（没有子文件夹）</div>');
    } catch (e) {
      if (stale()) return;
      if (fallback) browse('');
      else {
        el.querySelector('.path').textContent = '请重新选择文件夹';
        errEl.textContent = e.message;
      }
    }
  }
  el.onclick = (e) => {
    const t = e.target.closest('[data-p]');
    if (t) browse(t.dataset.p);
  };
  browse(start || '', true); // 起点打不开时（比如移动硬盘没接上）从个人文件夹开始
  return st;
}

const parentDir = (p) => (p || '').replace(/[\\/][^\\/]+[\\/]?$/, '');

// checkFolder 在用一个已有的文件夹之前，把后果说清楚。用户不同意时返回 false
function checkFolder(picker) {
  if (!picker?.path) return false;
  if (picker.system) {
    alert(`请在${picker.system}内新建项目专用文件夹，避免把其他文件也分享出去。`);
    return false;
  }
  const note = picker.movable ? `其中 ${picker.movable} 项会移入“分享”。剪辑工程可能需要重新链接素材。\n` : '';
  return confirm(`将使用共享文件夹\n${picker.path}\n\n${note}同项目成员可以浏览和备份这里的文件，包括子文件夹中的内容。请确认没有其他项目或私人文件。`);
}
