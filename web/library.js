'use strict';

// ---------- 视频列表 ----------

// 文件怎么排：owner 按用户分组；name、time 不分组，所有人的排在一起，每个文件下面写着是谁的。在这个浏览器里记住
const sortBox = $('#sort-files');
try {
  const saved = localStorage.getItem('fileSort');
  if (saved && [...sortBox.options].some((o) => o.value === saved)) sortBox.value = saved;
} catch { /* 浏览器不让存，就用默认的 */ }
const sortMode = () => sortBox.value || 'owner';
const flatList = () => sortMode() !== 'owner';
// 每种排法各记各的方向：1 升序，-1 降序。更新时间默认降序，新的在前
const sortDirs = { owner: 1, name: 1, time: -1 };
try {
  const saved = JSON.parse(localStorage.getItem('fileSortDir')) || {};
  for (const mode of Object.keys(sortDirs)) if (Math.abs(saved[mode]) === 1) sortDirs[mode] = saved[mode];
} catch { /* 用默认的方向 */ }
const sortDir = () => sortDirs[sortMode()];
const dirBtn = $('#sort-dir');
function renderSortDir() {
  const word = (d) => (d > 0 ? '升序' : '降序') + (sortMode() === 'time' ? (d > 0 ? '，旧的在前' : '，新的在前') : '');
  dirBtn.classList.toggle('desc', sortDir() < 0);
  dirBtn.title = `现在是${word(sortDir())}。点一下改成${word(-sortDir())}`;
  dirBtn.setAttribute('aria-label', dirBtn.title);
}
renderSortDir();
dirBtn.addEventListener('click', () => {
  sortDirs[sortMode()] *= -1;
  try { localStorage.setItem('fileSortDir', JSON.stringify(sortDirs)); } catch { /* 不影响排序 */ }
  dirBtn.classList.add('still');
  renderSortDir();
  renderVideos();
  $('#video-list').scrollTop = 0;
});
dirBtn.addEventListener('pointerleave', () => dirBtn.classList.remove('still'));
sortBox.addEventListener('change', async () => {
  try { localStorage.setItem('fileSort', sortBox.value); } catch { /* 不影响排序 */ }
  renderSortDir();
  resetSearchFold();
  lastListKey = '';
  renderVideos();
  const show = () => { $('#video-list').scrollTop = 0; $('#video-list .video-item.active')?.scrollIntoView({ block: 'nearest' }); };
  show();
  if (!collapsedFor(pid).size) return;
  appliedState = stateSeq; // 收起的成员的文件还没取来（或者不用再取了），重新要一次
  await refresh();
  show();
});

// 名称里的数字按大小排，“第2集”在“第10集”前面
const byName = (a, b) => videoName(a).localeCompare(videoName(b), 'zh', { numeric: true });

// 按版本组归并，每组最新版本排第一
function groupVersions(list) {
  const groups = new Map();
  for (const v of list) {
    if (!groups.has(v.group)) groups.set(v.group, []);
    groups.get(v.group).push(v);
  }
  const out = [...groups.values()].map((vs) => vs.sort((a, b) => b.version - a.version));
  return out.sort((a, b) => byName(a[0], b[0]));
}

// 文件名去掉扩展名和末尾的版本号，比如 LAX43_EP03_v02.mp4 → LAX43_EP03
const baseName = (name) => name.replace(/\.[^.]+$/, '').replace(VER_MARK, '');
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

// 最新版本是主行，旧版本缩进列在下面。原主人那边现在看不到、显示的是同事存着的备份时，名字下面标“备份版”；
// 他后来用同名文件又导出过，这是更早那一次的备份时，标“旧导出”和导出时间，不然几条一模一样的分不清新旧。
// from 是不按用户分组时写在名字下面的：是谁的、什么时候更新的
function videoRow(v, ownerId, sub, counts, unread, from = '') {
  const n = counts[v.fp] || 0;
  const fresh = unread.get(v.fp) || 0;
  const active = cur && cur.fp === v.fp && cur.owner === ownerId;
  const unopened = S.unopened.get(ownerId)?.has(v.fp);
  const path = v.dir && v.dir !== '.' ? `${v.dir}/${v.name}` : v.name;
  const peer = S.peers?.find((p) => p.id === ownerId);
  const source = ownerId === S.me.id ? `本机分享${v.missing ? '（原文件已不在）' : '，' + path}`
    : `来自${personName(ownerId, peer?.name || v.originName) || '同事'}的分享${v.local ? '，本机已备份' : ''}`;
  const holders = v.holders?.length ? `，备份在${v.holders.join('、')}` : '';
  const notes = [from && `<span title="${esc(from)}">${esc(from)}</span>`,
    v.old ? `<span title="原主人后来用同名文件换掉了它，这是更早那次导出的备份${esc(holders)}">旧导出 · ${fmtTime(v.modTime)}</span>`
      : v.backup && `<span title="原主人那边现在看不到这个文件，可能删了，也可能他的电脑还没连上。这是同事存着的备份${esc(holders)}">备份版</span>`].filter(Boolean);
  return `<button type="button" class="video-item ${sub ? 'sub' : ''} ${active ? 'active' : ''} ${v.missing ? 'missing' : ''} ${unopened ? 'unopened' : ''}" data-owner="${esc(ownerId)}" data-fp="${esc(v.fp)}" aria-pressed="${!!active}">
    <span class="name-col"><span class="name" title="${unopened ? '新文件，还没打开过。' : ''}${NOUN[kindOfV(v)]}，${esc(source)}${esc(holders)}">${ico(KIND_ICON[kindOfV(v)], 'kind-ico')}${esc(versionedName(v))}</span>
      ${notes.length ? `<span class="sub-note">${notes.join(' · ')}</span>` : ''}</span>
    ${v.missing ? '<span class="ver">文件已不在</span>' : ''}${tooBig(v, ownerId) ? `<span class="ver" title="超过 ${S.project.autoBackup.limitMB} MB，不自动备份；要的话选中它，点“备份”">${fmtBytes(v.size)}</span>` : ''}
    ${v.suggest ? '<span class="tag">新版本？</span>' : ''}
    ${fresh ? `<span class="new-dot" title="${fresh} 条未读提醒，显示对应批注后标为已读"></span>` : ''}
    ${n ? `<span class="badge count" title="${n} 条批注和回复">${n}</span>` : ''}</button>
    ${active ? `<div class="video-tools">${backupButton(v, ownerId)}
      ${btn('share', '链接', 'data-vtool="share" title="复制当前版本的文件链接，供项目成员打开。新成员请先发邀请链接。"')}
      ${btn('export', '导出', `data-vtool="export" title="导出批注：把这个版本的所有批注导出成一个${kindOfV(v) === 'audio' ? '' : '带截图的'}网页表格"`)}</div>` : ''}`;
}

// tellButton 在自己删掉、同事还存着备份的文件下面：告诉他们不要了，可以清理。通知过的变灰，等对方清理完，这一行就没了
function tellButton(v) {
  if (v.missing || !v.holders?.length || !(v.backup || v.old)) return '';
  const who = v.holders.join('、');
  if (S.project.dropped?.includes(v.fp)) return `<button disabled title="已通知${esc(who)}。对方清理完，这里就不再显示；对方也可以选择保留">${ico('check')}<span>已通知</span></button>`;
  return btn('bell', '通知', `data-vtool="tell" title="告诉${esc(who)}：这个文件不要了，备份可以清理"`);
}

// tooBig：开着自动备份时，这个文件是不是因为太大没有自动备份
function tooBig(v, ownerId) {
  const ab = S.project?.autoBackup;
  return !!ab?.on && ownerId !== S.me.id && !v.missing && !v.local && v.size > ab.limitMB * (1 << 20);
}

// backupButton 是同事的视频下面的"备份"：存一份到本机共享文件夹的"备份"里，原主人不在时别人也能从你这里看。
// 自己的视频没有这个按钮；正在备份（转圈）时按钮变灰。已经备份过的打对勾，鼠标移上去变成“移除备份”，见 cancelBackup。
function backupButton(v, ownerId) {
  if (ownerId === S.me.id) return tellButton(v);
  if (v.missing) return '';
  if (v.local) return `<button class="swap" data-vtool="unbackup" aria-label="移除本机备份" title="已备份到本机。点“移除”并确认后，将本机副本移到${trashName()}"><span class="was">${ico('check')}<span>已存</span></span><span class="then">${ico('trash')}<span>移除</span></span></button>`;
  if ((S.downloads || []).some((d) => d.project === pid && d.fp === v.fp && dlActive(d) && d.state !== 'nospace')) return `<button disabled title="正在备份，点左上角“传输”看进度">${ico('spinner', 'spin')}<span>备份</span></button>`;
  return btn('backup', '备份', `data-vtool="backup" title="把这个${noun(v)}存一份到你的“备份”文件夹。原主人不在线时，大家也能从你这里看，批注是同一套"`);
}

// 每个项目分别记住收起的成员。选中项不依赖列表节点，收起后播放和批注继续。
const collapsedGroups = new Map();
function collapsedFor(project) {
  if (!collapsedGroups.has(project)) {
    let ids = [];
    try { ids = JSON.parse(localStorage.getItem(`collapsed:${project}`) || '[]'); } catch { /* 浏览器可能禁用存储 */ }
    collapsedGroups.set(project, new Set(Array.isArray(ids) ? ids : []));
  }
  return collapsedGroups.get(project);
}
function setCollapsed(owner, collapse) {
  const ids = collapsedFor(pid);
  if (collapse) ids.add(owner); else ids.delete(owner);
  try { localStorage.setItem(`collapsed:${pid}`, JSON.stringify([...ids])); } catch { /* 本页内仍然有效 */ }
  lastListKey = '';
}

// 折叠只影响本页的定时请求。链接、提醒、搜索和版本管理按需读取，
// 不必修改折叠偏好，也不阻止其他网页或后台的同步和自动备份。
const searchBox = $('#media-search');
let searchCatalog = null;
const searchFolded = new Set();
const searchTerm = () => searchBox.value.trim().toLocaleLowerCase();
// foldedNow 是现在收起的成员。不按用户分组时没有收起这回事，选回“按用户名称”还是原来的样子
const noneFolded = new Set();
const foldedNow = () => (flatList() ? noneFolded : collapsedFor(pid));
function resetSearchFold() {
  searchCatalog = null;
  searchFolded.clear();
}

function viewQuery(keep = cur?.fp) {
  const folded = [...foldedNow()];
  if (!folded.length) return '';
  return '&fold=' + encodeURIComponent(folded.join(',')) + (keep ? '&keep=' + encodeURIComponent(keep) : '');
}

async function readCatalog(keep) {
  const project = pid;
  try {
    const s = await api('/api/state?brief=1&p=' + encodeURIComponent(project) + (keep ? viewQuery(keep) : ''));
    if (pid === project && s.project?.id === project) return s.project;
  } catch { if (pid === project) toast('读取文件列表失败，请重试'); }
  return null;
}

function resetSearch() {
  searchBox.value = '';
  resetSearchFold();
}

searchBox.addEventListener('input', async () => {
  searchFolded.clear();
  if (!searchTerm()) searchCatalog = null;
  // 一次搜索只补取一次折叠成员的清单。正常轮询继续只返回可见文件。
  if (searchTerm() && foldedNow().size && !searchCatalog) {
    const request = searchCatalog = { loading: true };
    renderVideos();
    const result = await readCatalog();
    if (searchCatalog !== request) return;
    searchCatalog = result;
  }
  renderVideos();
  $('#video-list').scrollTop = 0;
});
function catalogList(project, owner) {
  return (owner === S.me.id ? project?.mine : project?.peers?.find((p) => p.id === owner)?.videos) || [];
}

// ---------- 列表上的说明 ----------
// 打开项目是一步一步来的：先看到成员，再看到他们的文件；自己的文件边查边列。没到齐之前说清楚到哪一步了，
// 不能写“没有”。busy 是正在做什么，写在这个人的文件上面；empty 是确实没有时写的话，自己的还带着该做什么

const stillLooking = (ms) => Date.now() - enteredAt < ms;
const sideBtn = {
  upload: () => btn('upload', '上传', 'class="mini" data-side="upload" title="选择文件后会复制到本机“分享”文件夹，原文件保留。上传时请保持网页打开。"'),
  open: () => btn('folder', '打开', 'class="mini" data-side="open" title="打开“分享”文件夹，要给同事看的放进去"'),
  invite: () => btn('users', '邀请', 'class="mini" data-side="invite" title="复制邀请链接（含加入码），只发给要加入的人"'),
};

function hasReviewFiles(p = S?.project) {
  return [S?.mine, ...(S?.peers || []).map((x) => x.videos)].some((l) => l?.length) || Object.values(p?.folded || {}).some((n) => n > 0);
}

function mineNote() {
  const { opening, scan } = S.project;
  if (S.shareError) return { empty: '共享文件夹打不开，先按页面顶部的提示处理' };
  const busy = opening ? '正在打开共享文件夹…' : !scan ? '' : scan.total ? `正在检查文件 ${scan.done} / ${scan.total}` : '正在检查文件…';
  return { busy, empty: `也可以把文件放进“分享”文件夹，稍后会自动列出。<div class="row">${hasReviewFiles() ? sideBtn.upload() : '<span>分享文件夹</span>'}${sideBtn.open()}</div>` };
}

function peerNote(p) {
  if (!p.online) return { empty: p.videos ? '他还没有放文件' : '不在线，还没看到过他的文件' };
  return { busy: p.scanning ? '正在整理文件，稍等…' : p.videos ? '' : '正在读取文件…', empty: '他还没有放文件' };
}

// skipNotes 说明自己的哪些文件没列出来、该怎么办，不然只会觉得文件不见了
function skipNotes() {
  const { seq, unsupported, folders } = S.project?.skipped || {};
  const some = ({ n, names }) => `${names.join('、')}${n > names.length ? '等' : ''}`;
  return [
    unsupported && `还有 ${unsupported.n} 个视频这里放不了（${some(unsupported)}），请导出成 H.264 的 MP4。`,
    seq && `有 ${seq} 张连号的图片是序列帧，没有列出来。要审的话，请导出成视频。`,
    folders && `${folders.n} 个文件夹没有读取权限，里面的文件没有列出来：${some(folders)}。`,
  ].filter(Boolean);
}

// aloneNote 是一个同事都没看到时，列表最下面写的
function aloneNote() {
  if (stillLooking(6000)) return '正在找这个项目里的同事…';
  const invite = hasReviewFiles() ? sideBtn.invite() : '';
  return S.people.length ? `同事都不在线。${invite}` : `还没有同事加入。${invite}`;
}

// renderHint 是没打开文件时，中间写的话：有文件就请他选一个，没有就说现在到哪一步了、接下来能做什么
function renderHint() {
  const el = $('#empty-hint');
  const p = S?.project;
  const files = hasReviewFiles(p);
  const waiting = p && (mineNote().busy || (S.peers.some((x) => peerNote(x).busy) && '正在读取同事的文件…'));
  const html = files ? '从左边选一个视频、图片或音频开始审片' : !p ? '' : S.shareError ? '共享文件夹打不开，先按页面顶部的提示处理' : waiting
    || `<p>上传素材，或邀请同事加入</p>
      <div class="row">${sideBtn.upload()}${sideBtn.invite()}</div>
      <p class="hint">文件会复制到本机“分享”文件夹，原文件保留。上传时请保持网页打开。</p>`;
  if (el.dataset.html === html) return;
  el.innerHTML = html;
  el.dataset.html = html;
}

function onSideClick(e) {
  const act = e.target.closest('[data-side]')?.dataset.side;
  if (act === 'upload') pickUpload();
  if (act === 'stop-upload') stopUpload(pid);
  if (act === 'open') post(inP('/open-share')).catch((err) => tell(err.message));
  if (act === 'invite') shareProject(pid);
  return !!act;
}
$('#empty-hint').addEventListener('click', onSideClick);

function renderVideos() {
  renderHint();
  if (!S?.project) {
    lastListKey = '';
    $('#video-list').innerHTML = '';
    return;
  }
  if (heldIn('#video-list')) return; // 松开以后下一次轮询再画
  const query = searchTerm();
  const groups = [];
  const fresh = inboxItems().filter((it) => !it.read);
  const unreadCounts = new Map();
  for (const { video } of fresh) unreadCounts.set(video.fp, (unreadCounts.get(video.fp) || 0) + 1);
  const counts = query && searchCatalog?.counts ? { ...searchCatalog.counts, ...S.counts } : S.counts;
  let matches = 0;
  function addGroup(id, name, online, data, note, mine = false) {
    const folded = (query && !flatList() ? searchFolded : foldedNow()).has(id);
    const total = S.project.folded?.[id] ?? data.length;
    const isCurrent = cur?.owner === id;
    const active = isCurrent && (data.find((v) => v.fp === cur.fp) || (cur.name && !cur.placeholder && cur));
    let videos = data;
    if (query) {
      if (foldedNow().has(id) && searchCatalog?.id === pid) videos = catalogList(searchCatalog, id);
      const byMember = [name, mine ? S.me.name : ''].some((n) => n.toLocaleLowerCase().includes(query));
      if (!byMember) videos = videos.filter((v) => [v.name, videoName(v), versionedName(v)].some((n) => n.toLocaleLowerCase().includes(query)));
      if (!byMember && !videos.length && !active) return;
      matches += videos.length || (byMember ? 1 : 0);
    }
    const current = active && (folded || (query && !videos.some((v) => v.fp === active.fp))) ? active : null;
    const matched = videos.length;
    if (folded) videos = [];
    const unread = folded && fresh.some((it) => it.video.owner === id);
    const unopened = folded && S.unopened.get(id)?.size > 0; // 收起来的看不到文件，加粗他的名字
    const loading = !folded && !query && S.project.folded?.[id] != null;
    const skipped = mine && !folded && !query ? skipNotes() : [];
    // 还没有文件时，“上传”和“打开”一起放在下面的说明里
    const upload = mine && total > 0 && !S.shareError && !S.project.opening;
    groups.push({ id, name, mine, online, folded, current, videos, unread, unopened, total, matched, loading, skipped, upload, sending: mine && uploads.has(pid), note: folded ? {} : note });
  }
  addGroup(S.me.id, '我的分享', true, S.mine || [], mineNote(), true);
  // “我的分享”总在最上面，在线的总在离线的前面，方向只管名字
  const people = (S.peers || []).map((p) => ({ p, name: personName(p.id, p.name) }));
  if (!flatList()) people.sort((a, b) => b.p.online - a.p.online || sortDir() * a.name.localeCompare(b.name, 'zh', { numeric: true }));
  for (const { p, name } of people) addGroup(p.id, name, p.online, p.videos || [], peerNote(p));
  const alone = !query && !(S.peers || []).length ? aloneNote() : '';
  const backing = (S.downloads || []).filter((d) => d.project === pid && d.fp && dlActive(d)).map((d) => d.fp);
  const key = JSON.stringify([groups, [...S.unopened].map(([id, fps]) => [id, ...fps]), counts, fresh.map((it) => it.video.fp), query, searchCatalog?.loading, alone,
    cur?.fp, cur?.owner, backing, tourDemo, sortMode(), sortDir(), S.project.autoBackup?.on, S.project.autoBackup?.limitMB]);
  if (key === lastListKey) return;
  lastListKey = key;
  const say = (html, cls = '') => `<div class="empty-group${cls}">${html}</div>`;
  let html = flatList() ? flatHTML(groups, query, say, counts, unreadCounts) : groups.map((g) => {
    const { folded, unread, unopened, note } = g;
    let items = g.current ? videoRow(g.current, g.id, false, counts, unreadCounts) : '';
    if (!folded) items += groupVersions(g.videos).map((vs) => vs.map((v, i) => videoRow(v, g.id, i > 0, counts, unreadCounts)).join('')).join('');
    if (g.loading) items += say('正在更新文件…');
    if (g.sending) items = say(`<span id="up-text">${esc(uploadText())}</span>${btn('x', '取消', 'class="mini" data-side="stop-upload" title="停下来，已经传好的留着"')}`, ' busy') + items;
    if (note.busy) items = say(note.busy, ' busy') + items;
    else if (!folded && !items && note.empty) items = say(note.empty);
    items += g.skipped.map((t) => say(esc(t), ' skipped')).join('');
    const label = esc(g.name + (g.online ? '' : '（离线）'));
    const total = `<span class="group-total">${query ? g.matched + ' / ' : ''}${g.total || !note.busy ? g.total : ''}</span>`;
    const head = `<button type="button" class="group-head member-toggle" data-group-owner="${esc(g.id)}"
      aria-expanded="${!folded}" title="${folded ? '展开' : '收起'}${label}的文件">
      <span aria-hidden="true" class="fold-arrow"></span><span class="dot ${g.online ? 'on' : ''}"></span>
      <span class="group-name${unopened ? ' unopened' : ''}">${label}</span>${unread ? '<span class="new-dot" aria-label="有未读提醒"></span>' : ''}
      ${g.mine ? '' : total}</button>`;
    // 按钮里不能再放按钮，所以自己这一行外面多一层；点这一行别的地方也是收起、展开
    return (g.mine ? `<div class="mine-head" data-group-owner="${esc(g.id)}">${head}${g.upload ? sideBtn.upload() : ''}${total}</div>` : head) + items;
  }).join('');
  if (query) {
    const message = searchCatalog?.loading ? '正在搜索…' : !(flatList() ? groups.some((g) => g.matched) : matches) ? '没有匹配的文件或成员' : '';
    if (message) html = `<div class="empty-group" role="status">${message}</div>` + html;
  }
  if (tourDemo) { // 讲"说明"时的示例，见 tour.js
    if (!cur || !html.includes('data-vtool="backup"')) html += demoListHTML();
  } else if (alone) {
    html += say(alone, ' alone');
  }
  const focus = document.activeElement?.closest?.('.video-item')?.dataset;
  $('#video-list').innerHTML = html;
  if (focus) [...document.querySelectorAll('.video-item')].find((b) => b.dataset.fp === focus.fp && b.dataset.owner === focus.owner)?.focus({ preventScroll: true });
}

// flatHTML 是不按用户分组的列表。同一个片子的几个版本仍然在一起，旧版本跟在最新的下面。
// 分组时写在每个人名下的话（正在读文件、哪些没列出来），集中写在最上面和最下面
function flatHTML(groups, query, say, counts, unread) {
  const byTime = sortMode() === 'time';
  const from = (g, v, sub) => [sub ? '' : g.mine ? '我的分享' : `来自 ${g.name}${g.online ? '' : '（离线）'}`, byTime && !v.old && v.modTime ? fmtTime(v.modTime) : ''].filter(Boolean).join(' · ');
  const newest = (vs) => Math.max(...vs.map((v) => v.modTime || 0));
  const all = groups.flatMap((g) => groupVersions(g.videos).map((vs) => ({ g, vs, at: newest(vs) })));
  const dir = sortDir();
  all.sort((a, b) => (byTime ? dir * (a.at - b.at) || byName(a.vs[0], b.vs[0]) : dir * byName(a.vs[0], b.vs[0])) || a.g.name.localeCompare(b.g.name, 'zh'));
  const pinned = groups.filter((g) => g.current).map((g) => videoRow(g.current, g.id, false, counts, unread, from(g, g.current))); // 正在看的，搜索时没搜到也留着
  const mine = groups.find((g) => g.mine);
  const count = (id, list) => S.project.folded?.[id] ?? (list || []).length; // 搜索时没搜到的人不在 groups 里，总数要另外算
  const total = (S.peers || []).reduce((n, p) => n + count(p.id, p.videos), count(S.me.id, S.mine));
  const matched = groups.reduce((n, g) => n + g.matched, 0);
  const top = [];
  if (mine?.sending) top.push(say(`<span id="up-text">${esc(uploadText())}</span>${btn('x', '取消', 'class="mini" data-side="stop-upload" title="停下来，已经传好的留着"')}`, ' busy'));
  if (!query) {
    for (const g of groups) if (g.note.busy) top.push(say(g.mine ? g.note.busy : esc(`${g.name}：${g.note.busy}`), ' busy'));
    if (groups.some((g) => g.loading)) top.push(say('正在更新文件…', ' busy'));
    // 共享文件夹打不开的要说；自己没有文件、别人有的时候不用说，上面有“上传”
    if (mine && !mine.note.busy && !mine.sending && (S.shareError || !total)) top.push(say(mine.note.empty));
  }
  const upload = total > 0 && !S.shareError && !S.project.opening;
  return `<div class="flat"><div class="flat-head"><span class="group-name">全部文件</span>${upload ? sideBtn.upload() : ''}<span class="group-total">${query ? `${matched} / ` : ''}${total}</span></div>
    ${top.join('')}${pinned.join('')}${all.map(({ g, vs }) => vs.map((v, i) => videoRow(v, g.id, i > 0, counts, unread, from(g, v, i > 0))).join('')).join('')}
    ${(mine?.skipped || []).map((t) => say(esc(t), ' skipped')).join('')}</div>`;
}

$('#video-list').addEventListener('click', (e) => {
  if (onSideClick(e)) return;
  const head = e.target.closest('[data-group-owner]');
  if (head) {
    const owner = head.dataset.groupOwner;
    if (searchTerm()) {
      if (searchFolded.has(owner)) searchFolded.delete(owner); else searchFolded.add(owner);
    } else {
      const wasFolded = collapsedFor(pid).has(owner);
      setCollapsed(owner, !wasFolded);
      appliedState = stateSeq;
      if (wasFolded) refresh();
    }
    renderVideos();
    [...document.querySelectorAll('.member-toggle')].find((b) => b.dataset.groupOwner === owner)?.focus({ preventScroll: true });
    return;
  }
  // 当前视频名下面的"备份"（备份过的是"移除备份"）"链接""导出"
  const tool = e.target.closest('[data-vtool]')?.dataset.vtool;
  if (tool === 'share') { shareVideo(); return; }
  if (tool === 'export') { exportAnnotations(); return; }
  if (tool === 'backup') { backupVideo(); return; }
  if (tool === 'unbackup') { cancelBackup(); return; }
  if (tool === 'tell') { tellHolders(); return; }
  const el = e.target.closest('.video-item');
  if (el) {
    const { owner, fp } = el.dataset;
    const fromSearch = catalogList(searchCatalog, owner).find((v) => v.fp === fp);
    if (selectVideo(owner, fp, null, fromSearch) && searchTerm()) {
      resetSearch();
      renderVideos();
    }
  }
});

function findVideo(ownerId, fp) {
  if (ownerId === S.me.id) return { v: (S.mine || []).find((x) => x.fp === fp), ownerName: S.me.name };
  const p = (S.peers || []).find((x) => x.id === ownerId);
  return { v: p?.videos?.find((x) => x.fp === fp), ownerName: p && personName(p.id, p.name) };
}

// 跨项目恢复、文件链接和提醒都可以直接打开折叠组中的一项。
async function openListedVideo(owner, fp, ref) {
  const project = pid, before = cur;
  let source = S.project;
  if (!source) return false; // 刚换了标签页，程序这时没有回应
  if (Object.keys(source.folded || {}).length && !findVideo(owner, fp).v) {
    source = await readCatalog(fp);
    if (project !== pid || cur !== before || !source) return false;
  }
  const ids = [owner, S.me.id, ...(source.peers || []).map((p) => p.id)];
  for (const id of ids) {
    const v = catalogList(source, id).find((x) => x.fp === fp);
    if (v) return selectVideo(id, fp, ref, v);
  }
  return ref ? selectVideo(owner, fp, ref) : false;
}
