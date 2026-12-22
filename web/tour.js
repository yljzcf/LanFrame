'use strict';

// 引导卡片和"说明"。在 app.js 之前加载，这里只有函数，用到的 $、btn、ico、S、cur 都在 app.js 里。
//
// 引导分几段，用到时才出现，每段只出现一次，每张卡片一两句话，指着界面上真实的按钮：
//   start   添加好第一个项目以后：分享放哪、怎么请同事、提醒在哪、说明在哪
//   play    第一次打开视频或音频：怎么逐帧、怎么跳
//   media   第一次打开视频、图片、音频：怎么批注、怎么分享（和 play 都没看过时，接在一起出现）
//   editor  第一次写批注：画笔、@、发布
// 点"跳过"以后都不再出现；在"说明"里点"重看"可以再来一遍。看过哪几段只记在这个浏览器里。

const TOURS = ['start', 'play', 'media', 'editor'];
let tour = null;       // 正在走的引导：{ names, steps, i, alive, rect }
let tourMemory = null; // 看过的段落。浏览器存不了时，至少这次打开网页期间记得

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

// runTour 开始引导，names 是这次教的几段，走完记下来。每一步：at() 是指着的元素（找不到就不出这一步）、side 是卡片优先放在哪边、
// icon、title、html（一两句话），act 是卡片上附带的按钮。shade 是压不压暗别处：看片时要看得清画面，不压。
// snug 是右边放不下时，允许压住元素多少像素：写批注时宁可压住编辑框的空白，也不挡画面。
// alive() 变成假的时候（比如换了项目）引导自己收起来，没看完的下次还会出现
function runTour(names, steps, alive) {
  names = names.filter((n) => !tourSeen()[n]);
  if (tour || !names.length) return;
  steps = steps.filter((s) => s && s.at());
  if (!steps.length) return;
  tour = { names, steps, i: 0, alive, rect: null };
  showStep();
  requestAnimationFrame(tourFrame);
}

function showStep() {
  const { steps, i } = tour;
  const s = steps[i];
  const last = i === steps.length - 1;
  tour.rect = null;
  $('#tour').classList.toggle('light', s.shade === false);
  $('#tour-ring').hidden = s.ring === false;
  $('#tour-card').innerHTML = `<div class="tour-head">${ico(s.icon)}<b>${esc(s.title)}</b></div>
    <p>${s.html}</p>
    ${s.act ? `<div>${btn(s.act.icon, s.act.text, `data-tour="act" title="${esc(s.act.title)}"`)}</div>` : ''}
    <div class="tour-foot">${steps.length > 1 ? `<span class="tour-dots" title="第 ${i + 1} 张，共 ${steps.length} 张">${steps.map((_, k) => `<i class="${k === i ? 'on' : ''}"></i>`).join('')}</span>` : ''}
      <span class="spacer"></span>${last ? '' : btn('x', '跳过', 'class="quiet" data-tour="skip" title="不看了，以后也不再出现；想看时点右上角“说明”"')}
      ${last ? btn('check', '好的', 'class="primary" data-tour="next"') : btn('start', '继续', 'class="primary" data-tour="next"')}</div>`;
  s.at()?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

// finishTour 走完或者跳过。all 为真时，以后的几段也不再出现
function finishTour(all = false) {
  if (!tour) return;
  const { names } = tour;
  markTour(all ? TOURS : names);
  closeTour();
  if (names.includes('start') && !all) mediaTour(); // 已经开着视频的话，接着教怎么看
}

function closeTour() {
  tour = null;
  $('#tour').hidden = true;
}

function onTourClick(e) {
  const act = e.target.closest('[data-tour]')?.dataset.tour;
  if (!act || !tour) return;
  if (act === 'act') tour.steps[tour.i].act.run();
  else if (act === 'skip') finishTour(true);
  else if (tour.i < tour.steps.length - 1) { tour.i++; showStep(); } else finishTour();
}

// tourFrame 让卡片一直跟着它指的元素：列表每两秒重画一次、窗口会变大小。开着弹窗时先藏起来
function tourFrame() {
  if (!tour) return;
  if (!tour.alive()) { closeTour(); return; }
  requestAnimationFrame(tourFrame);
  $('#tour').hidden = !!modalKind;
  if (modalKind) return;
  const r = tour.steps[tour.i].at()?.getBoundingClientRect();
  if (!r || !r.width) return; // 正在重画，位置先不动
  const card = $('#tour-card');
  const key = [r.left, r.top, r.width, r.height, innerWidth, innerHeight, card.offsetHeight].map(Math.round).join();
  if (key === tour.rect) return;
  tour.rect = key;
  placeTour(r, card, tour.steps[tour.i]);
}

function placeTour(r, card, { side, snug }) {
  const pad = 5;
  const [x1, y1, x2, y2] = [r.left - pad, r.top - pad, r.right + pad, r.bottom + pad];
  Object.assign($('#tour-ring').style, { left: `${x1}px`, top: `${y1}px`, width: `${x2 - x1}px`, height: `${y2 - y1}px` });
  // 压暗的那层在这里挖个洞，洞里的按钮照常能点
  $('#tour-shade').style.clipPath = `polygon(evenodd, 0 0, 100% 0, 100% 100%, 0 100%, 0 0, ${x1}px ${y1}px, ${x1}px ${y2}px, ${x2}px ${y2}px, ${x2}px ${y1}px, ${x1}px ${y1}px)`;
  const [w, h, gap, edge] = [card.offsetWidth, card.offsetHeight, 14, 10];
  const mid = (a, b, size, max) => Math.max(edge, Math.min((a + b) / 2 - size / 2, max - size - edge));
  const spots = {
    right: { x: Math.min(x2 + gap, innerWidth - w - edge), y: mid(y1, y2, h, innerHeight), ok: x2 + gap + w + edge <= innerWidth + (snug || 0) },
    left: { x: x1 - gap - w, y: mid(y1, y2, h, innerHeight), ok: x1 - gap - w >= edge },
    bottom: { x: mid(x1, x2, w, innerWidth), y: y2 + gap, ok: y2 + gap + h + edge <= innerHeight },
    top: { x: mid(x1, x2, w, innerWidth), y: y1 - gap - h, ok: y1 - gap - h >= edge },
  };
  const where = [side, 'bottom', 'right', 'top', 'left'].find((k) => spots[k].ok);
  const at = spots[where] || { x: mid(0, innerWidth, w, innerWidth), y: innerHeight - h - edge }; // 四边都放不下，贴着底边
  Object.assign(card.style, { left: `${at.x}px`, top: `${at.y}px` });
  // 小箭头对着元素的中间
  card.dataset.side = where || '';
  const along = where === 'left' || where === 'right' ? (y1 + y2) / 2 - at.y : (x1 + x2) / 2 - at.x;
  const size = where === 'left' || where === 'right' ? h : w;
  card.style.setProperty('--arrow', `${Math.max(16, Math.min(along, size - 16))}px`);
}

// ---------- 三段引导 ----------

// startTour 在添加好第一个项目以后出现。joined 是加入同事的项目（不是自己新建的）
function startTour(joined) {
  const home = pid;
  const peers = () => $('#video-list .group-head:not(:first-child)');
  runTour(['start'], [
    joined && {
      at: () => peers() || $('#video-list'), side: 'right', icon: 'play', title: '同事分享的在这里',
      html: '点一下就能看原片，不用下载。绿点表示对方在线。',
    },
    {
      at: () => $('[data-open-share]'), side: 'right', icon: 'folder', title: '要分享的，放进这个文件夹',
      html: '点“文件”会打开它。视频、图片、音频放进去，同事马上能看，不用上传。',
    },
    !joined && {
      at: () => $('#tabs .tab.active'), side: 'bottom', icon: 'users', title: '请同事加入',
      html: `把验证码 <code>${esc(S.project.code)}</code> 发给同事，对方装好程序、输入它就能加入。`,
      act: { icon: 'copy', text: '复制', title: '复制验证码', run: copyCode },
    },
    {
      at: () => $('#btn-inbox'), side: 'right', icon: 'bell', title: '有人找你，看这里',
      html: '同事批注了你的视频、回复你、@ 你时，会出现红色数字。',
    },
    {
      at: () => $('#btn-help'), side: 'bottom', icon: 'help', title: '网页可以关，程序别退',
      html: '关掉网页，程序还在后台分享；退出程序或者电脑睡眠，同事就看不到了。其他用法在“说明”里，按主题分好了。',
    },
  ], () => pid === home && !!S.project);
}

// copyCode 复制验证码，"设置"里也用。浏览器不让写剪贴板时，把界面上的验证码选中，让用户自己复制
async function copyCode() {
  try {
    await navigator.clipboard.writeText(S.project.code);
    toast('验证码已复制');
  } catch {
    const el = $('#su-code') || $('#tour-card code');
    if (el) getSelection().selectAllChildren(el);
    toast(`浏览器不让自动复制，已经选中，按 ${S.os === 'darwin' ? 'Cmd' : 'Ctrl'}+C`);
  }
}

// mediaTour 在第一次打开视频、图片、音频，并且加载出来以后出现
function mediaTour() {
  if (!cur || cur.placeholder || cur.missing || !mediaReady() || editor || modalKind || pendingFocus || document.hidden) return;
  const { fp, kind } = cur;
  const mine = cur.owner === S.me.id;
  const spot = { video: '停在想说的那一帧', audio: '停在想说的地方', image: '看到想说的地方' }[kind];
  const fresh = (n) => !tourSeen()[n];
  runTour(kind === 'image' ? ['media'] : ['play', 'media'], [
    kind !== 'image' && fresh('play') && {
      at: () => $('#btn-play'), side: 'top', shade: false, icon: 'play', title: kind === 'audio' ? '前后移动 1 秒' : '一帧一帧地看',
      html: kind === 'audio' ? '空格播放，<kbd>←</kbd> <kbd>→</kbd> 前后 1 秒，按住 Shift 是 10 秒。点波形也能跳。现在就可以试试。'
        : '空格播放，<kbd>←</kbd> <kbd>→</kbd> 逐帧，按住 Shift 一次 10 帧。现在就可以试试。',
    },
    fresh('media') && {
      at: () => $('#btn-annotate'), side: 'top', shade: false, icon: 'comment', title: '写批注',
      html: `${spot}，点它或者按 <kbd>C</kbd>。写完所有人都能看到，右边会列出来。`,
    },
    fresh('media') && {
      at: () => $('.video-tools'), side: 'right', shade: false, icon: 'share', title: mine ? '发给同事' : '留一份，或者转给别人',
      html: `${mine ? '' : '“备份”把原片拿一份到你电脑上。'}“分享”复制一个链接，同事点开直接看到它。“导出”把批注存成网页。`,
    },
  ], () => cur?.fp === fp && !editor);
}

// editorTour 在第一次写批注时出现。用户正要动手，不压暗，也不圈
function editorTour() {
  if (tour?.names.includes('media')) finishTour(); // 已经自己点了"批注"，前面的不用再教
  const audio = cur.kind === 'audio';
  runTour(['editor'], [{
    at: () => $('#editor'), side: 'right', snug: 90, icon: 'pen', shade: false, ring: false, title: audio ? '写下意见' : '在画面上画出来',
    html: `${audio ? '' : '用画笔、箭头、方框圈出位置，再写文字。'}输入 <kbd>@</kbd> 可以提醒某个同事，截图能直接粘贴。写完点“发布”。`,
  }], () => !!editor);
  markTour(['editor']); // 只有一张，看到就算看过：很多人会直接写完发布，不点"好的"
}

// ---------- 说明 ----------
// 按主题分成卡片，点开看那一个主题，不用在一大段文字里找。

const helpTopics = () => [
  { icon: 'play', title: '看片', brief: '逐帧、快捷键、支持的格式', items: [
    '左边是大家分享的视频、图片和音频，绿点表示在线，点一下打开原文件。',
    '视频：空格播放、暂停，<kbd>←</kbd> <kbd>→</kbd> 逐帧，按住 Shift 一次 10 帧。',
    '音频：点或拖波形跳到那里，<kbd>←</kbd> <kbd>→</kbd> 前后 1 秒，按住 Shift 是 10 秒。',
    '能打开：H.264 等常见编码的视频（ProRes 不行）；JPG、PNG、GIF、WebP、BMP、AVIF；MP3、WAV、M4A、AAC、FLAC、OGG。',
  ] },
  { icon: 'comment', title: '批注', brief: '画标注、@ 同事、回复、导出', items: [
    '停在想说的地方，点“批注”或按 <kbd>C</kbd>，画标注、写文字、贴图，再点“发布”。',
    '输入 <kbd>@</kbd> 选同事，对方会收到提醒。',
    '点批注会跳到那一帧，显示画的标注。每条都能回复；自己写的能改、能删。',
    '“导出”把当前版本的批注存成网页，可以打印成 PDF。',
  ] },
  { icon: 'share', title: '分享', brief: '放进“分享”文件夹，发链接', items: [
    '点“我的分享”旁的“文件”，把要给同事看的东西放进去。连续编号的序列帧不列出。',
    '名字相近的新文件，会问你是不是新版本。自己的文件能“改名”、调“版本”。',
    '选中一个文件点“分享”，复制的链接同事点开就能直接看到它。',
  ] },
  { icon: 'layers', title: '项目', brief: '验证码、标签页、归档', items: [
    '一个验证码就是一个项目，各有自己的文件夹、批注、成员和提醒，互不相通。',
    '顶上的标签页切换看哪个，没在看的也照常分享和同步。',
    '请同事加入：在“设置”里复制验证码发给他。加入或新建别的项目：点标签页旁边的“添加”。',
    '做完的项目可以在“设置”里归档，要用时点“添加”恢复。',
  ] },
  { icon: 'users', title: '成员', brief: '请新同事加入，找不到人时', items: [
    `新同事用浏览器打开 ${myAddrs()} 下载程序，双击运行，允许防火墙和本地网络访问，再输入项目的验证码。`,
    '右上角“成员”列出这个项目里的人，一台电脑就是一个人。',
    '同事没出现：在“成员”里看看他是不是开着程序、但没加入；还不行就按 IP 添加。',
  ] },
  { icon: 'bell', title: '提醒', brief: '谁批注了你、@ 了你', items: [
    '你分享的文件收到批注、有人 @ 你、回复你时，左上角“提醒”上有红色数字；别的项目的，数字在标签页上。',
    '点一条直接跳到那条批注。',
    '在提醒里点“通知”开启桌面通知，网页开着、在后台时也会弹出。',
  ] },
  { icon: 'download', title: '拿文件', brief: '从同事电脑下载、备份', items: [
    '点同事名字旁的“文件”勾选下载；或者选中一个文件点“备份”。都存到你的“备份”文件夹里。',
    `在后台下载，断了会接着下。左上角“下载”看进度，不要的可以删除（移到${S.os === 'windows' ? '回收站' : '废纸篓'}）。`,
    '拿来的视频、图片、音频是一份备份：原主人不在时，同事也能从你这里看。',
  ] },
  { icon: 'help', title: '注意', brief: '别退出程序，别动“批注”文件夹', items: [
    '程序在托盘里运行（Mac 在顶部菜单栏，Windows 在右下角），关掉网页不会退出。',
    '分享期间别退出程序、别让电脑睡眠，否则同事看不了。',
    '“批注”文件夹会自动同步，不要手动改动。',
  ] },
];

function openHelp() {
  openModal('help', `<h2>说明</h2>
    <div class="help-grid">${helpTopics().map((t, i) => `<button class="help-card" data-topic="${i}">${ico(t.icon)}<b>${t.title}</b><span>${t.brief}</span></button>`).join('')}</div>
    <div class="modal-actions">${btn('retry', '重看', 'id="help-again" title="重新看一遍引导卡片"')}<span class="spacer"></span>${btn('x', '关闭', 'class="primary" id="help-ok"')}</div>`);
  $('.help-grid').onclick = (e) => {
    const c = e.target.closest('[data-topic]');
    if (c) openHelpTopic(+c.dataset.topic);
  };
  $('#help-again').onclick = () => {
    closeModal();
    markTour(TOURS, false);
    startTour(!!(S.peers || []).length);
  };
  $('#help-ok').onclick = closeModal;
}

function openHelpTopic(i) {
  const topics = helpTopics();
  const t = topics[i];
  const next = topics[i + 1];
  openModal('help', `<h2 class="help-title">${ico(t.icon)}${t.title}</h2>
    <ul class="help-items">${t.items.map((x) => `<li>${x}</li>`).join('')}</ul>
    <div class="modal-actions">${btn('back', '返回', 'id="help-back" title="回到所有主题"')}<span class="spacer"></span>
      ${next ? `<span class="muted">下一个：${next.title}</span>${btn('start', '继续', 'class="primary" id="help-next"')}` : btn('check', '好的', 'class="primary" id="help-next"')}</div>`);
  $('#help-back').onclick = openHelp;
  $('#help-next').onclick = next ? () => openHelpTopic(i + 1) : closeModal;
}
