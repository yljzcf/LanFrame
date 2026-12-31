'use strict';

// 资产库的规则：筛选、排序、哪张图显示在哪、能不能删。只算结果，不碰网页，测试见 lib.test.cjs。
// 资料的样子见 app/library_api.go 的 libraryView。

const SLOTS = [
  { key: 'headFront', name: '头部正视图', wide: false },
  { key: 'headTurn', name: '头部多视图', wide: true },
  { key: 'bodyFront', name: '全身正视图', wide: false, old: true }, // 去掉了（用户定的）：以前放的、旧版本传来的照常显示，不再让人放新的
  { key: 'bodyTurn', name: '全身图', wide: true }, // 一张正面的、几个角度的都放这里
  { key: 'mood', name: '氛围图', wide: true },
];
const OPEN_SLOTS = SLOTS.filter((s) => !s.old); // 能放图的图位
const slotIcon = (key) => (key === 'mood' ? 'image' : key.startsWith('body') ? 'body' : 'face');
const slotName = (key) => SLOTS.find((s) => s.key === key).name;
const MAIN_SLOTS = ['headFront', 'mood']; // 这两个有一张就行
const MODES = [['mood', 'image', '氛围图'], ['headFront', 'face', '头部图'], ['bodyTurn', 'body', '全身图']]; // 瀑布流能看的几种，也是参加评分的几种
const GENDERS = ['男', '女', '非人'];     // “其他”只有以前的资料里有，不再让人选
const PLACES = ['室内', '室外'];           // 场景的，和性别放在同一栏（gender）
const STYLES = ['写实', '非写实'];
const MAX_VOICES = 10, MAX_IMAGES = 200, MAX_FILE_MB = 200;
const MAX_ASSET_NAME = 60, MAX_LOOK_NAME = 80;
const IMAGE_ACCEPT = 'image/jpeg,image/png,image/webp,image/gif';
const AUDIO_ACCEPT = 'audio/*,.mp3,.wav,.m4a,.aac,.ogg,.flac';
const MIN_LOOK_IMAGES = '每套造型至少保留一张头部正视图或氛围图';

const splitTags = (s = '') => [...new Set(s.split(/[,，、;；\n]/).map((t) => t.trim()).filter(Boolean))];

// guessSlot 按文件名猜图位，例如“林晚_头部多视图.png”，也认程序自己存的“林晚_日常_HEAD3.png”
const isTurn = (name) => /[三多]视|turn|3view|(head|body)3(?!\d)/i.test(name);
function guessSlot(fileName) {
  const n = fileName.toLowerCase();
  if (/氛围|mood|场景/.test(n)) return 'mood';
  if (/头|脸|面部|head|face/.test(n)) return isTurn(n) ? 'headTurn' : 'headFront';
  if (/全身|身体|body|full/.test(n)) return 'bodyTurn';
  return null;
}

// uniqueFiles 去掉重复选的同一个文件
const uniqueFiles = (list) => list.filter((f, i) => list.findIndex((x) => x.hash === f.hash) === i);

// clearRule 决定一个图位的图能不能直接移除：free 可以，confirm 先问一句，blocked 是最后一张主图，不行
function clearRule(files, slot) {
  if (!MAIN_SLOTS.includes(slot)) return 'free';
  if (files.headFront.length + files.mood.length <= 1) return 'blocked';
  return slot === 'headFront' || files.mood.length === 1 ? 'confirm' : 'free';
}

// moved 是把一张图从 from 挪到 to 以后这套造型的图。氛围图是添加；别的图位只有一张，那边已经有的换过来
function moved(files, from, to, hash = files[from][0]?.hash) {
  const f = files[from].find((x) => x.hash === hash), back = to === 'mood' ? null : files[to][0];
  return { ...files, [from]: files[from].flatMap((x) => (x !== f ? [x] : back ? [back] : [])), [to]: to === 'mood' ? uniqueFiles([...files.mood, f]) : [f] };
}
// movedAcross 是把一张图从一套造型的 from 挪到另一套的 to 以后，两套的图：[原来那套, 另一套]。规则和同一套里挪一样
function movedAcross(files, from, hash, other, to) {
  const f = files[from].find((x) => x.hash === hash), back = to === 'mood' ? null : other[to][0];
  return [{ ...files, [from]: uniqueFiles(files[from].flatMap((x) => (x !== f ? [x] : back ? [back] : []))) }, { ...other, [to]: to === 'mood' ? uniqueFiles([...other.mood, f]) : [f] }];
}
// moveChoices 列出一张图能挪去的图位：{ key, name, note, why }，why 是现在不能挪的原因。other 是另一套造型的图，挪到同一套里时不给
function moveChoices(files, from, hash, other) {
  const old = SLOTS.find((s) => s.key === from).old, there = other ?? files;
  return OPEN_SLOTS.filter((s) => other || s.key !== from).map(({ key, name }) => {
    const swap = key !== 'mood' && there[key].length > 0, next = other ? movedAcross(files, from, hash, other, key)[0] : moved(files, from, key, hash);
    const why = there[key].some((x) => x.hash === hash) ? '那里已经有这张图了' : swap && old ? '已经有图了，先移除那张'
      : !MAIN_SLOTS.some((s) => next[s].length) ? `${other ? '原来那套' : '这套造型'}只有这一张主图，先补一张` : '';
    return { key, name, note: why || (key === 'mood' ? '添加' : swap ? '和那张对调' : '空着'), why };
  });
}

// 资产页的链接用四位编码，不分大小写。以前发出去的长编号也认
const assetLink = (a, query) => `#/c/${a.code}${query ? `?${esc(new URLSearchParams(query))}` : ''}`;
const findAsset = (S, key = '') => S.byId.get(key) ?? S.byCode.get(key.toUpperCase());

const blankFilters = { q: '', gender: '', style: '', project: '', tag: '', sort: 'random', mine: false, scene: false }; // 默认随机，每次打开都先看到不一样的（用户定的）
const hasFilters = (f) => !!(f.q || f.gender || f.style || f.project || f.tag || f.mine);
const byName = (a, b) => a.localeCompare(b, 'zh', { numeric: true });

// catalog 按筛选条件列出资产和造型。mode 是正在看哪种图，只列有这种图的造型
const FIRST_LOOK = '日常'; // 第一套造型没起名时叫什么，和程序里的 firstLook 一样

function catalog(lib, f, mode) {
  // 「只看我的」：自己创建的资产看全部造型，别人的资产只看自己上传的造型
  const own = (id) => !f.mine || id === lib.me.id;
  const titles = new Map(lib.projects.map((p) => [p.ref, p.name]));
  const kind = lib.assets.filter((a) => !!a.scene === !!f.scene); // 角色和场景分开看
  const assets = new Map(kind.map((a) => [a.id, a]));
  const looks = lib.looks.filter((l) => assets.has(l.asset) && l.files[mode].length);
  const words = f.q.toLowerCase().split(/\s+/).filter(Boolean);
  const assetOk = (a) => (!f.gender || a.gender === f.gender) && (!f.style || a.style === f.style)
    && (!f.project || (f.project === 'none' ? !a.projects.length : a.projects.includes(f.project)));
  const matches = (a, l) => {
    if (!words.length) return true;
    const text = [a.name, ...a.projects.map((ref) => titles.get(ref)), a.gender, a.ownerName, l.promptZh ?? '', ...a.tags, l.name, l.ownerName, ...l.tags].join(' ').toLowerCase();
    return words.every((word) => text.includes(word) || word === a.style);
  };
  const rank = (l) => ({ saves: assets.get(l.asset).saves, updated: l.updated }[f.sort] ?? l.created);
  const shown = looks.filter((l) => {
    const a = assets.get(l.asset);
    return assetOk(a) && (!f.tag || l.tags.includes(f.tag) || a.tags.includes(f.tag)) && (own(a.owner) || own(l.owner)) && matches(a, l);
  });
  // 按名称时先排资产，同一项资产的造型排在一起
  shown.sort(f.sort === 'name'
    ? (x, y) => byName(assets.get(x.asset).name, assets.get(y.asset).name) || (x.asset === y.asset ? byName(x.name, y.name) : x.asset < y.asset ? -1 : 1)
    : (x, y) => rank(y) - rank(x));
  const withPictures = new Set(looks.map((l) => l.asset));
  const count = new Map();
  for (const t of [...kind.filter((a) => withPictures.has(a.id)), ...looks].flatMap((x) => x.tags)) count.set(t, (count.get(t) ?? 0) + 1);
  return { scene: !!f.scene, assets, looks: shown, titles, tags: [...count].sort((x, y) => y[1] - x[1]).map(([t]) => t) };
}

// scatter 给一张图一个打乱用的数，同一个 seed 每次都一样：资料更新、看完详情返回时，顺序不会变
function scatter(seed, text) {
  let h = seed >>> 0;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
  h = Math.imul(h ^ (h >>> 15), 0x85ebca6b);
  return (h ^ (h >>> 13)) >>> 0;
}

// scoreOf 是一套造型里一张图的全库分 { score, status }，还没上榜是空的
const scoreOf = (l, slot, f) => l.scores?.[`${slot}/${f.hash}`];

// galleryImages 把造型摊成一张张图，每张图单独成卡。sort 是 random 时按 seed 打乱，是 score 时按每张图自己的分数排，其他照造型的顺序。
// 沿用头部的造型和原造型是同一张图，只在这项资产最早的那套下显示一次；别的资产碰巧用了同样的图，各显示各的
function galleryImages(data, mode, sort = '', seed = 0) {
  const first = new Map();
  const keyOfPicture = (l, f) => `${l.asset}/${f.hash}`;
  for (const l of data.looks) {
    for (const f of l.files[mode]) {
      const old = first.get(keyOfPicture(l, f));
      if (!old || l.created < old.created) first.set(keyOfPicture(l, f), l);
    }
  }
  const pictures = data.looks.flatMap((l) => l.files[mode].map((file, index) => ({ file, index, l, a: data.assets.get(l.asset) })))
    .filter(({ file, index, l }) => first.get(keyOfPicture(l, file)) === l && l.files[mode].findIndex((x) => x.hash === file.hash) === index);
  if (sort === 'score') {
    const at = new Map(pictures.map((p) => [p, scoreOf(p.l, mode, p.file)?.score ?? -1]));
    pictures.sort((x, y) => at.get(y) - at.get(x)); // 还没上榜的在最后，先后不变
  } else if (sort === 'random') {
    const at = new Map(pictures.map((p) => [p, scatter(seed, p.a.id + p.file.hash)]));
    pictures.sort((x, y) => at.get(x) - at.get(y));
  }
  return { pictures, count: new Set(pictures.map(({ a }) => a.id)).size };
}

// onlyOther 数一数有几项资产只有另一种主图，现在这种图里看不到。mode 是现在看的。全身图本来就不是都有，不数
function onlyOther(S, filters, mode) {
  if (filters.scene || !MAIN_SLOTS.includes(mode)) return 0;
  const ids = (m) => new Set(galleryImages(catalog(S, filters, m), m).pictures.map(({ a }) => a.id));
  const here = ids(mode);
  return [...ids(MAIN_SLOTS.find((m) => m !== mode))].filter((id) => !here.has(id)).length;
}

// 场景变体里的图不分主次，没有封面，每次进来随机挑一张当代表（用户定的）。换了页面才重新挑，停在页面上时不变
let visit = Math.floor(Math.random() * 2 ** 32);
const newVisit = () => { visit = Math.floor(Math.random() * 2 ** 32); };
const anyPic = (files) => files.reduce((x, f) => (!x || scatter(visit, f.hash) < scatter(visit, x.hash) ? f : x), null);

// lookPhoto 挑一张代表一套造型的图：头部正视图；没有时用分数最高的氛围图，都没有分数时是第一张
function lookPhoto(l) {
  if (l.scene) return { slot: 'mood', file: anyPic(l.files.mood) };
  if (l.files.headFront.length) return { slot: 'headFront', file: l.files.headFront[0] };
  const best = l.files.mood.reduce((x, f) => (!x || (scoreOf(l, 'mood', f)?.score ?? -1) > (scoreOf(l, 'mood', x)?.score ?? -1) ? f : x), null);
  return best && { slot: 'mood', file: best };
}

// photoOf 挑一张代表图，优先头部正视图
function photoOf(looks) {
  if (looks[0]?.scene) return { slot: 'mood', file: anyPic(looks.flatMap((l) => l.files.mood)) };
  for (const slot of MAIN_SLOTS) {
    const l = looks.find((x) => x.files[slot].length);
    if (l) return { slot, file: l.files[slot][0] };
  }
  return null;
}

// myAssets 是「我的资产」：自己创建的列全部造型，别人的只列自己上传的。最近改动的在前
function myAssets(lib) {
  const looks = Map.groupBy(lib.looks, (l) => l.asset);
  const me = lib.me.id;
  return lib.assets.flatMap((a) => {
    const owner = a.owner === me;
    const mine = (looks.get(a.id) ?? []).filter((l) => owner || l.owner === me).sort((x, y) => x.created - y.created);
    if (!owner && !mine.length) return [];
    // 头部正视图和氛围图有一张就不算缺图，两张都有更好；其他图位是加分项，不提醒
    const suggest = a.scene ? [] : mine.map((look) => ({ look, slots: MAIN_SLOTS.filter((s) => !look.files[s].length) })).filter((x) => x.slots.length);
    return [{ a, owner, looks: mine, suggest, at: Math.max(a.updated, ...mine.map((l) => l.updated)) }];
  }).sort((x, y) => y.at - x.at);
}

// savedAssets 是「我下载的」：不是自己的、存在本机的。管理员的电脑自动存着全部，不用列
const savedAssets = (lib) => (lib.me.admin ? [] : lib.assets.filter((a) => (a.local || a.job) && !a.mine).sort((x, y) => y.updated - x.updated));

// existingHeads 是这项资产已有的头部，同一张图只列一次
function existingHeads(looks) {
  const heads = new Map();
  for (const l of [...looks].sort((x, y) => x.created - y.created)) {
    const key = [l.files.headFront[0]?.hash, l.files.headTurn[0]?.hash].join();
    if (key !== ',' && !heads.has(key)) heads.set(key, l);
  }
  return [...heads.values()];
}

// keepState 是一项资产存在本机的情况，决定下载按钮的样子：
//   none 没存；soon 会自动存，还没开始；busy 正在存；error 没存成，会再试；saved 存着；part 只存了几套造型；old 存着旧的一版；leaving 等着删
function keepState(a) {
  if (a.local === 'leaving') return 'leaving';
  if (a.job) return a.job.error ? 'error' : 'busy';
  if (a.local === 'saved' || a.local === 'part') return a.local;
  if (a.auto) return 'soon';
  return a.local === 'old' ? 'old' : 'none';
}
// 管理员的电脑是最后的备份，不能只清理本机的
const canDropLocal = (a, admin) => !admin && ['saved', 'part', 'old'].includes(a.local);

const minus = (a, b) => a.filter((x) => !b.includes(x));
