'use strict';

// 资产库网页的主干：轮询资料、顶栏和左侧栏、按地址显示哪一页。其他文件里的函数都在这之后才会用到这里的变量。

let S = null; // GET /api/library 的结果，加上下面 setState 里的几张索引
const ui = {
  route: resolveRoute(location.hash),
  mode: 'mood',               // 瀑布流在看哪种图，先看氛围图（用户定的）
  filters: { ...blankFilters },
  allTags: false,
  mineOnly: '',
  cols: savedCols(),          // 瀑布流排几列，{ body, rest }，见 COLS
  seed: Math.floor(Math.random() * 2 ** 32), // 随机顺序用的，每次打开、刷新网页都不同
  logTab: '',                 // 操作记录页在看哪一样：空的是记录，devices 是大家的电脑
  batchTab: 'upload',         // 批量管理里在做哪一样：upload 上传，assign 分配创建人和项目，check 检查放错的图，old 旧项目
  bulk: null,                 // 分配时选中的资产编号，不在分配时是空的
};

function setState(next) {
  // 程序给的造型没有固定的先后，不排好的话，分数、时间一样的卡片每次刷新都会换位置
  next.looks.sort((x, y) => y.created - x.created || (x.id < y.id ? -1 : 1));
  const byLook = Map.groupBy([...next.looks].reverse(), (l) => l.asset);
  const seen = new Map();
  for (const p of next.people) seen.set(p.name, (seen.get(p.name) ?? 0) + 1);
  S = {
    notes: [],
    ...next,
    byId: new Map(next.assets.map((a) => [a.id, a])),
    byCode: new Map(next.assets.map((a) => [a.code, a])),
    byName: Map.groupBy(next.assets.filter((a) => !a.scene).sort( /* 场景可以同名 */ (x, y) => x.created - y.created), (a) => nameKey(a.name)),
    lookById: new Map(next.looks.map((l) => [l.id, l])),
    looksOf: (id) => byLook.get(id) ?? [], // 从旧到新
    person: new Map(next.people.map((p) => [p.id, p])),
    twice: (name) => seen.get(name) > 1,
  };
  for (const l of next.looks) l.scene = !!S.byId.get(l.asset)?.scene; // 是场景的变体
  if (ui.bulk) for (const id of ui.bulk) if (!S.byId.has(id)) ui.bulk.delete(id);
}
// who 是显示用的名字：重名时后面带设备码前四位，自己后面写“我”
function who(id, name) {
  const p = S.person.get(id);
  const now = p?.name || name;
  return id && id === S.me.id ? `${now}（我）` : p && S.twice(now) ? `${now}（${p.code.slice(0, 4)}）` : now;
}

// ---------- 轮询 ----------

let etag = '', asked = 0, applied = 0, fails = 0;
// refresh 问一次资料，没变时（304）不重画。只丢弃比已显示结果更早的回应
async function refresh() {
  const seq = ++asked;
  let r, next;
  try {
    r = await fetch(`/api/library${document.hasFocus() ? '?f=1' : ''}`, { // f 是有人正看着，见 library_names.go 的 pushLibraryNotes
      headers: etag ? { 'If-None-Match': etag } : {}, signal: AbortSignal.timeout(20000) });
    if (r.status !== 304 && !r.ok) throw new Error(r.status);
    next = r.status === 304 ? null : await r.json();
  } catch {
    if (seq > applied && ++fails === 3) render(); // 偶尔一次取不到不算
    return;
  }
  const back = fails >= 3;
  fails = 0;
  if (seq <= applied) return;
  applied = seq;
  if (next) {
    etag = r.headers.get('ETag') ?? '';
    setState(next);
  }
  if (next || back) render();
}

// ---------- 页面 ----------

const compact = matchMedia('(max-width: 820px)');
const onGallery = () => !ui.route.parts.length || ui.route.parts[0] === 'new';
const scopeProject = () => { // 正在看哪个项目，新建资产时默认选用到它
  const [page, ref] = ui.route.parts;
  return S.projects.find((p) => p.ref === (page === 'projects' ? refOf(ref) : onGallery() ? ui.filters.project : ''));
};
let shownImages = { pictures: [], count: 0 }; // 现在列出来的图，批量管理的“全选”用
const currentImages = () => shownImages;

function topbar(page, side, results) {
  const now = (key) => (page === key ? ' aria-current="page"' : '');
  const tab = (key, text) => `<a class="tab" href="#/${key}"${now(key)}>${text}</a>`;
  const tool = (key, icon, text) => `<a class="btn" href="#/${key}" title="${text}"${now(key)}>${ico(icon, 15)}<span>${text}</span></a>`;
  if (S.readonly) { // 只用浏览器来看的：没有自己的项目和资产，要改东西得装程序
    return `<header class="topbar" data-key="top"><span class="brand">MOREnMO</span><nav class="tabs" aria-label="导航">${tab('', '资产仓库')}<a class="tab" href="/rate">赛个脸吧</a></nav>
      ${side && compact.matches ? `<button type="button" class="btn" data-act="drawer">${ico('settings', 15)}筛选</button>` : ''}<span class="spacer"></span>
      ${compact.matches ? '' : `<a class="btn" href="/install" title="这里只能看和下载。装好程序，才能上传、选用资产和审片">${ico('download', 15)}<span>安装程序</span></a>`}</header>`; // 手机上装不了，不显示
  }
  const uploading = batch.stop ? `上传中 ${batch.at}/${batch.count}` : '批量管理';
  return `<header class="topbar${S.me.admin ? ' many' : ''}" data-key="top">
    <a class="brand" href="/review" data-tip="切换到内部审片" aria-label="切换到内部审片">MOREnMO</a>
    <nav class="tabs" aria-label="导航">${tab('', '资产仓库')}${tab('projects', '当前项目')}${tab('mine', '我的资产')}${tab('rate', '赛个脸吧')}</nav>
    ${side && compact.matches ? `<button type="button" class="btn" data-act="drawer">${ico(results === undefined ? 'folder' : 'settings', 15)}${results === undefined ? '项目' : '筛选'}</button>` : ''}
    <span class="spacer"></span>
    <span class="me" title="设备码 ${esc(S.me.code)}，重名时用来区分">${esc(S.me.name)}</span>
    <nav class="tools" aria-label="管理">${S.me.admin ? tool('batch', 'layers', uploading) + tool('rating', 'star', '评分管理') + tool('logs', 'history', '操作记录') : ''}${tool('storage', 'backup', '存储空间')}${notesBtn()}${btn('help', '说明', 'data-act="help" title="使用说明：选一个主题，在界面上指给你看"')}${btn('bug', '提个bug', 'data-act="bug" title="遇到问题，写下来发到 Lark 群"')}${btn('settings', '设置', 'data-act="setup" title="「资产库」文件夹、用户名、程序版本和更新"')}</nav></header>`;
}

function banners() {
  const bar = (key, text, button = '', cls = 'bad') => `<div class="banner ${cls}" role="alert" data-key="${key}"><span class="grow">${text}</span>${button}</div>`;
  const [news, buttons] = updateBanner();
  const gone = S.notes.filter((n) => n.kind === 'gone').length;
  return [
    news && bar('update', esc(news), buttons, 'news'),
    S.notice && bar('notice', esc(S.notice).replaceAll('\n', '<br>'), btn('check', '好的', 'data-act="notice-ok" title="知道了，不再显示"'), ''),
    fails >= 3 && !updatingTo && bar('off', '连不上程序，可能已经退出了。请重新打开程序，这里会自动恢复。没保存的内容还在，先别关网页。'),
    !S.ready && S.error && bar('home', esc(S.error), btn('folder', '指定', 'data-act="move-home" title="重新指定「资产库」文件夹在哪"')),
    gone && bar('gone', `你下载过的 ${gone} 项已经从资产库里删除，要不要清理本机的？`, btn('search', '查看', 'data-act="notes" title="逐项选清理还是保留"'), ''),
    siteTip() && bar('site', siteTip(), btn('check', '好的', 'data-act="site-kept" title="知道了，不再显示"'), ''),
    S.low && bar('low', '磁盘快满了，自动存的资产先停下了。腾出空间以后会接着存。', '<a href="#/storage">看看占了多少</a>', ''),
  ].filter(Boolean).join('');
}

const missingPage = () => `<main class="page"><div class="empty"><h1>没有这个页面</h1><a class="btn" href="#/" title="返回资产库">${ico('undo', 15)}返回</a></div></main>`;

function workspace() {
  const [page = '', key] = ui.route.parts;
  const id = page === 'c' ? findAsset(S, key)?.id ?? key : key;
  const ref = page === 'projects' ? refOf(id) : '';
  const assigning = page === 'batch' && S.me.admin && ui.batchTab === 'assign';
  const isGallery = onGallery() || assigning; // 左侧有筛选、右侧是瀑布流的两页
  if (assigning) ui.bulk ??= new Set(); else ui.bulk = null;
  let content, side = '', results;
  if (isGallery) {
    const data = catalog(S, ui.filters, modeNow());
    shownImages = { ...galleryImages(data, modeNow(), ui.filters.sort, ui.seed), only: onlyOther(S, ui.filters, ui.mode) };
    content = assigning ? assignPage(shownImages) : libraryPage(data, shownImages);
    side = filtersPanel(data.tags);
    results = shownImages.pictures.length;
  }
  if (page === 'projects' && !S.readonly) side = projectNav(ref);
  if (S.readonly && page && !['c', 'new'].includes(page)) content = missingPage();
  content ??= page === 'c' && id ? assetPage(id)
    : ref ? projectPage(S.projects.find((p) => p.ref === ref))
    : page === 'projects' ? projectsPage()
      : page === 'mine' ? minePage()
        : page === 'rate' ? ratePage(key)
        : page === 'storage' ? storagePage()
          : page === 'logs' && S.me.admin ? logPage()
            : page === 'rating' && S.me.admin ? ratingAdminPage(key)
            : page === 'batch' && S.me.admin ? (ui.batchTab === 'old' ? oldPage() : ui.batchTab === 'check' ? checkPage() : batchPage())
              : missingPage();
  if (!S.ready && page !== 'projects') content = `<main class="page"><div class="empty"><p>${S.error ? '资产库现在打不开，处理好上面的问题就能恢复。' : '正在打开资产库…'}</p></div></main>`;
  const panel = `<div class="side-scroll">${side}</div>`;
  return `<div class="workspace" data-key="work">${topbar(page === 'c' || page === 'new' ? '' : page, side, results)}
    ${!side ? '' : compact.matches ? `<dialog class="drawer" data-key="drawer" aria-label="${isGallery ? '筛选' : '我的项目'}">${panel}<div class="see-results"><span class="grow dim" role="status">${isGallery ? `${results} 个结果` : ''}</span>${isGallery ? btn('check', '查看', 'data-act="drawer-close"', 'primary') : btn('x', '关闭', 'data-act="drawer-close"')}</div></dialog>`
    : `<aside class="side" data-key="side-${page}">${panel}${isGallery ? colsSlider() : ''}</aside>`}
    <div class="content" data-key="content-${page}-${id ?? ''}">${banners()}${content}</div></div>`;
}
acts['notice-ok'] = () => post('/api/notice/ok').then(refresh, (e) => toast(e.message, true));
acts.drawer = () => $('.drawer').showModal();
acts['drawer-close'] = () => $('.drawer').close();
document.addEventListener('click', (e) => {
  const drawer = $('.drawer[open]');
  if (drawer && (e.target === drawer || (e.target.closest('a') && drawer.contains(e.target)))) drawer.close();
});

let soon = 0;
// renderSoon 用在一下子会来很多次的时候：上传进度、小图取不到
function renderSoon() { soon ||= setTimeout(render, 150); }
function render() {
  clearTimeout(soon);
  soon = 0;
  if (!S) {
    if (fails >= 3) patch($('#root'), '<main class="login"><p>连不上程序，请确认它还开着。这里会自动再试。</p></main>');
    return;
  }
  patch($('#root'), startPage() || workspace());
  if (document.activeElement === document.body) $('.login [autofocus]')?.focus();
  watchCards();
  paintBatch();
  paintCols();
  paintLooks();
  paintHead();
  mountRater();
  for (const d of [...dialogs]) d.paint();
}

// ---------- 地址 ----------

// enter 是打开一页时要做的事
function enter() {
  const { parts: [page, key], query, addLook, replace } = ui.route;
  if (replace) history.replaceState(null, '', replace);
  const project = query.get('project') ?? '';
  if (project) {
    if (ui.filters.project !== project) ui.filters = { ...blankFilters, project }; // 从详情返回时保留筛选
  } else if (page === undefined) ui.filters.project = '';
  if (!S?.ready) return;
  if (page === 'rate' && key === 'mine') loadMyRates();
  if (page === 'rating' && S.me.admin) loadRa();
  if (page === 'batch' && S.me.admin && ui.batchTab === 'check') loadCheck();
  if (page === 'logs' || page === 'storage') load(page === 'logs' ? 'log' : page);
  if (S.readonly) return;
  if (page === 'new' && !dialogs.length) newAsset();
  if (page === 'projects' && key && refOf(key) !== key) { history.replaceState(null, '', `#/projects/${refOf(key)}`); ui.route = resolveRoute(location.hash); }
  const asset = page === 'c' && findAsset(S, key);
  if (asset && key !== asset.code) history.replaceState(null, '', location.hash.replace(key, asset.code)); // 长编号、小写都换成编码
  if (addLook && asset) addTo(asset.id);
  if (query.get('notes')) { history.replaceState(null, '', '#/'); notesDialog(); }
  // 手机上详情页很长，直接滚到点进来的那套造型
  if (page === 'c' && query.get('look') && matchMedia('(max-width: 610px)').matches) document.getElementById(query.get('look'))?.scrollIntoView({ block: 'nearest' });
}
addEventListener('hashchange', () => {
  if (forReview(location.hash)) { location.replace('/review' + location.hash); return; }
  ui.route = resolveRoute(location.hash);
  newVisit();
  for (const d of [...dialogs]) if (!d.busy) d.close();
  scrollTo(0, 0);
  render();
  enter();
});
compact.addEventListener('change', render);
// 去审片前记下在看哪一页，回来时接着看
addEventListener('click', (e) => { if (e.target.closest?.('a[href="/review"]')) rememberPage(); }, true);
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });

async function begin() {
  if (leaving) return; // 正在转去审片
  const last = !location.hash && lastPage();
  if (last) {
    history.replaceState(null, '', last);
    ui.route = resolveRoute(last);
  }
  let ready = false;
  const poll = async () => {
    await refresh();
    askHere();
    if (!S || !S.ready || ready) return;
    ready = true; // 资料第一次读到以后，才打开地址里说的窗口
    enter();
    render();
    if (!S.readonly && onGallery() && !document.hidden) firstTour();
  };
  await poll();
  setInterval(() => { if (!document.hidden) poll(); }, 2000);
}
begin();
