'use strict';

// 图片瀑布流、资产库首页、左侧的筛选，和批量管理里的分配。

// ---------- 小图 ----------

const thumbUrl = (f) => `/api/library/thumb/${f.thumb}`;
const fileUrl = (f) => `/api/library/file/${f.hash}`;

// 刚同步到资料、小图还没传来的，先写一句话占着位置，每隔几秒在后台试一次，取到了再换上
const broken = new Set();
const shapeOf = (f) => (f.w && f.h ? ` style="aspect-ratio:${f.w}/${f.h}"` : '');
function pic(f, alt, shape = false) {
  const size = shape ? shapeOf(f) : '';
  return broken.has(f.thumb) ? `<span class="no-pic"${size}>图片还没传过来</span>`
    : `<img src="${thumbUrl(f)}" alt="${esc(alt)}" loading="lazy" decoding="async" data-thumb="${f.thumb}"${size}>`;
}
document.addEventListener('error', (e) => {
  const hash = e.target.dataset?.thumb;
  if (!hash || broken.has(hash)) return;
  broken.add(hash);
  renderSoon();
}, true);
setInterval(() => {
  if (document.hidden) return;
  for (const hash of [...broken].slice(0, 12)) {
    const img = new Image();
    img.onload = () => { broken.delete(hash); renderSoon(); };
    img.onerror = () => { if (broken.delete(hash)) broken.add(hash); }; // 排到后面，轮着试
    img.src = thumbUrl({ thumb: hash });
  }
}, 8000);

// ---------- 瀑布流 ----------

// 按卡片的实际高度算占几行（.cards 的一行是 4px），图片加载或容器变宽时重新排布，页面上的先后和排序一致
const cardSizes = new ResizeObserver((entries) => requestAnimationFrame(() => { // 等量完再改，免得边量边变
  for (const { target, borderBoxSize } of entries) target.style.gridRowEnd = `span ${Math.ceil(borderBoxSize[0].blockSize / 4)}`;
}));
const watched = new WeakSet();
function watchCards() {
  for (const li of document.querySelectorAll('.cards > li')) {
    if (watched.has(li)) continue;
    watched.add(li);
    cardSizes.observe(li, { box: 'border-box' });
  }
}

// kindSwitch 是「角色 / 场景」的切换，样子和右上角三种图的切换一样（用户定的）
const kindSwitch = (act, scene) => `<div class="switcher" role="group" aria-label="看角色还是场景">${[['', 'face', '角色'], ['1', 'place', '场景']]
  .map(([v, icon, text]) => `<button type="button" aria-pressed="${!!v === !!scene}" data-act="${act}" data-value="${v}">${ico(icon, 17)}${text}</button>`).join('')}</div>`;
const modeNow = () => (ui.filters.scene ? 'mood' : ui.mode); // 场景只有一种图
const pickedMark = `<span class="picked">${ico('check', 72)}</span>`;

// scoreMark 是鼠标停在图片上时盖的一层，写着这张图的分数。不参加评分的不盖；手机没有鼠标，点进资产页看
const scoreMark = (l, slot, f) => {
  if (!l?.rated) return '';
  const c = scoreOf(l, slot, f);
  return `<div class="score-mark">${c ? `<b>${showScore(c.score)}</b>${trialTag(c)}` : '<span>评测中</span>'}</div>`;
};

// gallery 是首页的瀑布流：每张图单独成卡，点击进入资产详情。分配时点击是勾选整项资产
function gallery({ pictures }, mode) {
  return `<ul class="cards${compact.matches ? '' : ' set'}" style="--cols:${ui.cols[colsFor(mode)]}">${pictures.map(({ a, l, file, index }) => {
    const alt = a.scene ? `${a.name} · ${l.name}${l.files[mode].length > 1 ? ` ${index + 1}` : ''}` : `${a.name} · ${l.name} · ${slotName(mode)}${l.files[mode].length > 1 ? ` ${index + 1}` : ''}`;
    const on = ui.bulk?.has(a.id);
    const body = `<div class="gallery-image ${mode}">${pic(file, alt, true)}${on ? pickedMark : ui.bulk ? '' : scoreMark(l, mode, file)}</div>`;
    return `<li data-key="${l.id}-${file.hash}">${ui.bulk
      ? `<button type="button" class="card" data-act="bulk-pick" data-id="${a.id}" aria-pressed="${!!on}" aria-label="${esc(a.name)}">${body}</button>`
      : a.scene ? `<a class="card" href="${assetLink(a, { look: l.id })}" title="${esc(alt)}">${body}</a>`
        : `<a class="card" href="${assetLink(a, { look: l.id, image: file.hash })}">${body}</a>`}</li>`;
  }).join('')}</ul>`;
}

const modeSwitch = () => `<div class="switcher" role="group" aria-label="展示图片">${MODES
  .map(([key, icon, text]) => `<button type="button" aria-pressed="${ui.mode === key}" data-act="mode" data-mode="${key}">${ico(icon, 17)}${text}</button>`).join('')}</div>`;
// otherHint：有的资产只有另一种图，不说的话像是不见了
const otherHint = (n) => {
  const other = MAIN_SLOTS.find((m) => m !== ui.mode);
  return n ? `<button type="button" class="link" data-key="other" data-act="mode" data-mode="${other}">另有 ${n} 项只有${slotName(other)}</button>` : '';
};
acts.mode = (el) => { ui.mode = el.dataset.mode; render(); };

// ---------- 列数 ----------

// 左下角的滑杆调瀑布流的列数，记在这台电脑的浏览器里。全身图细节多、要看得大一些，列数和另外两种分开调、分开记（用户定的），场景也分开。
// 窄窗口、手机上不用它，按宽度自动排
const COLS = { body: { key: 'library-cols-body', min: 2, max: 5, first: 3 }, rest: { key: 'library-cols', min: 2, max: 9, first: 5 }, scene: { key: 'library-cols-scene', min: 2, max: 9, first: 4 } };
const colsFor = (mode) => (ui.filters.scene ? 'scene' : mode === 'bodyTurn' ? 'body' : 'rest');
function savedCols() {
  return Object.fromEntries(Object.entries(COLS).map(([kind, { key, min, max, first }]) => {
    let n = 0;
    try { n = Math.round(Number(localStorage.getItem(key))); } catch { /* 读不了就用默认的 */ }
    return [kind, n >= min && n <= max ? n : first];
  }));
}
const colsSlider = () => { const { min, max } = COLS[colsFor(modeNow())]; return `<label class="cols-slider" title="调节瀑布流的列数">${ico('columns', 16)}<input type="range" min="${min}" max="${max}" step="1" aria-label="瀑布流的列数" data-input="cols"><output></output></label>`; };
inputs.cols = (el) => {
  const kind = colsFor(modeNow());
  ui.cols[kind] = Number(el.value);
  try { localStorage.setItem(COLS[kind].key, el.value); } catch { /* 存不了，这次开着时有效 */ }
  render();
};
// paintCols 每次画完以后叫，滑杆停在现在的列数上
function paintCols() {
  const slider = $('.cols-slider input');
  if (!slider) return;
  const n = ui.cols[colsFor(modeNow())];
  slider.value = n;
  slider.nextElementSibling.textContent = `${n} 列`;
}

// ---------- 首页 ----------

function libraryPage(data, images) {
  const { pictures, count } = images;
  const { project } = ui.filters;
  const filtered = hasFilters(ui.filters);
  const selected = S.projects.find((p) => p.ref === project);
  const name = project === 'none' ? '未关联项目' : data.titles.get(project), what = data.scene ? '场景' : slotName(ui.mode);
  return `<main class="library">
    <header class="library-header">
      <div class="library-title"><h1>资产仓库</h1><span aria-live="polite">${data.scene ? `${count} 个场景 · ${pictures.length} 张图` : `${count} 项资产 · ${pictures.length} 张图`}</span>${otherHint(images.only)}</div>
      ${newAssetBtn(data.scene)}
      ${data.scene ? '' : modeSwitch()}
    </header>
    ${project ? `<div class="project-scope" data-key="scope">${ico('folder', 16)}<b title="${esc(name)}">${esc(name || '项目不可用')}</b>
      ${selected?.pid ? pickBtn(selected) : ''}${btn('undo', '返回', 'data-act="leave-project" title="返回公共库，看全部资产"', 'quiet')}</div>` : ''}
    ${pictures.length ? gallery(images, modeNow()) : `<div class="empty" data-key="empty">${ico(filtered ? 'search' : data.scene ? 'image' : MODES.find(([key]) => key === ui.mode)[1], 40)}
      ${filtered ? `<h2>没有符合条件的${what}</h2>${btn('undo', '重置', 'data-act="clear-filters" title="清除全部筛选条件"')}` : `<h2>暂无${what}</h2>`}${otherHint(images.only)}</div>`}
  </main>`;
}
const newAssetBtn = (scene = false) => S.readonly ? '' : btn('upload', '上传', `data-act="${scene ? 'new-scene' : 'new-asset'}" title="上传一${scene ? '个新场景' : '项新资产'}"`, 'primary create');
acts['new-asset'] = () => newAsset();
acts['leave-project'] = () => setFilters({ project: '' });
acts['clear-filters'] = () => setFilters({ ...blankFilters, sort: ui.filters.sort, scene: ui.filters.scene });

// setFilters 改筛选条件。选的项目写在地址里，从详情返回、复制地址时都还在
function setFilters(patchOf, top = true) {
  if (patchOf.project !== undefined && !ui.route.parts.length) {
    history.replaceState(null, '', patchOf.project ? `#/?project=${encodeURIComponent(patchOf.project)}` : '#/');
  }
  Object.assign(ui.filters, patchOf);
  if (top) scrollTo(0, 0);
  render();
}

// ---------- 分配创建人和项目（在批量管理里） ----------

function assignPage(images) {
  return `<main class="library">${batchHead(ui.filters.scene ? '' : modeSwitch())}
    ${images.pictures.length ? gallery(images, modeNow()) : `<div class="empty" data-key="empty">${ico('search', 40)}<h2>没有符合条件的${ui.filters.scene ? '场景' : slotName(ui.mode)}</h2></div>`}
    ${bulkBar(images)}</main>`;
}
function bulkBar({ pictures }) {
  const all = new Set(pictures.map(({ a }) => a.id));
  const n = ui.bulk.size;
  const every = all.size > 0 && [...all].every((id) => ui.bulk.has(id));
  return `<div class="bulk-bar" data-key="bulk" role="toolbar" aria-label="批量分配">
    <span class="grow" aria-live="polite">${n ? `已选 ${n} 项资产` : '点图片选择资产'}</span>
    ${every ? btn('x', '清空', 'data-act="bulk-all" title="一项都不选"') : btn('check', '全选', `data-act="bulk-all" title="选中现在列出的 ${all.size} 项资产"${attr(!all.size, 'disabled')}`)}
    ${btn('folder', '分配项目', `data-act="bulk-project" title="把选中的资产加到项目里，原来的项目不变"${attr(!n, 'disabled')}`, 'primary')}${btn('user', '分配创建人', `data-act="bulk-owner" title="把选中的资产分配给一个人"${attr(!n, 'disabled')}`, 'primary')}
  </div>`;
}
acts['bulk-pick'] = (el) => {
  const { id } = el.dataset;
  if (!ui.bulk.delete(id)) ui.bulk.add(id);
  render();
};
acts['bulk-all'] = () => {
  const ids = [...new Set(currentImages().pictures.map(({ a }) => a.id))];
  const every = ids.every((id) => ui.bulk.has(id));
  for (const id of ids) if (every) ui.bulk.delete(id); else ui.bulk.add(id);
  render();
};
const bulkDone = () => { ui.bulk = new Set(); render(); };
acts['bulk-owner'] = () => assignOwner([...ui.bulk], bulkDone);
acts['bulk-project'] = () => assignProjects([...ui.bulk], bulkDone);

// ---------- 筛选 ----------

const SORTING = [['new', '最新上传'], ['updated', '最近更新'], ['name', '名称顺序'], ['score', '评分最高'], ['saves', '下载最多'], ['random', '随机顺序']];

function filtersPanel(tags) {
  const f = ui.filters;
  const select = (label, key, options, groups = []) => {
    const option = ([value, text]) => `<option value="${esc(value)}"${attr(f[key] === value, 'selected')}>${esc(text)}</option>`;
    return `<div class="filter-select ${key}">${key === 'sort' ? ico('sort', 17) : ''}
      <select aria-label="${label}" data-live data-input="filter" data-key-of="${key}">${options.map(option).join('')}${groups.filter(([, list]) => list.length)
  .map(([name, list]) => `<optgroup label="${name}">${list.map((p) => option([p.ref, p.name])).join('')}</optgroup>`).join('')}</select>${ico('down', 15)}</div>`;
  };
  const options = (label, key, values) => `<div class="filter-block" data-key="${key}"><span>${label}</span>
    ${choice(label, `filter-${key}`, f[key], [['', '全部'], ...values.map((v) => [v, v])])}</div>`;
  const genders = S.assets.some((a) => a.gender === '其他') ? [...GENDERS, '其他'] : GENDERS;
  const shown = tags.slice(0, ui.allTags ? tags.length : 8);
  if (f.tag && !shown.includes(f.tag)) shown.push(f.tag);
  const projects = [...S.projects].sort((x, y) => !!y.pid - !!x.pid); // 自己参加的在前
  return `<section class="filters" aria-label="资产筛选">
    <div class="search">${ico('search', 17)}
      <input type="search" id="search" placeholder="搜资产、项目、标签" aria-label="搜索" autocomplete="off" data-live data-input="search" value="${esc(f.q)}">${f.q ? '' : '<kbd>/</kbd>'}</div>
    <div class="filter-block"><span>排序依据</span>${select('排序依据', 'sort', SORTING.filter(([key]) => !f.scene || key !== 'score'))}</div>
    <div class="filter-heading">${ico('settings', 16)}筛选
      <button type="button" data-act="clear-filters"${attr(!hasFilters(f), 'disabled')}>${ico('undo', 14)}重置</button></div>
    <div class="kind-row" data-key="kind">${S.readonly ? '' : `<label class="mine-only" title="${f.scene ? '我创建的场景' : '我创建的资产，以及我上传的造型'}"><input type="checkbox" data-live data-input="mine"${attr(f.mine, 'checked')}>只看我的</label>`}
      ${kindSwitch('filter-scene', f.scene)}</div>
    ${f.scene ? options('室内外', 'gender', PLACES) : options('性别', 'gender', genders)}
    ${options('画风', 'style', STYLES)}
    ${projects.length ? `<div class="filter-block" data-key="project"><span>所属项目</span>
      ${select('项目', 'project', [['', '全部'], ['none', '未关联项目']], [['当前项目', projects.filter((p) => p.active)], ['旧项目', oldProjects()], ['其他项目', projects.filter((p) => !p.active && !p.old)]])}</div>` : ''}
    ${shown.length ? `<div class="filter-block" data-key="tags"><span class="tag-heading">风格标签
      ${tags.length > 8 ? `<button type="button" aria-expanded="${ui.allTags}" data-act="all-tags">${ui.allTags ? '收起' : '更多'}</button>` : ''}</span>
      <div class="tags pickable">${shown.map((t) => `<button type="button" title="${esc(t)}" aria-pressed="${f.tag === t}" data-act="filter-tag" data-value="${esc(t)}">${esc(t)}</button>`).join('')}</div></div>` : ''}
  </section>`;
}
inputs.search = (el) => setFilters({ q: el.value });
inputs.mine = (el) => setFilters({ mine: el.checked });
inputs.filter = (el) => setFilters({ [el.dataset.keyOf]: el.value });
// 切换时，只有一边有的条件不带过去
acts['filter-scene'] = (el) => setFilters({ scene: !!el.dataset.value, gender: '', tag: '', sort: ui.filters.sort === 'score' ? 'random' : ui.filters.sort });
acts['filter-gender'] = (el) => setFilters({ gender: el.dataset.value });
acts['filter-style'] = (el) => setFilters({ style: el.dataset.value });
acts['filter-tag'] = (el) => setFilters({ tag: ui.filters.tag === el.dataset.value ? '' : el.dataset.value });
acts['all-tags'] = () => { ui.allTags = !ui.allTags; render(); };

// 按 / 直接搜索
document.addEventListener('keydown', (e) => {
  if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey || dialogs.length || e.target.closest?.('input, textarea, select')) return;
  const input = $('#search');
  if (!input?.offsetWidth) return;
  e.preventDefault();
  input.focus();
});
