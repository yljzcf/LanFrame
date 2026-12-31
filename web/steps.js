'use strict';

// 引导卡片和“说明”，资产库和审片共用，样式在 steps.css。两边各自的主题：审片在 tour.js，资产库在 lib-help.js。
// 卡片贴着界面上真实的按钮出现，用箭头指过去，一张一两句话。网页里要有 #tour 和 #help 那两块，见 index.html、home.html。

// tourHost 是两边不一样的地方，各自填：names 自动出现的全部几段；covered 开着弹窗；demo 放上、收走示例；
// frame 每一帧要顺便做的；done 走完或跳过以后；menu 回到“说明”
const tourHost = { names: [], covered: () => false, demo() {}, frame() {}, done() {}, menu() {} };
let tour = null;       // 正在走的引导：{ names, steps, i, alive, topic, placed }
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
  if (demo) tourHost.demo(true);
  steps = steps.filter((s) => s && seeable(s.at));
  if (!steps.length) { tourHost.demo(false); return; }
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
  const quit = topic ? suBtn('back', '返回', 'data-tour="menu" title="回到“说明”，看别的主题"', 'quiet')
    : last ? '' : suBtn('x', '跳过', 'data-tour="skip" title="不看了，以后也不再出现；想看时点右上角“说明”"', 'quiet');
  $('#tour-card').innerHTML = `<div class="tour-head">${ico(s.icon)}<b>${esc(s.title)}</b></div>
    <p>${s.html}</p>
    ${s.act ? `<div class="row">${s.act.lead}${suBtn(s.act.icon, s.act.text, `data-tour="act" title="${esc(s.act.title)}"`)}</div>` : ''}
    ${!topic && !last ? '<div class="hint">跳过全部引导，之后可在“说明”里点“重看”。</div>' : ''}
    <div class="tour-foot">${steps.length > 1 ? `<span class="tour-dots" title="第 ${i + 1} 张，共 ${steps.length} 张">${steps.map((_, k) => `<i class="${k === i ? 'on' : ''}"></i>`).join('')}</span>` : ''}
      <span class="spacer"></span>${quit}${last ? suBtn('check', '好的', 'data-tour="next"', 'primary') : suBtn('start', '继续', 'data-tour="next"', 'primary')}</div>`;
  seeable(s.at)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

// finishTour 走完或者跳过。all 为真时，自动出现的几段以后都不再出现
function finishTour(all = false) {
  if (!tour) return;
  const { names } = tour;
  markTour(all ? tourHost.names : names);
  closeTour();
  tourHost.done(names, all);
}

function closeTour() {
  if (tour?.raf) cancelAnimationFrame(tour.raf);
  tour = null;
  $('#tour').hidden = true;
  tourHost.demo(false);
}

function onTourClick(e) {
  const act = e.target.closest('[data-tour]')?.dataset.tour;
  if (!act || !tour) return;
  if (act === 'act') tour.steps[tour.i].act.run();
  else if (act === 'menu') { closeTour(); tourHost.menu(); }
  else if (act === 'skip') finishTour(true);
  else if (tour.i < tour.steps.length - 1) { tour.i++; showStep(); } else finishTour();
}

// tourFrame 让卡片一直跟着它指的元素：列表每两秒重画一次、窗口会变大小。开着弹窗时先藏起来
function tourFrame() {
  if (!tour) return;
  if (!tour.alive()) { closeTour(); return; }
  tour.raf = requestAnimationFrame(tourFrame);
  $('#tour').hidden = tourHost.covered();
  if (tourHost.covered()) return;
  tourHost.frame();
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

// ---------- 说明 ----------

// showHelp 从“说明”按钮下面展开主题，at 是那个按钮
function showHelp(topics, at) {
  closeTour();
  const pop = $('#help-pop');
  pop.innerHTML = `<div class="help-tip">想看哪个？点一下，在界面上指给你看</div>
    <div class="help-grid">${topics.map((t, i) => `<button type="button" class="help-card" data-topic="${i}">${ico(t.icon)}<b>${t.title}</b><span>${t.brief}</span></button>`).join('')}</div>
    <div class="help-foot">${suBtn('retry', '重看', 'data-topic="again" title="重新看一遍开头的引导"')}<span class="spacer"></span>${suBtn('x', '关闭', 'data-topic="close"')}</div>`;
  $('#help').hidden = false;
  // 贴在“说明”按钮下面，小三角对着按钮
  const r = $(at).getBoundingClientRect();
  const left = Math.max(10, Math.min(r.left + r.width / 2 - pop.offsetWidth / 2, innerWidth - pop.offsetWidth - 10));
  Object.assign(pop.style, { left: `${left}px`, top: `${r.bottom + 12}px` });
  pop.style.setProperty('--arrow', `${r.left + r.width / 2 - left}px`);
}
const closeHelp = () => { $('#help').hidden = true; };

// helpPick 是点了哪个主题（序号，或者“重看”的 again），窗口收起来。点的是别处、关闭时是空的
function helpPick(e) {
  const pick = e.target.closest('[data-topic]')?.dataset.topic;
  if (pick || e.target.id === 'help') closeHelp();
  return pick === 'close' ? '' : pick;
}
