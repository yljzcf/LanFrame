'use strict';

// 批量管理（管理员）里的批量上传：选一个文件夹，里面每个子文件夹是一项资产。先给出识别结果，确认后一项一项上传。
// 换到别的页面时照常上传，回来还在。

const IMAGE_EXT = ['jpg', 'jpeg', 'png', 'webp', 'gif'];
const AUDIO_EXT = ['mp3', 'wav', 'm4a', 'aac', 'ogg', 'oga', 'flac'];
const PICS_SHOWN = 24; // 一项里先画这么多张，多的点开再看

// ---------- 识别 ----------

const extOf = (name) => (name.match(/\.([^.]+)$/)?.[1] ?? '').toLowerCase();
let batchSeq = 0;

// placeSlots 给一套造型的图片定图位：先按文件名认，单张的图位有多张时多出的放氛围图；
// 认不出的，没有头部正视图就当头部正视图，否则放氛围图。全身的有几张时先用多视图，其他的不传：放进氛围图会混进评分
function placeSlots(files) {
  const taken = new Set();
  const take = (slot) => {
    if (slot === 'mood' || taken.has(slot)) return 'mood';
    taken.add(slot);
    return slot;
  };
  const names = files.map((f) => guessSlot(f.name)), bodies = files.filter((f, i) => names[i] === 'bodyTurn'), body = bodies.find((f) => isTurn(f.name)) ?? bodies[0];
  const guessed = files.map((f, i) => (names[i] === 'bodyTurn' && f !== body ? 'skip' : names[i] && take(names[i])));
  return guessed.map((slot) => slot ?? take('headFront'));
}

// planScenes 把一个文件夹里的图认成场景：直接放在里面的，每张图一个，文件名就是场景名；放在子文件夹里的，文件夹名是场景名，
// 再往下一层的文件夹是变体，和角色的放法一样。每个变体排在最前的当封面
function planScenes(list) {
  const skipped = { hidden: 0, other: 0, loose: 0, deep: 0 }, items = [], groups = new Map();
  for (const { path, file } of [...list].sort((x, y) => byName(x.path.join('/'), y.path.join('/')))) {
    if (path.some((p) => p.startsWith('.')) || /^(thumbs\.db|desktop\.ini)$/i.test(file.name)) skipped.hidden++;
    else if (!IMAGE_EXT.includes(extOf(file.name))) skipped.other++;
    else if (path.length > 3) skipped.deep++;
    else {
      const folder = path.length > 1 ? path[0] : '', variant = path.length === 3 ? path[1].trim() : FIRST_VARIANT;
      let x = folder && groups.get(folder);
      if (!x) {
        x = { key: `b${++batchSeq}`, scene: true, name: (folder || file.name.replace(/\.[^.]*$/, '')).trim(), gender: '', style: '', tags: [], light: [], voices: [], looks: [] };
        if (folder) groups.set(folder, x);
        items.push(x);
      }
      let l = x.looks.find((k) => k.name === variant);
      if (!l) x.looks.push(l = { name: variant, pics: [] });
      l.pics.push({ key: `f${++batchSeq}`, file, kind: 'image', slot: 'mood' });
    }
  }
  return { items, skipped };
}

// seeBatch 一张张识别场景，填上室内外、画风和标签。名字用文件名，不改；用户已经选了的也不改
async function seeBatch(items) {
  if (!S?.describe) return;
  for (const x of items) {
    if (batch.items !== items) return; // 换了文件夹
    if (!x.scene || x.state || x.seen) continue;
    x.seen = 'busy';
    renderSoon();
    try {
      const got = seenScene(await describe('scene', x.looks[0].pics[0].file));
      x.gender ||= got.gender;
      x.style ||= got.style;
      if (!x.tags.length) x.tags = got.tags;
      x.light = got.light;
      x.seen = 'done';
    } catch { x.seen = 'none'; }
    renderSoon();
  }
}

// planBatch 把一个文件夹里的文件认成资产。list 是 { path, file }，path 从选中的文件夹里面算起，比如 ['林晚', '红裙', '头部.png']。
// 返回认出来的资产，和各种原因跳过的个数
function planBatch(list) {
  const skipped = { hidden: 0, other: 0, loose: 0, deep: 0 };
  const found = new Map();
  const sorted = [...list].sort((x, y) => byName(x.path.join('/'), y.path.join('/')));
  for (const { path, file } of sorted) {
    const ext = extOf(file.name), image = IMAGE_EXT.includes(ext);
    if (path.some((p) => p.startsWith('.')) || /^(thumbs\.db|desktop\.ini)$/i.test(file.name)) skipped.hidden++;
    else if (!image && !AUDIO_EXT.includes(ext)) skipped.other++;
    else if (path.length < 2) skipped.loose++;
    else if (path.length > 3) skipped.deep++;
    else {
      const [folder] = path;
      if (!found.has(folder)) found.set(folder, { looks: new Map(), voices: [] });
      const x = found.get(folder);
      if (!image) { x.voices.push(file); continue; }
      const look = path.length === 3 ? path[1] : FIRST_LOOK;
      if (!x.looks.has(look)) x.looks.set(look, []);
      x.looks.get(look).push(file);
    }
  }
  const items = [...found].map(([name, x]) => {
    // 直接放在里面的是第一套
    const looks = [...x.looks].sort(([a], [b]) => (b === FIRST_LOOK) - (a === FIRST_LOOK) || byName(a, b)).map(([look, files]) => {
      const slots = placeSlots(files);
      const pics = files.map((file, i) => ({ key: `f${++batchSeq}`, file, kind: 'image', slot: slots[i], spare: slots[i] === 'skip' }));
      const order = (p) => SLOTS.findIndex((s) => s.key === p.slot);
      return { name: look, pics: pics.sort((a, b) => order(a) - order(b)) };
    });
    return { key: `b${++batchSeq}`, name: name.trim(), gender: '', style: '', looks, voices: x.voices.map((file) => ({ key: `f${++batchSeq}`, file, kind: 'audio' })) };
  });
  return { items, skipped };
}

const NAME_TAKEN = '资产名已被使用';
const sizeOfText = (s) => [...s.trim()].length;
const usedPics = (l) => l.pics.filter((p) => p.slot !== 'skip');
// checkItem 找出一项的问题。block 是传不了的，改好才能传；warn 是能传但多半不该传的。
// taken 是名字在资产库里有人用，times 是这批里每个名字出现了几次
function checkItem(x, taken, times) {
  const block = [], warn = [];
  const name = x.name.trim();
  const what = x.scene ? '场景名' : '资产名';
  if (!name) block.push(`没有${what}`);
  else if (sizeOfText(name) > MAX_ASSET_NAME) block.push(`${what}最多 ${MAX_ASSET_NAME} 个字，现在 ${sizeOfText(name)} 个`);
  if (!x.looks.some((l) => usedPics(l).length)) block.push('没有图片');
  for (const l of x.looks) {
    const pics = usedPics(l);
    const at = x.looks.length > 1 ? `${x.scene ? '变体' : '造型'}「${l.name}」` : '';
    for (const p of l.pics) if (p.spare && p.slot === 'skip') warn.push(`${at}「${p.file.name}」先不传，全身图只放一张`);
    if (!pics.length) continue; // 整套都不传
    if (!l.name.trim()) block.push(`有${x.scene ? '变体' : '造型'}没有名字`);
    if (sizeOfText(l.name) > MAX_LOOK_NAME) block.push(`${at}名字最多 ${MAX_LOOK_NAME} 个字`);
    if (!pics.some((p) => MAIN_SLOTS.includes(p.slot))) block.push(`${at}缺头部正视图和氛围图`);
    for (const p of pics) { const m = misfit(p.slot, p.sight); if (m) warn.push(`「${p.file.name}」${m.text}`); }
    if (pics.length > MAX_IMAGES) block.push(`${at}有 ${pics.length} 张图，最多 ${MAX_IMAGES} 张`);
  }
  if (x.voices.length > MAX_VOICES) block.push(`有 ${x.voices.length} 段音频，最多 ${MAX_VOICES} 段`);
  for (const { file } of [...x.looks.flatMap(usedPics), ...x.voices]) {
    if (!file.size) block.push(`「${file.name}」是空的`);
    if (file.size > MAX_FILE_MB << 20) block.push(`「${file.name}」超过 ${MAX_FILE_MB} MB`);
  }
  if (taken) block.push(x.scene ? '已经有这个场景了，要加变体请到它的页面里新增' : NAME_TAKEN);
  if (times.get(nameKey(name)) > 1) block.push('这批里有重名的');
  return { block, warn };
}

// moveSlot 改一张图的图位。单张的图位已经有别的图时，两张对换
function moveSlot(look, key, slot) {
  const pic = look.pics.find((p) => p.key === key);
  const other = slot !== 'mood' && slot !== 'skip' && look.pics.find((p) => p !== pic && p.slot === slot);
  if (other) other.slot = pic.slot;
  pic.slot = slot;
}

// ---------- 选文件夹 ----------

const batch = { kind: '', items: [], skipped: null, owner: '', projects: [], show: '', reading: false, stop: null, error: '', total: 0, sent: 0 };

function takeBatch(list) {
  releasePics(batch.items);
  Object.assign(batch, (batch.kind ? planScenes : planBatch)(list), { show: '', reading: false, error: '' });
  sightBatch(batch.items);
  seeBatch(batch.items);
  if (!batch.items.length) {
    batch.error = batch.kind ? '没有找到图片。' : batch.skipped.loose ? '选中的文件夹里直接放着文件，没有子文件夹。请选上一层：里面每个子文件夹是一项资产。' : '没有找到资产。选中的文件夹里，每个子文件夹是一项资产，图片放在里面。';
  }
  render();
}
// sightBatch 一张张认，认出不像的列进「有问题」
async function sightBatch(items) {
  for (const x of items) {
    if (x.scene) return;
    for (const p of x.looks.flatMap((l) => l.pics)) {
      if (batch.items !== items) return; // 换了文件夹
      if (!CHECKED.includes(p.slot)) continue;
      p.sight = await sightOf(p.file);
      if (misfit(p.slot, p.sight)) batchChanged();
    }
  }
}
drops.batch = (files) => takeBatch(files.map((file) => ({ file, path: file.webkitRelativePath.split('/').slice(1) })));

// dropFolders 读拖进来的文件夹。拖一个的当作选中的文件夹；一次拖几个的，每个是一项资产
async function dropFolders(zone, data) {
  const entries = [...data.items].map((x) => x.webkitGetAsEntry?.()).filter(Boolean); // 要在松手的这一刻拿，晚了就空了
  const list = [];
  const read = async (entry, path) => {
    if (entry.isFile) {
      list.push({ path, file: await new Promise((ok, no) => { entry.file(ok, no); }) });
      return;
    }
    const reader = entry.createReader();
    for (;;) {
      const some = await new Promise((ok, no) => { reader.readEntries(ok, no); }); // 一次最多给 100 个
      if (!some.length) return;
      for (const x of some) await read(x, [...path, x.name]);
    }
  };
  batch.reading = true;
  render();
  try {
    const alone = entries.length === 1;
    for (const x of entries) await read(x, alone ? [] : [x.name]);
    if (alone && entries[0].isFile) list.length = 0;
    takeBatch(list);
  } catch {
    Object.assign(batch, { reading: false, error: '有文件读不出来，请用「选择」再试一次' });
    render();
  }
}

// ---------- 页面 ----------

const batchChecks = new Map(); // 每项的问题，每次画之前重算
function checkBatch() {
  const times = new Map();
  for (const x of batch.items) times.set(nameKey(x.name), (times.get(nameKey(x.name)) ?? 0) + 1);
  batchChecks.clear();
  for (const x of batch.items) batchChecks.set(x.key, x.state === 'done' ? { block: [], warn: [] } : checkItem(x, x.scene ? !!sceneNamed(x.name) : namedOf(x).problem(), times));
}
// namedOf 管一项的资产名：骰子、重名时请对方让出来，见 lib-names.js。已经建好、造型还没传完的，不算和自己重名
function namedOf(x) {
  x.named ??= nameField({ self: () => x.id ?? '', gender: () => x.gender, except: () => batch.items.filter((i) => i !== x).map((i) => i.name), paint: () => { x.name = x.named.name; batchChanged(); }, when: '上传' });
  x.named.name = x.name;
  return x.named;
}
Object.assign(acts, nameActs((el) => namedOf(batchRowItem(el)), (el) => $('input[data-key-of=name]', el.closest('.batch-row'))));
const batchRowItem = (el) => batch.items.find((x) => x.key === el.closest('.batch-row').getAttribute('data-key'));
const problemsOf = (x) => { const c = batchChecks.get(x.key); return [...c.block, ...c.warn]; };
// willUpload：有问题的默认不传，用户自己勾上、勾掉的听他的，传不了的勾不上
function willUpload(x) {
  const { block, warn } = batchChecks.get(x.key);
  return x.state !== 'done' && !block.length && (x.on ?? !warn.length);
}
const itemFiles = (x) => [...x.looks.flatMap(usedPics), ...x.voices];
const bytesOf = (list) => list.reduce((n, p) => n + p.file.size, 0);

const batchShown = () => batch.items.filter((x) => ({ bad: x.state !== 'done' && problemsOf(x).length > 0, fail: x.state === 'fail' }[batch.show] ?? true));

// batchHead 是批量管理的两样共用的标题栏，right 是各自的按钮
const batchHead = (right) => `<header class="library-header batch-head-bar" data-key="head"><h1>批量管理</h1>
  ${choice('批量管理', 'batch-tab', ui.batchTab, [['upload', '上传'], ['assign', '分配'], ['check', '检查'], ['old', '旧项目']])}<span class="grow"></span>${right}</header>`;
acts['batch-tab'] = (el) => { ui.batchTab = el.dataset.value; scrollTo(0, 0); render(); if (ui.batchTab === 'check') loadCheck(); };

function batchPage() {
  checkBatch();
  const { items, skipped, stop } = batch;
  const zone = `<div class="drop batch-zone" data-drop="batch" data-folder data-arg=""><button type="button" class="hit" data-act="choose" aria-label="选择文件夹"${attr(stop || batch.reading, 'disabled')}>
    ${ico('folder', 34)}<span>${batch.reading ? '正在读取文件夹…' : '<b>点击选择文件夹</b> 或拖进来'}</span></button><input type="file" webkitdirectory multiple hidden></div>`;
  const head = batchHead(items.length ? btn('x', '清空', `data-act="batch-clear" title="清空这张表，重新选文件夹"${attr(stop, 'disabled')}`) : '');
  if (!items.length) {
    return `<main class="page narrow" data-key="batch-empty">${head}
      <div class="row" data-key="kind">${kindSwitch('batch-kind', batch.kind)}</div>
      ${batch.error ? `<p class="error" role="alert">${esc(batch.error)}</p>` : ''}${zone}
      ${batch.kind ? `<div class="batch-help dim"><p>选中的文件夹里，每张图是一个场景，文件名就是场景名。同一个场景有几张图的，放进一个子文件夹，文件夹名就是场景名：</p>
        <pre>选中的文件夹
├── 医院走廊.png
├── 码头.jpg
└── 天台
    ├── 白天            再下一层，每个文件夹是一个变体
    │   ├── 1.png       排在最前的当封面
    │   └── 2.png
    └── 夜晚
        └── 1.png</pre><p>室内外、画风和标签会自动识别。识别完先给你看结果，确认后才上传。</p></div>` : `<div class="batch-help dim"><p>选中的文件夹里，每个子文件夹是一项资产，文件夹名就是资产名：</p>
        <pre>选中的文件夹
├── 林晚
│   ├── 头部正视图.png      直接放在里面的是「日常」
│   ├── 氛围图.png
│   ├── 声线.mp3            音频放进声线试听
│   └── 红色礼服            再下一层，每个文件夹是一套造型
│       └── 氛围图.png
└── 沈墨
    └── ……</pre><p>图片按文件名归到图位，选好以后可以逐张改。识别完先给你看结果，确认后才上传。</p></div>`}</main>`;
  }
  const many = (n, text) => (n ? [`${text} ${n} 个`] : []);
  const skips = [...many(skipped.hidden, '隐藏文件'), ...many(skipped.other, '其他类型'), ...many(skipped.loose, '没放在子文件夹里的'), ...many(skipped.deep, '放得太深的')];
  const count = (f) => items.filter(f).length;
  const bad = count((x) => x.state !== 'done' && problemsOf(x).length), fail = count((x) => x.state === 'fail'), done = count((x) => x.state === 'done');
  const scene = !!items[0].scene, trait = scene ? '室内外' : '性别';
  const go = items.filter(willUpload), left = go.filter((x) => !x.gender || !x.style).length;
  const all = (label, key, options) => choice(label, `batch-all-${key}`, items.every((x) => x[key] === items[0][key]) ? items[0][key] : '', options.map((v) => [v, v]));
  const percent = batch.total ? Math.min(100, Math.round((100 * batch.sent) / batch.total)) : 0;
  return `<main class="page batch" data-key="batch">${head}
    <p class="dim">识别出 ${items.length} ${scene ? '个场景' : '项资产'}、${items.reduce((n, x) => n + x.looks.reduce((m, l) => m + l.pics.length, 0), 0)} 张图${scene ? '' : `、${items.reduce((n, x) => n + x.voices.length, 0)} 段音频`}。${skips.length ? `跳过了${skips.join('、')}。` : ''}</p>
    <section class="invite batch-set"><div class="row"><span>全部设为</span>${all(`全部的${trait}`, 'gender', scene ? PLACES : GENDERS)}${all('全部的画风', 'style', STYLES)}<span class="grow"></span>
      <span>所属项目</span><div class="batch-projects">${projectPicker(batch.projects, !!stop)}</div>
      <span>创建人：${batch.owner ? esc(who(batch.owner, '')) : `${esc(S.me.name)}（我）`}</span>${btn('user', '选择', `data-act="batch-owner" title="这一批的创建人"${attr(stop, 'disabled')}`)}</div></section>
    ${choice('显示', 'batch-show', batch.show, [['', `全部 ${items.length}`], ['bad', `有问题 ${bad}`], ...(fail ? [['fail', `没成功 ${fail}`]] : [])])}
    <ul class="batch-list" data-own data-key="list"></ul>
    <div class="bulk-bar" data-key="bar">${stop ? `<progress max="100" value="${percent}"></progress>` : ''}
      <span class="grow" role="status">${batch.error ? `<span class="error">${esc(batch.error)}</span>` : stop ? `正在上传第 ${batch.at} / ${batch.count} 项，${percent}%`
    : `${done ? `已传好 ${done} 项。` : ''}${go.length ? `要上传 ${go.length} 项，共 ${mb(bytesOf(go.flatMap(itemFiles)))}${left ? `；还有 ${left} 项没选${trait}或画风` : ''}` : done === items.length ? '' : '没有勾选要上传的'}`}</span>
      ${stop ? btn('x', '停止', 'data-act="batch-stop" title="停下来，传好的留着，之后可以接着传"') : btn(fail ? 'retry' : 'upload', fail ? '重试' : '上传', `data-act="batch-go" title="上传勾选的资产"${attr(!go.length, 'disabled')}`, 'primary')}</div></main>`;
}

function batchRow(x) {
  const { block, warn } = batchChecks.get(x.key);
  const said = [...new Set([...block, ...warn])].filter((t) => t !== NAME_TAKEN); // 重名的提示在 note 里
  const lock = attr(batch.stop || x.state === 'done', 'disabled');
  if (x.state === 'done') return `<div class="batch-head"><span class="ok">${ico('check', 16)}</span><a class="grow" href="${S.byId.has(x.id) ? assetLink(S.byId.get(x.id)) : `#/c/${x.id}`}">${esc(x.name)}</a><span class="dim">已上传</span></div>`;
  const select = (key, options) => `<select data-live data-input="batch-set" data-item="${x.key}" data-key-of="${key}" aria-label="${options[0]}"${lock}>${options.map((o, i) => `<option value="${i ? o : ''}"${attr(x[key] === (i ? o : ''), 'selected')}>${o}</option>`).join('')}</select>`;
  const status = x.state === 'busy' ? `上传中 ${Math.min(100, Math.round((100 * (x.sent ?? 0)) / (bytesOf(itemFiles(x)) || 1)))}%` : x.scene ? `${x.looks.length > 1 ? `${x.looks.length} 个变体` : ''} ${{ busy: '正在识别…', none: '没认出来，请手动填' }[x.seen] ?? ''}` : `${x.looks.length} 套造型${x.voices.length ? `，${x.voices.length} 段音频` : ''}`;
  let room = x.more ? Infinity : PICS_SHOWN;
  const total = x.looks.reduce((n, l) => n + l.pics.length, 0);
  return `<div class="batch-head"><input type="checkbox" data-live data-input="batch-on" data-item="${x.key}" aria-label="上传这一项"${attr(willUpload(x), 'checked')}${attr(batch.stop || block.length, 'disabled')}>
      <div class="with-dice"><input type="text" data-live data-input="batch-set" data-item="${x.key}" data-key-of="name" value="${esc(x.name)}" aria-label="${x.scene ? '场景名' : '资产名'}" placeholder="${x.scene ? '场景名' : '资产名'}"${lock}>${x.scene ? '' : diceBtn(lock)}</div>
      ${select('gender', x.scene ? ['室内外', ...PLACES] : ['性别', ...GENDERS])}${select('style', ['画风', ...STYLES])}<span class="grow dim" role="status">${status}</span></div>
    ${x.error ? `<p class="error">没有传成功：${esc(x.error)}</p>` : ''}
    ${x.scene ? `<input type="text" class="batch-tags" data-live data-input="batch-tags" data-item="${x.key}" value="${esc(x.tags.join('、'))}" aria-label="标签" placeholder="标签，用逗号隔开"${lock}>` : namedOf(x).note()}
    ${said.length ? `<p class="error">${esc(said.join('；'))}${block.length ? '' : '。确定要传的话，勾上前面的框'}</p>` : ''}
    ${x.looks.map((l, i) => {
    const pics = l.pics.slice(0, Math.max(0, room));
    room -= pics.length;
    return pics.length ? `<div class="batch-look${x.scene && x.looks.length < 2 ? ' scene' : ''}" data-key="${i}">${x.scene && x.looks.length < 2 ? '' : `<input type="text" data-live data-input="batch-look" data-item="${x.key}" data-look="${i}" value="${esc(l.name)}" aria-label="${x.scene ? '变体名' : '造型名'}"${lock}>`}
      <div class="batch-pics">${pics.map((p) => `<figure data-key="${p.key}" class="${p.slot === 'skip' ? 'off' : ''}" title="${esc(p.file.name)}"><img src="${picUrl(p)}" alt="${esc(p.file.name)}" loading="lazy" decoding="async">
        ${x.scene ? '' : `<select data-live data-input="batch-slot" data-item="${x.key}" data-look="${i}" data-file="${p.key}" aria-label="${esc(p.file.name)} 的图位"${lock}>${[...OPEN_SLOTS, { key: 'skip', name: '不传' }].map((s) => `<option value="${s.key}"${attr(p.slot === s.key, 'selected')}>${s.name}</option>`).join('')}</select>`}</figure>`).join('')}</div></div>` : '';
  }).join('')}
    ${!x.more && total > PICS_SHOWN ? `<div class="row"><span class="dim">还有 ${total - PICS_SHOWN} 张图</span>${btn('down', '更多', `data-act="batch-more" data-item="${x.key}"`, 'quiet')}</div>` : ''}`;
}

// 预览图用到时才生成地址，那一行离开屏幕就放掉
const picUrl = (p) => (p.url ??= URL.createObjectURL(p.file));
function releasePics(items) {
  for (const p of items.flatMap((x) => x.looks.flatMap((l) => l.pics))) {
    if (p.url) URL.revokeObjectURL(p.url);
    p.url = undefined;
  }
}

// 几百项时不能一次全画：每项先放一个空行，快滚到时才画里面的，滚远了就清空，留住高度
const rowsNear = new WeakSet();
const rowSeen = new IntersectionObserver((entries) => {
  for (const { target: li, isIntersecting } of entries) {
    if (isIntersecting) { rowsNear.add(li); paintRow(li); continue; }
    if (!rowsNear.has(li) || li.contains(document.activeElement)) continue;
    rowsNear.delete(li);
    li.style.minHeight = `${li.offsetHeight}px`;
    li.replaceChildren();
    painted.delete(li);
    const x = batch.items.find((i) => i.key === li.dataset.key);
    if (x) releasePics([x]);
  }
}, { rootMargin: '800px' });
const rowsWatched = new WeakSet();
function paintRow(li) {
  const x = batch.items.find((i) => i.key === li.getAttribute('data-key'));
  if (!x || !batchChecks.has(x.key)) return;
  patch(li, batchRow(x));
  li.style.minHeight = '';
}
// paintBatch 每次画完页面后叫，画表格里看得到的行
function paintBatch() {
  const list = $('.batch-list');
  if (!list) return;
  patch(list, batchShown().map((x) => `<li data-own data-key="${x.key}" class="batch-row ${x.state === 'done' ? 'done' : x.state === 'fail' || problemsOf(x).length ? 'bad' : ''}${x.state !== 'done' && !willUpload(x) ? ' off' : ''}"></li>`).join(''));
  for (const li of list.children) {
    if (!rowsWatched.has(li)) {
      rowsWatched.add(li);
      li.style.minHeight = '150px';
      rowSeen.observe(li);
    } else if (rowsNear.has(li)) paintRow(li);
  }
}

const batchChanged = () => { batch.error = ''; render(); };
const batchItem = (el) => batch.items.find((x) => x.key === el.dataset.item);
Object.assign(inputs, {
  'batch-on'(el) { batchItem(el).on = el.checked; batchChanged(); },
  'batch-set'(el) {
    const x = batchItem(el);
    if (el.dataset.keyOf === 'name' && !x.scene) { namedOf(x).typed(el.value); return; }
    x[el.dataset.keyOf] = el.value;
    batchChanged();
  },
  'batch-tags'(el) { batchItem(el).tags = partTags(el.value); },
  'batch-look'(el) { batchItem(el).looks[el.dataset.look].name = el.value; batchChanged(); },
  'batch-slot'(el) { moveSlot(batchItem(el).looks[el.dataset.look], el.dataset.file, el.value); batchChanged(); },
});
inputs.project = (el) => { batch.projects = toggle(batch.projects, el.value, el.checked); render(); };
const setAll = (key) => (el) => {
  if (batch.stop) return;
  for (const x of batch.items) if (x.state !== 'done') x[key] = el.dataset.value;
  batchChanged();
};
Object.assign(acts, {
  'batch-all-gender': setAll('gender'),
  'batch-all-style': setAll('style'),
  'batch-kind'(el) { batch.kind = el.dataset.value; batch.error = ''; render(); },
  'batch-show'(el) { batch.show = el.dataset.value; render(); },
  'batch-more'(el) { batchItem(el).more = true; render(); },
  'batch-owner'() {
    pickPerson({ title: '这一批的创建人', note: '创建人能改这些资产，他的电脑会自动存一份。', action: '选择', current: batch.owner || S.me.id,
      done(id) { batch.owner = id === S.me.id ? '' : id; render(); } });
  },
  'batch-clear'() {
    const clear = () => { releasePics(batch.items); Object.assign(batch, { items: [], skipped: null, error: '', show: '' }); render(); };
    if (batch.items.every((x) => x.state === 'done')) clear();
    else confirmDo({ title: '清空这张表？', icon: 'x', action: '清空', danger: true, body: '<p>识别结果和改过的内容都会清空，已经传好的资产不受影响。</p>', run: clear });
  },
  'batch-stop': () => batch.stop?.abort(),
  'batch-go': () => runBatch(),
});

// ---------- 上传 ----------

async function uploadItem(x, signal, progress) {
  const looks = x.looks.filter((l) => usedPics(l).length);
  await stageAll(itemFiles(x), progress, signal);
  const body = (l) => ({ name: l.name, tags: [], files: Object.fromEntries(SLOTS.map(({ key }) => [key, uniqueFiles(l.pics.filter((p) => p.slot === key).map((p) => p.done))])) });
  if (!x.id) {
    const { own, all } = x.scene ? partTags(x.tags, x.light) : { own: [], all: x.tags ?? [] };
    const made = await post('/api/library/assets', { ...(x.scene ? { scene: true, name: x.name } : namedOf(x).body()), gender: x.gender, style: x.style, tags: all, voices: uniqueFiles(x.voices.map((v) => v.done)), look: { ...body(looks[0]), tags: own }, projects: batch.projects, owner: batch.owner });
    x.id = made.id;
    looks[0].id = made.look;
  }
  for (const l of looks) if (!l.id) l.id = (await post('/api/library/looks', { ...body(l), asset: x.id, owner: batch.owner })).id;
}

async function runBatch() {
  checkBatch();
  const list = batch.items.filter(willUpload);
  batch.error = '';
  const lack = list.find((x) => !x.gender || !x.style);
  if (lack) {
    batch.error = `「${lack.name}」还没选${lack.scene ? '室内外' : '性别'}或画风，可以在上面一次设好全部`;
    render();
    return;
  }
  const stop = new AbortController();
  Object.assign(batch, { stop, total: bytesOf(list.flatMap(itemFiles)), sent: 0, at: 0, count: list.length });
  let before = 0, good = 0;
  for (const x of list) {
    if (stop.signal.aborted) break;
    batch.at++;
    Object.assign(x, { state: 'busy', error: '', sent: 0 });
    render();
    try {
      await uploadItem(x, stop.signal, (n) => { x.sent = n; batch.sent = before + n; renderSoon(); });
      x.state = 'done';
      releasePics([x]);
      good++;
    } catch (e) {
      const text = e.message;
      if (stop.signal.aborted) x.state = '';
      else Object.assign(x, { state: 'fail', error: text });
      if (text.includes('失效')) for (const p of itemFiles(x)) p.done = null; // 程序重启过，传上去的不认得了，下次重传
      if (text === OFFLINE || text.startsWith('上传中断')) {
        batch.error = '连不上程序，已经停下。程序打开后点「重试」接着传';
        break;
      }
    }
    before += bytesOf(itemFiles(x));
    batch.sent = before;
  }
  batch.stop = null;
  await refresh();
  render();
  const failed = list.filter((x) => x.state === 'fail').length;
  toast(`传好了 ${good} 项${failed ? `，${failed} 项没有成功，原因写在表里` : ''}`, failed > 0);
}
addEventListener('beforeunload', (e) => { if (batch.stop) e.preventDefault(); });
