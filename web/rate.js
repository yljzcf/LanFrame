'use strict';

// 两张图选一张。电脑的评分页（lib-rate.js）和手机网页（rate-phone.js）共用，两端的题目、规则都由管理员的电脑定，
// 选法也一样：手机上滑，电脑上按住拖。点一下不算，免得误操作（用户定的）。

const RATE_QUEUE = 'rate-queue', RATE_LEARNED = 'rate-learned';
const RETRY = 3000, IDLE = 60000;
const DRAG = 120; // 拖动超过图宽的三分之一算选了，最多算这么多像素

// 待同步的票存在浏览器里，关掉网页也不丢。几个标签页会同时改，每次都重新读
const rateStore = {
  read(key) { try { return JSON.parse(localStorage.getItem(key)) ?? null; } catch { return null; } },
  write(key, v) { try { localStorage.setItem(key, JSON.stringify(v)); } catch { /* 存不了就只留在内存里 */ } },
};

// fitPair 算两张图上下排时各多大：一样宽，高度各随比例，一起放得下
function fitPair(width, height, gap, a, b) {
  const w = Math.floor(Math.min(width, Math.max(1, height - gap) / (1 / a + 1 / b)));
  return [a, b].map((r) => ({ w, h: Math.floor(w / r) }));
}

// cardPose 是一张牌横着滑出 x 像素时的样子。像握在手里的扑克牌：绕着下方很远的一个支点转，
// 越往外越倾斜、越往下沉，走的是一条弧线。reach 是支点有多远，越近弧线越弯；lift 是顺手往上下带了多少
const cardPose = (x, reach, lift = 0) => `translate(${x.toFixed(1)}px, ${((x * x) / (2 * reach) + lift).toFixed(1)}px) rotate(${((x / reach) * 0.8).toFixed(4)}rad)`;

// judge 判断拖动松手时算什么：1 喜欢这张，0 都不喜欢，null 没拖够。刚好到线不算
const judge = (dx, width) => (Math.abs(dx) > Math.min(width / 3, DRAG) ? (dx > 0 ? 1 : 0) : null);

const rateCount = (b, waiting) => [`今日已评 ${b.today} 对`, b.fresh ? `还有 ${b.fresh} 张新图等你评` : '今天的新图都评完了，可以随时停', waiting && `待同步 ${waiting} 票`].filter(Boolean).join(' · ');

// 练习用的示例图，画的，不是资产库里的
const samplePic = (bg, skin, hair) => `data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 400" width="600" height="800"><rect width="300" height="400" fill="${bg}"/><path d="M40 400c0-80 50-110 110-110s110 30 110 110z" fill="${hair}"/><rect x="128" y="230" width="44" height="70" rx="20" fill="${skin}"/><circle cx="150" cy="170" r="92" fill="${hair}"/><ellipse cx="150" cy="185" rx="62" ry="76" fill="${skin}"/></svg>`)}`;
const LESSONS = [
  { a: samplePic('#3b4a5e', '#e8c2a6', '#2b2320'), b: samplePic('#5e4b3b', '#c98f6b', '#6b3d1f') },
  { a: samplePic('#41553f', '#f0d0b8', '#c9a24a'), b: samplePic('#54405a', '#a8714f', '#15151a') },
];

// makeRater 管一个评分区。
//   el      画在哪里，里面都归它管
//   send    (op, body) 问管理员的电脑，失败时抛错，e.status 是状态码
//   src     (thumb) 小图的地址
//   touch   是不是手机、平板，只影响练习时怎么说
//   say     (文字) 提示一句
//   locked  (文字) 要先绑定手机时叫它
function makeRater({ el, send, src, touch, say, locked }) {
  const memory = [];                 // 浏览器不让存时用
  let board = null, off = '', busy = false, closed = false, broken = false, slow = false;
  let lesson = rateStore.read(RATE_LEARNED) ? LESSONS.length : 0;
  let cur = null;                    // 正在看的：{ id, a, b, ready }，ready 是满多久以后能选
  const skip = new Set(), pics = new Map();
  let timer = 0;

  const queue = () => rateStore.read(RATE_QUEUE) ?? memory;
  const setQueue = (list) => { memory.splice(0, memory.length, ...list); rateStore.write(RATE_QUEUE, list); };

  el.innerHTML = '<p class="rate-ask"></p><div class="rate-stage"></div><p class="rate-count" role="status"></p>';
  const [ask, stage, count] = el.children;
  let cards = [];

  // ---------- 和管理员的电脑对一遍 ----------

  async function sync() {
    clearTimeout(timer);
    if (busy || closed) return;
    busy = true;
    const votes = queue().slice(0, 20);
    const late = setTimeout(() => { slow = true; tell(); }, 1000);
    try {
      const r = await send('next', { votes, skip: [...skip] });
      const done = new Set(votes.map((v) => v.id));
      setQueue(queue().filter((v) => !done.has(v.id)));
      off = '';
      board = r.board;
      for (const x of r.results) {
        const was = votes.find((v) => v.id === x.id);
        if (!x.valid) say(`这一对没有计分：${x.reason}`);
        else if (was && was.choice !== x.choice) say('这一对已经在另一台设备上选过，按第一次的算');
      }
    } catch (e) {
      if (e.status === 401) { locked?.(e.message); clearTimeout(late); busy = false; return; }
      off = e.status ? e.message : navigator.onLine === false ? '网络已断开，联网后继续评分' : '连不上管理员的电脑，连上后继续评分';
    }
    clearTimeout(late);
    busy = slow = false;
    if (closed) { flush(); return; }
    show();
    if (off) timer = setTimeout(sync, RETRY);
    else if (queue().length) sync();
    else timer = setTimeout(() => { if (!document.hidden) sync(); else timer = setTimeout(sync, IDLE); }, IDLE); // 过零点、有新角色时跟上
  }

  // flush 在离开评分页时把还没交的票交掉，不等下次打开：隔了天就算到第二天去了。没交成的留着，下次再交
  async function flush() {
    const votes = queue().slice(0, 20);
    if (busy || off || !votes.length) return;
    busy = true;
    try {
      await send('next', { votes, skip: [...skip] });
      const done = new Set(votes.map((v) => v.id));
      setQueue(queue().filter((v) => !done.has(v.id)));
    } catch { /* 留着 */ }
    busy = false;
  }

  // ---------- 图片 ----------

  // load 先把图读好。加载失败自动重试，连续几次都不行就换题；断网时不算次数
  function load(d, p) {
    if (pics.has(p.id)) return pics.get(p.id);
    const x = { img: new Image(), ok: false, tries: 0 };
    pics.set(p.id, x);
    x.img.alt = '';
    x.img.draggable = false;
    const go = () => { x.img.src = p.thumb ? src(p.thumb) : 'data:,'; };
    x.img.onload = () => { x.ok = true; show(); };
    x.img.onerror = () => {
      if (closed || x.ok) return;
      if (!off && navigator.onLine !== false) x.tries++;
      if (x.tries < (board?.failSkip ?? 3)) { setTimeout(() => { x.img.removeAttribute('src'); go(); }, 800 * (x.tries + 1)); return; }
      skip.add(p.id);
      broken = true;
      pics.delete(p.id);
      board.duels = board.duels.filter((y) => y.id !== d.id);
      send('fail', { id: d.id, pic: p.id }).catch(() => {}).then(sync);
    };
    go();
    return x;
  }

  // ---------- 显示 ----------

  function tell(text = '') {
    const waiting = queue().length;
    if (lesson < LESSONS.length) count.textContent = '练习，不计分。正式评分时，你的投票只有你和管理员看得到。';
    else count.textContent = [text || (board ? rateCount(board, off || slow ? waiting : 0) : ''), off && cur ? off : ''].filter(Boolean).join(' · ');
  }

  function show() {
    if (closed || cur?.done) return; // 正在飞出去，等它走完
    if (lesson < LESSONS.length) { teach(); return; }
    ask.textContent = '第一眼，哪个角色更吸引你？';
    const voted = new Set(queue().map((v) => v.id));
    const list = (board?.duels ?? []).filter((d) => !voted.has(d.id));
    for (const d of list) { load(d, d.a); load(d, d.b); }
    const live = new Set(list.flatMap((d) => [d.a.id, d.b.id]));
    for (const id of pics.keys()) if (!live.has(id)) pics.delete(id);
    if (cur && list.some((d) => d.id === cur.id)) { tell(); return; } // 正看着的不动
    const d = list[0];
    if (!d) {
      cur = null;
      empty(!board && !off ? '正在领题…' : off || (broken ? '部分图片加载失败，重新进入后可重试。' : '暂时没有新的对局了，明天或有新角色时再来。'));
      return;
    }
    const a = pics.get(d.a.id), b = pics.get(d.b.id);
    if (!a.ok || !b.ok) { // 两张都好了才一起出现
      cur = null;
      if (!stage.querySelector('.rate-wait')) empty('正在加载图片…');
      tell();
      return;
    }
    place({ id: d.id, a, b }, board.minView);
  }

  function empty(text) {
    el.classList.add('idle');
    stage.innerHTML = `<p class="rate-wait" role="status">${esc(text)}</p>`;
    cards = [];
    tell();
  }

  function place(duel, wait) {
    el.classList.remove('idle');
    cards = [duel.a, duel.b].map((x, i) => {
      const card = document.createElement('div');
      card.className = 'rate-card';
      card.setAttribute('role', 'img');
      card.setAttribute('aria-label', i ? '下面这张' : '上面这张');
      card.ratio = x.img.naturalWidth / x.img.naturalHeight || 0.75;
      card.append(x.img, Object.assign(document.createElement('b'), { className: 'rate-mark', textContent: '喜欢' }));
      return card;
    });
    stage.replaceChildren(...cards, Object.assign(document.createElement('b'), { className: 'rate-mark none', textContent: '都不喜欢' }));
    size();
    // 像发牌一样从下面递上来，两张同时到，到齐了才开始计时
    const deal = calm() ? 0 : 240;
    cards.forEach((c, i) => c.animate?.([{ transform: `translateY(46px) rotate(${i ? 3 : -3}deg)`, opacity: 0 }, { transform: 'none', opacity: 1 }], { duration: deal, easing: 'cubic-bezier(.2, .9, .3, 1.15)' }));
    cur = { ...duel, ready: performance.now() + deal + wait };
    tell();
  }
  function size() {
    if (!cards.length) return;
    const gap = 12;
    fitPair(stage.clientWidth, stage.clientHeight, gap, cards[0].ratio, cards[1].ratio).forEach((s, i) => {
      cards[i].style.width = `${s.w}px`;
      cards[i].style.height = `${s.h}px`;
    });
  }
  const watcher = new ResizeObserver(size);
  watcher.observe(stage);

  // ---------- 选 ----------

  let drag = null;
  const reach = () => Math.min(620, Math.max(380, stage.clientHeight * 0.62));
  // sway 是另一张跟着怎么动：喜欢这张，它往左让开；都不喜欢，一起往左走，慢半拍
  const sway = (dx) => (dx > 0 ? -dx * 0.8 : dx * 0.9);
  const move = (dx, dy = 0) => {
    const near = Math.min(1, Math.abs(dx) / Math.min(cards[drag.i].offsetWidth / 3, DRAG));
    cards.forEach((c, i) => {
      const held = i === drag.i;
      c.at = held ? dx : sway(dx);
      c.style.transform = cardPose(c.at, reach(), held ? dy * 0.3 : 0);
      c.style.setProperty('--near', held && dx > 0 ? near : 0);
      c.style.opacity = !held && dx > 0 ? 1 - near * 0.45 : '';
    });
    stage.style.setProperty('--none', dx < 0 ? near : 0);
  };
  // reset 让牌弹回手里。shake 是没看满时间就松手，抖一下
  const reset = (shake = false) => {
    stage.style.setProperty('--none', 0);
    for (const c of cards) {
      c.style.transform = c.style.opacity = '';
      c.at = 0;
      c.style.setProperty('--near', 0);
      if (shake) c.animate?.([{ rotate: '0deg' }, { rotate: '-1.6deg' }, { rotate: '1.6deg' }, { rotate: '0deg' }], 200);
    }
  };

  // choose 选定。没看满时间的不算，卡片回到原位。choice：0 都不喜欢，1 上面，2 下面
  function choose(choice) {
    if (!cur || cur.done) return;
    if (performance.now() < cur.ready) { reset(true); return; }
    if (lesson < LESSONS.length) {
      if ((lesson === 0) === (choice === 0)) { reset(true); return; } // 第一对练喜欢，第二对练都不喜欢
      leave(choice, () => { if (++lesson === LESSONS.length) rateStore.write(RATE_LEARNED, 1); show(); });
      return;
    }
    const { id } = cur;
    setQueue([...queue().filter((v) => v.id !== id), { id, choice }]);
    leave(choice, () => { show(); });
    sync();
  }
  // leave 让选完的飞出去，再放下一对
  function leave(choice, then) {
    cur.done = true;
    const time = calm() ? 0 : 340;
    cards.forEach((c, i) => {
      const side = choice === i + 1 ? 1 : -1; // 喜欢的往右，其余往左
      const from = c.at || 0, to = side * (stage.clientWidth / 2 + c.offsetWidth);
      if (side > 0) c.style.setProperty('--near', 1);
      // 沿着同一条弧线甩出去，越来越快
      const path = Array.from({ length: 9 }, (_, k) => ({ transform: cardPose(from + (to - from) * (k / 8) ** 1.5, reach()), opacity: k < 6 ? c.style.opacity || 1 : 1 - (k - 5) / 3 }));
      c.animate?.(path, { duration: time, easing: 'linear', fill: 'forwards' });
    });
    setTimeout(() => {
      stage.style.setProperty('--none', 0);
      cur = null;
      if (!closed) then();
    }, time);
  }
  const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

  stage.addEventListener('pointerdown', (e) => {
    if (drag) { drag = null; reset(); } // 上一次没收到松手，或者又放下一根手指：都不算
    const i = cards.findIndex((c) => c.contains(e.target));
    if (i < 0 || e.button !== 0 || !cur || cur.done) return;
    drag = { i, x: e.clientX, y: e.clientY, id: e.pointerId, axis: '' };
    stage.classList.add('dragging');
    cards.forEach((c, k) => c.classList.toggle('held', k === i));
  });
  addEventListener('pointermove', onMove);
  function onMove(e) {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    if (!drag.axis) {
      if (Math.hypot(dx, dy) < 6) return;
      drag.axis = Math.abs(dx) > Math.abs(dy) ? 'x' : 'y'; // 上下划的不算
    }
    if (drag.axis === 'x') move(dx, dy);
  }
  addEventListener('pointerup', onUp);
  function onUp(e) {
    if (!drag || e.pointerId !== drag.id) return;
    stage.classList.remove('dragging');
    const { i, axis, x } = drag;
    const did = axis === 'x' && cur && !cur.done ? judge(e.clientX - x, cards[i].offsetWidth) : null;
    if (did === null) reset(); else choose(did && i + 1);
    drag = null;
  }
  addEventListener('pointercancel', onCancel);
  function onCancel(e) {
    if (!drag || e.pointerId !== drag.id) return;
    stage.classList.remove('dragging');
    drag = null;
    reset();
  }

  // ---------- 第一次用先练两对 ----------

  function teach() {
    ask.textContent = lesson === 0 ? (touch ? '练习：在喜欢的图上向右滑' : '练习：按住喜欢的图，向右拖')
      : touch ? '练习：两张都不喜欢时，在任意一张上向左滑' : '练习：两张都不喜欢时，按住任意一张向左拖';
    if (cur?.lesson === lesson) return;
    const [a, b] = ['a', 'b'].map((k) => { const img = new Image(); img.src = LESSONS[lesson][k]; img.alt = ''; img.draggable = false; return img; });
    const now = lesson;
    Promise.all([a, b].map((x) => x.decode().catch(() => {}))).then(() => {
      if (closed || lesson !== now || cur?.lesson === now) return;
      place({ id: '', lesson: now, a: { img: a }, b: { img: b } }, 300);
    });
  }

  const onOnline = () => sync();
  addEventListener('online', onOnline);
  document.addEventListener('visibilitychange', onSee);
  function onSee() { if (!document.hidden) sync(); }

  show();
  sync();
  return {
    close() {
      closed = true;
      clearTimeout(timer);
      flush();
      watcher.disconnect();
      removeEventListener('pointermove', onMove);
      removeEventListener('pointerup', onUp);
      removeEventListener('pointercancel', onCancel);
      removeEventListener('online', onOnline);
      document.removeEventListener('visibilitychange', onSee);
    },
  };
}

// ---------- 榜单 ----------

const RATE_KINDS = [['head', '人像'], ['mood', '氛围'], ['body', '全身']];
const KIND_SLOT = { head: 'headFront', mood: 'mood', body: 'bodyTurn' }; // 每一类评的是哪个图位
const rateView = { kind: 'head', style: '写实', gender: '女' };
const showScore = (n) => n.toFixed(2);
const trialTag = (c) => (c.status === '暂定' ? '<i class="trial" title="评的人还不够多，分数可能会变">暂定</i>' : '');

// rankRows 列出一个池的名次。cells(l) 返回一套造型的 { head, mood, body }。几套造型用同一张头部、同一张全身图，只列最早的那套
function rankRows(looks, byId, v, cells) {
  const slot = KIND_SLOT[v.kind];
  const rows = looks.flatMap((l) => {
    const a = byId.get(l.asset), c = cells(l)?.[v.kind];
    return a && c && l.rated && a.style === v.style && a.gender === v.gender && l.files[slot].length ? [{ a, l, c, file: l.files[slot][0] }] : [];
  }).sort((x, y) => x.c.rank - y.c.rank || x.l.created - y.l.created);
  return v.kind !== 'mood' ? rows.filter((x, i) => rows.findIndex((y) => y.a === x.a && y.file.hash === x.file.hash) === i) : rows;
}

// rankPage 是一张榜。link 返回一行点开去哪里
function rankPage(rows, note, link, count) {
  return `<div class="rank-tools">${choice('类型', 'rank-kind', rateView.kind, RATE_KINDS)}${choice('画风', 'rank-style', rateView.style, STYLES.map((s) => [s, s]))}${choice('性别', 'rank-gender', rateView.gender, [['女', '女'], ['男', '男']])}</div>
    ${rows.length ? `<ol class="ranks ${rateView.kind}">${rows.map(({ a, l, c, file }) => `<li data-key="${l.id}"><a href="${link(a, l)}"><b class="rank-no">${c.rank}</b>
      <img src="${`/api/library/thumb/${file.thumb}`}" alt="" loading="lazy" decoding="async"><span class="rank-name">${esc(a.name)}${count(a) > 1 ? `<small>${esc(l.name)}</small>` : ''}</span>
      <span class="rank-score">${trialTag(c)}<b>${showScore(c.score)}</b></span></a></li>`).join('')}</ol>` : `<div class="empty" data-key="none"><p>${note}</p></div>`}`;
}
const rankActs = (paint) => ({
  'rank-kind': (el) => { rateView.kind = el.dataset.value; paint(); },
  'rank-style': (el) => { rateView.style = el.dataset.value; paint(); },
  'rank-gender': (el) => { rateView.gender = el.dataset.value; paint(); },
});
