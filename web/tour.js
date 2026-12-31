'use strict';

// 引导卡片和"说明"。与其他脚本共享 app.js 的页面状态。
//
// 卡片都贴着界面上真实的按钮出现，用箭头指过去，一张一两句话。自动出现的分几段，每段只出现一次：
//   start   有了项目以后第一次打开网页：分享放哪、怎么请同事、提醒在哪、说明在哪
//   play    第一次打开视频或音频：怎么逐帧、怎么跳
//   media   第一次打开视频、图片、音频：怎么批注、怎么分享（和 play 都没看过时，接在一起出现）
//   editor  第一次写批注：画笔、@、发布
// 点"跳过"以后都不再出现；在"说明"里点"重看"可以再来一遍。看过哪几段只记在这个浏览器里。
// "说明"里的每个主题也是这样一组卡片，随时能看。

const TOURS = ['start', 'play', 'audioPlay', 'media', 'audioMedia', 'editor', 'audioEditor'];
let tour = null;       // 正在走的引导：{ names, steps, i, alive, topic, placed }
let tourMemory = null; // 看过的段落。浏览器存不了时，至少这次打开网页期间记得
let tourDemo = false;  // 正在显示示例画面、示例同事（见 setDemo）

function tourSeen() {
  if (!tourMemory) {
    try { tourMemory = JSON.parse(localStorage.getItem('tour')) || {}; } catch { tourMemory = {}; }
  }
  return tourMemory;
}
function markTour(names, seen = true) {
  const m = tourSeen();
  for (const n of names) m[n] = seen;
  try { localStorage.setItem('tour', JSON.stringify(m)); } catch { /* 这次打开期间有效 */ }
}

// seeable 找第一个看得见的元素。写了几个选择器时，照写的先后一个个找，不是看谁在网页里排在前面：
// 外面的框和里面的东西写在一起时，不然永远先找到外面的框
function seeable(sels) {
  for (const sel of sels.split(', ')) {
    const el = [...document.querySelectorAll(sel)].find((x) => x.getBoundingClientRect().width > 0);
    if (el) return el;
  }
  return null;
}

// runTour 自动出现的引导，names 是这次教的几段，走完记下来
function runTour(names, steps, alive) {
  names = names.filter((n) => !tourSeen()[n]);
  if (!tour && names.length) beginTour({ names, steps, alive });
}

// beginTour 开始一组卡片。每一步：
//   at     指着哪个元素（选择器，可以写几个，用“, ”隔开，前面的找不到才用后面的；一个都没有就跳过这一步）
//   side   卡片优先放在元素的哪边
//   icon、title、html（一两句话），act 是卡片上附带的按钮
//   clear  除了指着的元素，还有哪里不压暗，比如教看片时的画面
//   shade  为假时整个界面都不压暗，用户正要动手时用
// alive() 变成假的时候（比如换了项目）卡片自己收起来，没看完的下次还会出现
function beginTour({ names = [], steps, alive = () => true, topic = null, demo = false }) {
  closeTour();
  if (demo) setDemo(true);
  steps = steps.filter((s) => s && seeable(s.at));
  if (!steps.length) { setDemo(false); return; }
  tour = { names, steps, i: 0, alive, topic, placed: '' };
  showStep();
  tour.raf = requestAnimationFrame(tourFrame);
}

function showStep() {
  const { steps, i, topic } = tour;
  const s = steps[i];
  const last = i === steps.length - 1;
  tour.placed = '';
  $('#tour').classList.toggle('light', s.shade === false);
  const quit = topic ? btn('back', '返回', 'class="quiet" data-tour="menu" title="回到“说明”，看别的主题"')
    : last ? '' : btn('x', '跳过', 'class="quiet" data-tour="skip" title="不看了，以后也不再出现；想看时点右上角“说明”"');
  $('#tour-card').innerHTML = `<div class="tour-head">${ico(s.icon)}<b>${esc(s.title)}</b></div>
    <p>${s.html}</p>
    ${s.act ? `<div class="row"><span>只发加入码</span><code>${esc(S.project.code)}</code>${btn(s.act.icon, s.act.text, `data-tour="act" title="${esc(s.act.title)}"`)}</div>` : ''}
    ${!topic && !last ? '<div class="hint">跳过全部引导，之后可在“说明”里点“重看”。</div>' : ''}
    <div class="tour-foot">${steps.length > 1 ? `<span class="tour-dots" title="第 ${i + 1} 张，共 ${steps.length} 张">${steps.map((_, k) => `<i class="${k === i ? 'on' : ''}"></i>`).join('')}</span>` : ''}
      <span class="spacer"></span>${quit}${last ? btn('check', '好的', 'class="primary" data-tour="next"') : btn('start', '继续', 'class="primary" data-tour="next"')}</div>`;
  seeable(s.at)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

// finishTour 走完或者跳过。all 为真时，自动出现的几段以后都不再出现
function finishTour(all = false) {
  if (!tour) return;
  const { names } = tour;
  markTour(all ? TOURS : names);
  closeTour();
  if (names.includes('start') && !all) mediaTour(); // 已经开着视频的话，接着教怎么看
}

function closeTour() {
  if (tour?.raf) cancelAnimationFrame(tour.raf);
  tour = null;
  $('#tour').hidden = true;
  setDemo(false);
}

function onTourClick(e) {
  const act = e.target.closest('[data-tour]')?.dataset.tour;
  if (!act || !tour) return;
  if (act === 'act') tour.steps[tour.i].act.run();
  else if (act === 'menu') { closeTour(); openHelp(); }
  else if (act === 'skip') finishTour(true);
  else if (tour.i < tour.steps.length - 1) { tour.i++; showStep(); } else finishTour();
}

// tourFrame 让卡片一直跟着它指的元素：列表每两秒重画一次、窗口会变大小。开着弹窗时先藏起来
function tourFrame() {
  if (!tour) return;
  if (!tour.alive()) { closeTour(); return; }
  tour.raf = requestAnimationFrame(tourFrame);
  $('#tour').hidden = covered();
  if (covered()) return;
  if (tourDemo && cur) $('#video-wrap').classList.remove('demo'); // 看示例时点开了真的视频
  const s = tour.steps[tour.i];
  const r = seeable(s.at)?.getBoundingClientRect();
  if (!r) return; // 正在重画，位置先不动
  const holes = (s.clear ? [seeable(s.clear)] : []).filter(Boolean).map((el) => el.getBoundingClientRect());
  const card = $('#tour-card');
  const placed = [...[r, ...holes].flatMap((b) => [b.left, b.top, b.width, b.height]), innerWidth, innerHeight, card.offsetHeight].map(Math.round).join();
  if (placed === tour.placed) return;
  tour.placed = placed;
  placeTour(r, holes, card, s.side);
}

function placeTour(r, holes, card, side) {
  const pad = 5;
  const [x1, y1, x2, y2] = [r.left - pad, r.top - pad, r.right + pad, r.bottom + pad];
  Object.assign($('#tour-ring').style, { left: `${x1}px`, top: `${y1}px`, width: `${x2 - x1}px`, height: `${y2 - y1}px` });
  // 压暗的那层在这里挖洞，洞里的按钮照常能点
  const box = (l, t, rt, b) => `M${l} ${t}H${rt}V${b}H${l}Z`;
  $('#tour-shade').style.clipPath = `path(evenodd, "${box(0, 0, innerWidth, innerHeight)}${box(x1, y1, x2, y2)}${holes.map((h) => box(h.left, h.top, h.right, h.bottom)).join('')}")`;

  // 卡片和元素之间留出画箭头的地方
  const [w, h, gap, edge] = [card.offsetWidth, card.offsetHeight, 46, 10];
  const [cx, cy] = [(x1 + x2) / 2, (y1 + y2) / 2];
  const fit = (mid, size, max) => Math.max(edge, Math.min(mid - size / 2, max - size - edge));
  const spots = {
    right: { x: x2 + gap, y: fit(cy, h, innerHeight), ok: x2 + gap + w + edge <= innerWidth, turn: 0 },
    left: { x: x1 - gap - w, y: fit(cy, h, innerHeight), ok: x1 - gap - w >= edge, turn: 180 },
    bottom: { x: fit(cx, w, innerWidth), y: y2 + gap, ok: y2 + gap + h + edge <= innerHeight, turn: 90 },
    top: { x: fit(cx, w, innerWidth), y: y1 - gap - h, ok: y1 - gap - h >= edge, turn: -90 },
  };
  const where = [side, 'bottom', 'right', 'top', 'left'].find((k) => spots[k].ok);
  // 四边都放不下（比如元素占了大半个窗口）：放在元素里面靠右下，箭头朝左指进去
  const at = spots[where] || { x: innerWidth - w - edge, y: innerHeight - h - edge, turn: 0 };
  Object.assign(card.style, { left: `${at.x}px`, top: `${at.y}px` });

  // 箭头画在卡片和元素中间，对着元素；元素比卡片长很多时，从卡片这边出发
  const clamp = (v, a, b) => Math.max(a, Math.min(v, b));
  const flat = at.turn === 0 || at.turn === 180;
  const ax = flat ? (at.turn === 0 ? at.x - gap / 2 : at.x + w + gap / 2) : clamp(cx, at.x + 24, at.x + w - 24);
  const ay = flat ? clamp(cy, at.y + 24, at.y + h - 24) : (at.turn === 90 ? at.y - gap / 2 : at.y + h + gap / 2);
  $('#tour-arrow').style.transform = `translate(${ax - 20}px, ${ay - 13}px) rotate(${at.turn}deg)`;
}

// ---------- 示例 ----------
// 项目还空着、没打开文件时，"批注""备份"这些按钮还没出现，没东西可指。
// 讲这些主题时临时放上示例画面、示例同事和示例批注，讲完收走；点不动，也不会写进任何地方。

function setDemo(on) {
  if (on === tourDemo) return;
  tourDemo = on;
  lastListKey = '';
  renderVideos();
  const wrap = $('#video-wrap');
  if (cur) { wrap.classList.remove('demo'); return; }
  $('#player').hidden = !on;
  $('#empty-hint').hidden = on;
  $('#player').dataset.kind = 'video';
  wrap.classList.toggle('demo', on);
  showMsg(on ? '示例画面：打开一个视频，就在这里播放' : '');
  $('#video-title').innerHTML = on ? '<span class="vname">示例_EP01_v02</span>' : '';
  $('#video-sub').textContent = on ? '示例，讲完就收走' : '';
  $('#tc').textContent = on ? '00:00:02:10' : '00:00:00:00';
  $('#frame-no').textContent = on ? '帧 60 / 199' : '';
  $('#video-meta').textContent = on ? '1920×1080 · 25 fps' : '';
  $('#tl-progress').style.width = on ? '30%' : '0';
  renderComments();
  if (on) $('#tl-markers').innerHTML = '<div class="marker" style="left:30%"></div>';
  layoutVideo();
}

// layoutDemo 给示例画面定大小，和 16:9 的视频一样
function layoutDemo() {
  const area = $('#video-area');
  const w = Math.min(area.clientWidth, (area.clientHeight * 16) / 9);
  Object.assign($('#video-wrap').style, { width: `${w}px`, height: `${(w * 9) / 16}px` });
}

const demoTag = '<span class="tag demo-tag">示例</span>';
const demoListHTML = () => `<div class="group-head"><span class="dot on"></span>小王${demoTag}</div>
  <div class="demo-item active"><span class="name-col"><span class="name">${ico('film', 'kind-ico')}示例_EP01_v02</span></span><span class="badge count">1</span></div>
  <div class="video-tools">${btn('backup', '备份', 'data-demo="backup" tabindex="-1"')}${btn('share', '链接', 'data-demo="share" tabindex="-1"')}${btn('export', '导出', 'data-demo="export" tabindex="-1"')}</div>`;
const demoCommentHTML = () => `<div class="demo-card"><div class="card-head"><span class="author">小王</span>${demoTag}<span class="spacer"></span><span class="muted">刚刚</span></div>
  <div class="card-main"><div class="text">这里的字幕早了两帧 <span class="at me">@${esc(S.me.name)}</span></div><div class="tc">00:00:02:10</div>
  <div class="actions">${btn('reply', '回复', 'tabindex="-1"')}</div></div></div>`;

// ---------- 自动出现的几段 ----------

// 几个主题和自动引导都要用的卡片
const STEPS = {
  shareDir: () => ({
    at: '#empty-hint [data-side=upload], #video-list [data-side=upload], #btn-settings', side: 'right', icon: 'upload', title: '上传要分享的文件',
    html: '点“上传”选视频、图片或音频，程序会复制到本机“分享”文件夹，原文件保留。上传时请保持网页打开。也可以在“设置”里点“打开”，直接把文件放进去。',
  }),
  invite: () => ({
    at: '#tabs .tab.active', side: 'bottom', icon: 'users', title: '请同事加入',
    html: `点项目标签上的“…” → “邀请”，复制含加入码的邀请链接。只发给要加入项目的同事。`,
    act: { icon: 'copy', text: '复制', title: '只复制加入码，不含链接', run: copyCode },
  }),
  inbox: () => ({
    at: '#btn-inbox', side: 'right', icon: 'bell', title: '有人找你，看这里',
    html: '同事批注了你分享的文件、回复你、@ 你时，这里会出现红色数字。点开一条，直接跳到那条批注。',
  }),
  annotate: (spot) => ({
    at: '#btn-annotate', side: 'top', clear: '#video-area', icon: 'comment', title: '写批注点这里',
    html: cur?.kind === 'image' ? '点“批注”或按 <kbd>C</kbd>，直接在图片上标注，也可以写文字、贴截图。'
      : cur?.kind === 'audio' ? '暂停在要讨论的时间点，点“批注”或按 <kbd>C</kbd>。可以写文字、贴图片。'
      : `${spot}，点“批注”或按 <kbd>C</kbd>。可以在画面上标注、写文字、贴截图。`,
  }),
};

// startTour 在有了项目以后出现。joined 是项目里已经有同事
function startTour(joined) {
  const home = pid;
  runTour(['start'], [
    joined && {
      // 第一位同事的第一个文件；文件还没列出来就指着他的名字
      at: '#video-list .mine-head ~ .member-toggle + .video-item, #video-list .mine-head ~ .member-toggle, #video-list', side: 'right', icon: 'play', title: '同事分享的在这里',
      html: '点文件名就能看原片。点同事的名字可以收起他的文件，文件多了用右上角搜索。',
    },
    STEPS.shareDir(),
    !joined && STEPS.invite(),
    STEPS.inbox(),
    {
      at: '#btn-help', side: 'bottom', icon: 'help', title: '想知道别的，点这里',
      html: '按主题指给你看。网页关掉没关系，程序还在后台。退出程序或电脑睡眠，同事就看不了你的文件，有人备份过的除外。',
    },
  ], () => pid === home && !!S.project);
}

// autoStartTour 在打开网页时看看要不要出现 start。从提醒、分享链接打开的先让他看要看的
function autoStartTour() {
  if (tour || covered() || cur || pendingLink || pendingInbox || pendingGone || document.hidden || tourSeen().start) return;
  startTour((S.peers || []).length > 0);
}

// copyCode 只复制加入码。浏览器不让写剪贴板时，把界面上的加入码选中，让用户自己复制
async function copyCode() {
  try {
    await navigator.clipboard.writeText(S.project.code);
    toast('加入码已复制');
  } catch {
    const el = $('#tour-card code');
    if (el) getSelection().selectAllChildren(el);
    toast(`浏览器不让自动复制，已经选中，按 ${S.os === 'darwin' ? 'Cmd' : 'Ctrl'}+C`);
  }
}

const playStep = (audio) => ({
  at: '#btn-play', side: 'top', clear: '#video-area', icon: 'play', title: audio ? '播放，前后移动 1 秒' : '播放，一帧一帧地看',
  html: audio ? '空格播放，<kbd>←</kbd> <kbd>→</kbd> 前后 1 秒，按住 Shift 是 10 秒。点波形也能跳。现在就可以试试。'
    : `单击画面或按空格播放、暂停。用 <kbd>←</kbd> <kbd>→</kbd> 逐帧，按住 Shift 一次 10 帧。${cur ? '现在就可以试试。' : ''}`,
});

// mediaTour 在第一次打开视频、图片、音频，并且加载出来以后出现
function mediaTour() {
  if (!cur || cur.placeholder || cur.missing || !mediaReady() || editor || covered() || pendingFocus || document.hidden) return;
  const { fp, kind } = cur;
  const mine = cur.owner === S.me.id;
  const fresh = (n) => !tourSeen()[n];
  const play = kind === 'audio' ? 'audioPlay' : 'play';
  const media = kind === 'audio' ? 'audioMedia' : 'media';
  runTour(kind === 'image' ? [media] : [play, media], [
    kind !== 'image' && fresh(play) && playStep(kind === 'audio'),
    fresh(media) && STEPS.annotate({ video: '停在想说的那一帧', audio: '停在想说的地方', image: '看到想说的地方' }[kind]),
    fresh(media) && {
      at: '[data-vtool=share]', side: 'right', clear: '#video-area', icon: 'share', title: '发给同事',
      html: `点“链接”复制当前版本的文件链接，仅供项目成员打开。新成员请先发邀请链接。${mine ? '' : '左边的“备份”把原片存一份到你的电脑。'}“导出”把批注存成网页。`,
    },
  ], () => cur?.fp === fp && !editor);
}

// editorTour 在第一次写批注时出现。用户正要动手，不压暗界面
function editorTour() {
  if (tour?.names.some((n) => n === 'media' || n === 'audioMedia')) finishTour(); // 已经自己点了"批注"，前面的不用再教
  const step = cur.kind === 'audio' ? 'audioEditor' : 'editor';
  runTour([step], [
    cur.kind !== 'audio' && {
      at: '#editor .tools', side: 'top', shade: false, icon: 'pen', title: '先在画面上画',
      html: '选画笔、箭头、方框或文字，直接在上面的画面里标出位置。',
    },
    {
      at: '#ed-text', side: 'top', shade: false, icon: 'comment', title: cur.kind === 'audio' ? '在这个时间点写意见' : '再写意见',
      html: '输入 <kbd>@</kbd> 提醒同事。截图可以直接粘贴，也可以点“图片”添加，点“发布”时才会上传附图。点“收起”可在本标签页接着写，关闭标签页后草稿会清理。',
    },
  ], () => !!editor);
  markTour([step]); // 看到就算看过：很多人会直接写完发布，不点"继续"
}

// ---------- 说明 ----------
// 从"说明"按钮下面展开主题，点一个主题，就在界面上逐个指给用户看。demo 表示要用到打开文件以后才有的按钮。

const helpTopics = () => [
  { icon: 'play', title: '看片', brief: '打开、逐帧、快捷键', demo: true, steps: [
    { at: '.video-item, .demo-item', side: 'right', icon: 'film', title: '点一下，打开原片', html: '点文件名，中间就播放原片。名字前的绿点表示对方在线，点名字可以收起他的文件。' },
    { at: '#media-search', side: 'bottom', icon: 'search', title: '搜索文件或成员', html: '输入文件名或用户名，收起来的也能找到。选中一个，或者清空搜索框，列表就恢复原来的样子。' },
    { at: '#sort-files', side: 'top', icon: 'swap', title: '换一种排法', html: '默认按用户名称分组。也可以不分人，按文件名称或者更新时间排在一起，每个文件下面写着是谁的。点左边的小三角，切换升序、降序。' },
    cur?.kind !== 'image' && playStep(cur?.kind === 'audio'),
    cur?.kind !== 'image' && { at: '#timeline', side: 'top', clear: '#video-area', icon: 'clock', title: '点时间轴，跳到那里', html: cur?.kind === 'audio' ? '点波形跳到对应位置。下方时间轴上的黄色标记代表批注。' : '黄色的小竖条是批注的位置，点它直接跳到那条批注。' },
    { at: '#video-meta', side: 'top', clear: '#video-area', icon: 'film', title: '放不了的话，看看格式', html: `视频支持 ${formats('video')}，请导出成 H.264，别的编码浏览器不一定放得了。图片支持 ${formats('image')}。音频支持 ${formats('audio')}。` },
  ] },
  { icon: 'comment', title: '批注', brief: '画标注、回复、导出', demo: true, steps: [
    STEPS.annotate('停在想说的地方'),
    { at: '#comments', side: 'left', icon: 'comment', title: '大家的批注在这一栏', html: (cur?.kind === 'image' ? '点缩略图查看标注。' : cur?.kind === 'audio' ? '点时间码跳到对应位置。' : '点截图或时间码跳到那一帧。') + '点文字展开全文和附图。每条都能回复，自己写的能改、能删。' },
    { at: '[data-vtool=export], [data-demo=export]', side: 'right', icon: 'export', title: '批注能带走', html: '把这个版本的批注和回复存成一个网页，不在局域网里也能打开看。视频和图片带着截图，音频写着时间。' },
  ] },
  { icon: 'share', title: '分享', brief: '上传文件、发链接', demo: true, steps: [
    STEPS.shareDir(),
    { at: '[data-vtool=share], [data-demo=share]', side: 'right', icon: 'share', title: '发链接给同事', html: '选中文件，点“链接”复制当前版本的文件链接。仅供同一局域网内的项目成员打开。新成员请先发邀请链接。' },
    { at: '#video-title', side: 'top', icon: 'layers', title: '新版本接在一起', html: '名字相近的新文件，会在画面上方问你是不是新版本。自己的文件，这里有“改名”和“版本”。' },
  ] },
  { icon: 'layers', title: '项目', brief: '添加、改名、退出', steps: [
    { at: '#tabs .tab.active', side: 'bottom', icon: 'layers', title: '一个标签就是一个项目', html: '各有自己的文件夹、批注和成员，互不相通。没在看的也照常分享和同步。' },
    { at: '#tabs .active [data-tab-act]', side: 'bottom', icon: 'more', title: '项目菜单', html: '“邀请”复制邀请链接。“改名”以后所有成员都会看到，文件夹的名字不变。“退出”以后不再分享和同步，电脑上的文件夹保留。' },
    { at: '#btn-add', side: 'bottom', icon: 'plus', title: '加入或新建项目', html: '局域网里的项目会自己列出来，选一个，填上加入码就能加入。也可以点“新建”，每个项目用不同的加入码。' },
    { at: '#btn-settings', side: 'bottom', icon: 'settings', title: '项目的设置', html: `每个项目一块：看负责人、加入码和占了多少空间，打开“分享”文件夹，${S.home ? '' : '更换共享文件夹，'}开关自动备份。改过的点“保存”才生效。` },
  ] },
  { icon: 'users', title: '成员', brief: '请同事加入，找不到人时', steps: [
    STEPS.invite(),
    { at: '#btn-people', side: 'bottom', icon: 'users', title: '谁在这个项目里', html: '绿点表示在线。同事没出现，点开看看：下面会列出开着程序、但还没加入的电脑。还是没有，就填他的 IP，点“连接”。' },
    { at: '#btn-people', side: 'bottom', icon: 'download', title: '对方还没装程序', html: '请他在电脑上打开邀请链接，页面会给出对应的安装包，也可以复制提示词交给 AI 助手安装。装好以后，链接还能接着用来加入。' },
  ] },
  { icon: 'bell', title: '提醒', brief: '谁批注了你、@ 了你', steps: [
    STEPS.inbox(),
    { at: '#tabs .tab.active', side: 'bottom', icon: 'layers', title: '别的项目，看标签页', html: '别的项目来了提醒，红色数字出现在它的标签上。' },
    { at: '#btn-inbox', side: 'right', icon: 'bell', title: '如何接收通知', html: notificationGuide() },
  ] },
  { icon: 'download', title: '备份', brief: '选择文件、查看进度', demo: true, steps: [
    { at: '#btn-people', side: 'bottom', icon: 'folder', title: '浏览同事的文件夹', html: '点“成员”，再点在线同事旁边的“文件”。勾选要的文件或整个文件夹，点“备份”。' },
    { at: '[data-vtool=backup], [data-demo=backup]', side: 'right', icon: 'backup', title: '只要这一个，点备份', html: '存一份到你的“备份”文件夹里。原主人不在线时，别的同事也能从你这里看。备份完成会显示“已存”。点它并确认“移除”后，只移走本机副本。' },
    { at: '#btn-settings', side: 'bottom', icon: 'settings', title: '新文件会自动备份', html: '同事分享的最新版本会自动存一份，太大的要自己点“备份”。在“设置”中关闭或调低上限时，超出范围的自动任务会停止，未传完的部分会删除。' },
    { at: '#btn-downloads', side: 'right', icon: 'download', title: '进度在这里', html: `点“传输”看进度。备份在后台进行，关掉网页也不停。“删除”会将这次备份的文件移到${trashName()}。“移除”针对单条记录，“清空”针对所有项目已结束的记录。这两项都保留已完成的文件，删除未传完的部分。` },
  ] },
  { icon: 'help', title: '注意', brief: '别退程序，别动“批注”', steps: [
    { at: '.brand:not([hidden])', side: 'bottom', icon: 'help', title: '关网页前先检查草稿和上传', html: `请先发布或另存草稿，等上传完成后再关闭网页。程序在${trayPlace()}继续运行。退出程序或电脑睡眠后，同事只能看有在线备份的文件。` },
    { at: '#btn-settings', side: 'bottom', icon: 'folder', title: '“批注”文件夹别动', html: '共享文件夹里的“批注”由程序自动同步，不要手动改动或删除。' },
  ] },
];

function openHelp() {
  closeTour();
  const pop = $('#help-pop');
  pop.innerHTML = `<div class="help-tip">想看哪个？点一下，在界面上指给你看</div>
    <div class="help-grid">${helpTopics().map((t, i) => `<button class="help-card" data-topic="${i}">${ico(t.icon)}<b>${t.title}</b><span>${t.brief}</span></button>`).join('')}</div>
    <div class="help-foot">${btn('retry', '重看', 'data-topic="again" title="重新看一遍开头的引导"')}<span class="spacer"></span>${btn('x', '关闭', 'data-topic="close"')}</div>`;
  $('#help').hidden = false;
  // 贴在"说明"按钮下面，小三角对着按钮
  const r = $('#btn-help').getBoundingClientRect();
  const left = Math.max(10, Math.min(r.left + r.width / 2 - pop.offsetWidth / 2, innerWidth - pop.offsetWidth - 10));
  Object.assign(pop.style, { left: `${left}px`, top: `${r.bottom + 12}px` });
  pop.style.setProperty('--arrow', `${r.left + r.width / 2 - left}px`);
}
const closeHelp = () => { $('#help').hidden = true; };

function onHelpClick(e) {
  const pick = e.target.closest('[data-topic]')?.dataset.topic;
  if (!pick) {
    if (e.target.id === 'help') closeHelp();
    return;
  }
  closeHelp();
  if (pick === 'close' || !S.project) return; // 刚换了标签页、程序没有回应时，没有项目可讲
  if (pick === 'again') {
    markTour(TOURS, false);
    startTour((S.peers || []).length > 0);
    return;
  }
  const t = helpTopics()[+pick];
  const home = pid;
  beginTour({ steps: t.steps, topic: t.title, demo: !!t.demo, alive: () => pid === home && !!S.project && !editor });
}
