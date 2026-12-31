'use strict';

// 切图：在新建窗口的左边，或者看大图时点「切图」打开（cutDialog）。放一张图进来，点上边、左边的「+」加裁切线，拖动调位置，右键删除；裁成几块以后，把图块拖进图位。
// 裁好还能接着裁，每一块各有各的线。只按原来的像素切开，存成 PNG，不缩放、不压缩、不改颜色。

const CUT_RAIL = 24; // 放「+」的边
const CUT_GAP = 10;  // 图块之间空多少
const CUT_MIN = 8;   // 一块最少这么宽，原图的像素
const SNAP = 9;      // 离分界线多近时吸过去，屏幕上的像素
let cutSeq = 0;

// findDividers 找出一块图里从头到尾的分界线：这里大半的行颜色都变了，而且比旁边明显，不然只是画面本身的纹理。
// 返回 { a, b }：平时 a、b 一样，就在这里切开；两条挨得近、中间是一条细线或者纯色的缝时合成一条，裁的时候不要它。
// line(i, n) 取第 i 行（一共取 n 行）的像素，size 是一行有几个
function findDividers(line, size, n) {
  const rows = Array.from({ length: n }, (_, i) => line(i, n));
  const hits = new Float32Array(size + 1), power = new Float32Array(size + 1); // 有多少行在变、变得多厉害
  for (const px of rows) {
    for (let k = 2, p = 8; k < size - 1; k++, p += 4) {
      const far = Math.max(Math.abs(px[p - 8] - px[p + 4]), Math.abs(px[p - 7] - px[p + 5]), Math.abs(px[p - 6] - px[p + 6]));
      const near = Math.max(Math.abs(px[p - 4] - px[p]), Math.abs(px[p - 3] - px[p + 1]), Math.abs(px[p - 2] - px[p + 2]));
      if (far > 7 || near > 7) hits[k] += 1; // 也隔着两个像素比，压缩过的图边上是糊的
      power[k] += near;
    }
  }
  const edge = Math.max(CUT_MIN, Math.ceil(size * 0.03));
  const around = (all, k) => { // 旁边平时是多少
    const list = [];
    for (let d = 5; d <= 14; d++) for (const x of [k - d, k + d]) if (x > 1 && x < size - 1) list.push(all[x]);
    return list.sort((x, y) => x - y)[list.length >> 1] ?? 0;
  };
  const steps = []; // 一处变化，占着 from 到 to，at 是变得最厉害的地方
  for (let k = edge; k <= size - edge; k++) {
    if (hits[k] < n * 0.6 || (hits[k] - around(hits, k) < n * 0.3 && power[k] < around(power, k) * 3)) continue;
    const last = steps.at(-1);
    if (last && k - last.to <= 2) { last.to = k; if (power[k] > power[last.at]) last.at = k; } else steps.push({ from: k, to: k, at: k });
  }
  const plain = (from, to) => { // 从头到尾是同一种颜色
    const mid = (from + to) >> 1, cells = rows.map((px) => [0, 1, 2].map((c) => px[mid * 4 + c]));
    const usual = [0, 1, 2].map((c) => cells.map((x) => x[c]).sort((x, y) => x - y)[n >> 1]);
    return cells.filter((x) => x.every((v, c) => Math.abs(v - usual[c]) <= 14)).length >= n * 0.95;
  };
  const found = [];
  for (let i = 0; i < steps.length; i++) {
    const x = steps[i], y = steps[i + 1];
    const thin = x.to - x.from - 2; // 细线有多宽：一条干净的边正好占三格，去掉两头就是 0
    if (y && y.at - x.at <= Math.max(6, size * 0.03) && plain(x.at, y.at)) { found.push({ a: x.at, b: y.at }); i++; } else if (thin > 0 && (thin <= 3 || plain(x.from, x.to))) found.push({ a: x.from + 1, b: x.to - 1 }); else found.push({ a: x.at, b: x.at });
  }
  return found;
}

// segments 把一条边按裁切线分段，分界线里的空隙不要
function segments(lines, size) {
  const out = [];
  let from = 0;
  for (const { a, b } of [...lines].sort((x, y) => x.at - y.at)) { out.push([from, a]); from = b; }
  return [...out, [from, size]].filter(([a, b]) => b > a);
}

const newLeaf = (x, y, w, h) => ({ id: `k${++cutSeq}`, x, y, w, h, lines: { x: [], y: [] }, found: {}, rows: null, file: null, used: false });
const leavesOf = (node) => (node.rows ? node.rows.flat().flatMap(leavesOf) : [node]);
// splitLeaf 按裁切线把一块分成几行几列
function splitLeaf(leaf) {
  leaf.rows = segments(leaf.lines.y, leaf.h).map(([y1, y2]) => segments(leaf.lines.x, leaf.w).map(([x1, x2]) => newLeaf(leaf.x + x1, leaf.y + y1, x2 - x1, y2 - y1)));
}

// makeCutter 管切图那一块。paint 重画窗口；fixed 是只切这一张：不能换图，也不能单独关掉这一块
function makeCutter(paint, fixed = false) {
  const c = { open: fixed, img: null, raw: null, url: '', base: '', root: null, adding: true, busy: '', error: '', space: 'srgb', work: null };
  let box = null, drag = null;
  const find = (id) => leavesOf(c.root).find((x) => x.id === id);
  const sizeOf = (leaf, axis) => (axis === 'x' ? leaf.w : leaf.h);

  // dividers 是这一块里清晰的分界线，第一次用到时才找
  const dividers = (leaf, axis) => {
    if (!c.work) return [];
    return leaf.found[axis] ??= axis === 'x'
      ? findDividers((i, n) => c.work.getImageData(leaf.x, leaf.y + Math.floor(((i + 0.5) * leaf.h) / n), leaf.w, 1).data, leaf.w, Math.min(160, leaf.h))
      : findDividers((i, n) => c.work.getImageData(leaf.x + Math.floor(((i + 0.5) * leaf.w) / n), leaf.y, 1, leaf.h).data, leaf.h, Math.min(160, leaf.w));
  };
  // lineAt 是放在 at 这里的一条线，旁边有分界线时吸过去。near 是吸多远，原图的像素
  const lineAt = (leaf, axis, at, near) => {
    const best = dividers(leaf, axis).map((d) => ({ ...d, at: (d.a + d.b) / 2 })).sort((x, y) => Math.abs(x.at - at) - Math.abs(y.at - at))[0];
    if (best && Math.abs(best.at - at) <= near) return { ...best, snapped: true };
    const k = Math.round(Math.min(sizeOf(leaf, axis) - CUT_MIN, Math.max(CUT_MIN, at)));
    return { at: k, a: k, b: k, snapped: false };
  };
  const free = (leaf, axis, line, except) => leaf.lines[axis].every((x) => x === except || Math.abs(x.at - line.at) >= CUT_MIN);
  // rest 是「+」平时停在哪：还没用上的分界线，没有就在中间
  const rest = (leaf, axis) => (dividers(leaf, axis).map((d) => (d.a + d.b) / 2).find((at) => free(leaf, axis, { at })) ?? sizeOf(leaf, axis) / 2) / sizeOf(leaf, axis);
  const scale = () => Number(box?.querySelector('.cut-stage')?.style.getPropertyValue('--s')) || 1;

  async function load(file) {
    if (file.type && !IMAGE_ACCEPT.split(',').includes(file.type)) { c.error = '请选择 JPG、PNG、WebP 或 GIF 图片'; paint(); return; }
    reset();
    Object.assign(c, { busy: '正在打开…', error: '' });
    paint();
    const url = URL.createObjectURL(file);
    try {
      const img = new Image();
      img.src = url;
      await img.decode();
      const w = img.naturalWidth, h = img.naturalHeight;
      const canvas = Object.assign(document.createElement('canvas'), { width: w, height: h });
      const work = w * h <= 80e6 ? canvas.getContext('2d', { willReadFrequently: true }) : null; // 太大的不找分界线，免得占满内存
      work?.drawImage(img, 0, 0);
      Object.assign(c, { img, url, base: file.name.replace(/\.[^.]*$/, ''), root: newLeaf(0, 0, w, h), adding: true, work, ...await colorsOf(file, work, w, h) });
    } catch {
      URL.revokeObjectURL(url);
      c.error = '这张图打不开，请换一张';
    }
    c.busy = '';
    paint();
  }
  // colorsOf 看图里有没有带着别的色域：照原样解码和按颜色转换以后不一样的就是带着，切的时候用更宽的色域，颜色才不会变。
  // 一样的就从照原样解码的 raw 里切，免得转换时每个颜色差那么一点
  async function colorsOf(file, work, W, H) {
    if (!work) return { space: 'srgb' };
    try {
      const raw = await createImageBitmap(file, { colorSpaceConversion: 'none' });
      const w = Math.min(64, W), h = Math.min(64, H), x = (W - w) >> 1, y = (H - h) >> 1;
      const small = Object.assign(document.createElement('canvas'), { width: w, height: h }).getContext('2d');
      small.drawImage(raw, x, y, w, h, 0, 0, w, h);
      const a = small.getImageData(0, 0, w, h).data, b = work.getImageData(x, y, w, h).data;
      if (raw.width === W && raw.height === H && a.every((v, i) => Math.abs(v - b[i]) <= 2)) return { space: 'srgb', raw };
      raw.close();
      return { space: 'display-p3' };
    } catch { return { space: 'srgb' }; }
  }
  function reset() {
    if (c.url) URL.revokeObjectURL(c.url);
    c.raw?.close();
    Object.assign(c, { img: null, raw: null, url: '', root: null, work: null, busy: '', error: '' });
  }

  // save 把一块切出来，像素照搬，存成不压缩画质的 PNG
  async function save(leaf, n) {
    const canvas = Object.assign(document.createElement('canvas'), { width: leaf.w, height: leaf.h });
    const g = canvas.getContext('2d', { colorSpace: c.space });
    g.imageSmoothingEnabled = false;
    g.drawImage(c.raw ?? c.img, leaf.x, leaf.y, leaf.w, leaf.h, 0, 0, leaf.w, leaf.h);
    const blob = await new Promise((ok) => { canvas.toBlob(ok, 'image/png'); });
    if (!blob) throw new Error('这一块太大，切不出来');
    leaf.file = new File([blob], `${c.base}_${n}.png`, { type: 'image/png' });
  }
  async function cut() {
    if (c.busy) return;
    for (const leaf of leavesOf(c.root)) if (leaf.lines.x.length || leaf.lines.y.length) splitLeaf(leaf);
    c.adding = false;
    c.busy = '正在裁切…';
    paint();
    const root = c.root;
    try {
      for (const [i, leaf] of leavesOf(root).entries()) if (!leaf.file && c.root === root) await save(leaf, i + 1);
    } catch (e) { c.error = e.message; }
    c.busy = '';
    paint();
  }

  const percent = (n) => `${Math.round(n * 1e5) / 1e3}%`;
  const px = (n) => `calc(var(--s) * ${n}px)`;
  function leafView(leaf) {
    const rail = (axis, text) => { const at = percent(rest(leaf, axis)); return `<button type="button" class="cut-rail ${axis}" data-act="cut-add" data-leaf="${leaf.id}" data-axis="${axis}" data-rest="${at}" style="--at:${at}" title="${text}" aria-label="${text}"><span>${ico('plus', 14)}</span></button>`; };
    const lines = (axis) => leaf.lines[axis].map((l, i) => `<div class="cut-line ${axis}${l.snapped ? ' snapped' : ''}" tabindex="0" role="separator" aria-label="裁切线，拖动调位置，右键删除" data-leaf="${leaf.id}" data-axis="${axis}" data-i="${i}" style="${axis === 'x' ? 'left' : 'top'}:${percent(l.at / sizeOf(leaf, axis))}"></div>`).join('');
    const clean = !leaf.lines.x.length && !leaf.lines.y.length;
    return `<div class="cut-leaf${c.adding ? ' adding' : ''}${leaf.used ? ' used' : ''}" data-key="${leaf.id}">${c.adding ? rail('x', '点一下，加一条竖的裁切线') + rail('y', '点一下，加一条横的裁切线') : ''}
      <div class="cut-pic" data-key="pic" data-leaf="${leaf.id}"${leaf.file && clean ? ' draggable="true" title="拖到右边的图位里"' : ''} style="width:${px(leaf.w)};height:${px(leaf.h)};background-image:url(${c.url});background-size:${px(c.root.w)} ${px(c.root.h)};background-position:${px(-leaf.x)} ${px(-leaf.y)}">${lines('x')}${lines('y')}${leaf.used ? `<i>${ico('check', 16)}已放</i>` : ''}</div></div>`;
  }
  const nodeView = (node) => (node.rows ? `<div class="cut-grid" data-key="${node.id}">${node.rows.map((row, i) => `<div class="cut-row" data-key="r${i}">${row.map(nodeView).join('')}</div>`).join('')}</div>` : leafView(node));
  // spare 是图块以外占掉的宽高：「+」的边和图块之间的空
  const spare = (node) => {
    if (!node.rows) return c.adding ? { x: CUT_RAIL, y: CUT_RAIL } : { x: 0, y: 0 };
    const rows = node.rows.map((row) => row.map(spare)), sum = (list, n) => list.reduce((a, b) => a + b, 0) + (n - 1) * CUT_GAP;
    return { x: Math.max(...rows.map((r) => sum(r.map((s) => s.x), r.length))), y: sum(rows.map((r) => Math.max(...r.map((s) => s.y))), rows.length) };
  };

  return {
    c, load,
    cutting: () => !!c.root && (!!c.root.rows || c.root.lines.x.length + c.root.lines.y.length > 0), // 动过手了
    toggle() { c.open = !c.open; if (!c.open) reset(); paint(); },
    close() { c.open = false; reset(); },
    view(busy) {
      if (!c.open) return '';
      const some = c.root && leavesOf(c.root).some((l) => l.lines.x.length || l.lines.y.length), many = !!c.root?.rows, off = attr(busy || c.busy, 'disabled');
      return `<section class="pane cut-pane" data-key="cut-pane" aria-label="切图"><header><h2>切图</h2>${fixed ? '' : `<button type="button" class="icon-btn" data-act="cut-open" aria-label="关闭切图">${ico('x', 20)}</button>`}</header>
        <div class="body">${c.error ? `<p class="error" role="alert">${esc(c.error)}</p>` : ''}
          ${c.root ? `<p class="image-hint">${c.adding ? '点上边、左边的「+」加裁切线。拖动调位置，右键删除。' : '把图块拖到右边的图位里。'}</p>
            <div class="cut-stage" data-key="stage">${nodeView(c.root)}</div>`
    : fixed ? `<p class="dim">${c.busy}</p>` : dropZone('cut', { accept: IMAGE_ACCEPT, label: '选一张要切的图', cls: 'cut-empty', disabled: !!c.busy }, `${ico('scissors', 34)}<span>${c.busy || '<b>点击上传</b> 或拖入要切的图'}</span>`)}</div>
        <footer>${c.root ? `${fixed ? '' : btn('image', '换图', `data-act="cut-new" title="换一张图来切，已经放好的不受影响"${off}`, 'quiet')}${many ? btn('undo', '重来', `data-act="cut-redo" title="回到没切过的整张图"${off}`, 'quiet') : ''}<span class="grow dim" role="status">${c.busy}</span>
          ${c.adding ? btn('scissors', '裁切', `data-act="cut-go" title="按裁切线切开"${attr(busy || c.busy || !some, 'disabled')}`, 'primary') : btn('scissors', '继续裁切', `data-act="cut-more" title="接着切这些图块"${off}`)}` : ''}</footer></section>`;
    },
    // fit 定显示的大小，每次画完、窗口变了大小以后叫
    fit(el) {
      const stage = el.querySelector('.cut-stage');
      if (!stage) return;
      const s = spare(c.root), w = stage.parentElement.clientWidth - 40, h = Math.max(220, innerHeight - 250);
      stage.style.setProperty('--s', Math.max(0.01, Math.min(1, (w - s.x) / c.root.w, (h - s.y) / c.root.h)));
    },
    acts: {
      'cut-new'() { reset(); paint(); },
      'cut-redo'() { c.root = newLeaf(0, 0, c.root.w, c.root.h); c.adding = true; paint(); },
      'cut-go': cut,
      'cut-more'() { c.adding = true; paint(); },
      'cut-add'(el) {
        const leaf = find(el.dataset.leaf), { axis } = el.dataset;
        const line = lineAt(leaf, axis, (parseFloat(el.style.getPropertyValue('--at')) / 100) * sizeOf(leaf, axis), SNAP / scale());
        if (free(leaf, axis, line)) leaf.lines[axis].push(line);
        paint();
      },
    },
    // bind 接上拖动、右键这些，窗口打开后叫一次
    bind(el) {
      box = el;
      const lineOf = (t) => { const x = t.closest?.('.cut-line'); return x && { x, leaf: find(x.dataset.leaf), axis: x.dataset.axis, i: Number(x.dataset.i) }; };
      const place = ({ x, leaf, axis, i }, at, near) => {
        const old = leaf.lines[axis][i], line = lineAt(leaf, axis, at, near);
        if (!free(leaf, axis, line, old)) return;
        leaf.lines[axis][i] = line;
        x.style[axis === 'x' ? 'left' : 'top'] = percent(line.at / sizeOf(leaf, axis));
        x.classList.toggle('snapped', line.snapped);
      };
      const drop = ({ leaf, axis, i }) => { leaf.lines[axis].splice(i, 1); paint(); };
      const along = (e, node, axis) => { const r = node.getBoundingClientRect(); return axis === 'x' ? (e.clientX - r.left) / r.width : (e.clientY - r.top) / r.height; };
      el.addEventListener('pointerdown', (e) => {
        const l = !e.button && lineOf(e.target);
        if (!l) return;
        drag = l;
        l.x.setPointerCapture(e.pointerId);
        l.x.focus();
        e.preventDefault();
      });
      el.addEventListener('pointermove', (e) => {
        if (drag) { place(drag, along(e, drag.x.parentElement, drag.axis) * sizeOf(drag.leaf, drag.axis), SNAP / scale()); return; }
        const rail = e.target.closest?.('.cut-rail');
        if (!rail) return;
        const leaf = find(rail.dataset.leaf), { axis } = rail.dataset, all = sizeOf(leaf, axis);
        rail.style.setProperty('--at', percent(lineAt(leaf, axis, along(e, rail, axis) * all, SNAP / scale()).at / all)); // 「+」跟着鼠标，到分界线附近吸过去
      });
      el.addEventListener('pointerout', (e) => { const rail = e.target.closest?.('.cut-rail'); if (rail && !rail.contains(e.relatedTarget)) rail.style.setProperty('--at', rail.dataset.rest); });
      for (const name of ['pointerup', 'pointercancel']) el.addEventListener(name, () => { if (drag) { drag = null; paint(); } });
      el.addEventListener('contextmenu', (e) => { const l = lineOf(e.target); if (l) { e.preventDefault(); drag = null; drop(l); } });
      el.addEventListener('keydown', (e) => { // 键盘也能调：方向键一次一个像素，按住 Shift 十个
        const l = lineOf(e.target), step = { ArrowLeft: ['x', -1], ArrowRight: ['x', 1], ArrowUp: ['y', -1], ArrowDown: ['y', 1] }[e.key];
        if (!l) return;
        if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); drop(l); } else if (step?.[0] === l.axis) { e.preventDefault(); place(l, l.leaf.lines[l.axis][l.i].at + step[1] * (e.shiftKey ? 10 : 1), 0); }
      });
      el.addEventListener('dragstart', (e) => {
        const node = e.target.closest?.('.cut-pic[draggable]');
        const leaf = node && find(node.dataset.leaf);
        if (!leaf?.file) return;
        carried = { file: leaf.file, done() { leaf.used = true; paint(); } };
        e.dataTransfer.effectAllowed = 'copy';
        e.dataTransfer.setData('text/plain', leaf.file.name);
      });
      el.addEventListener('dragend', () => { carried = null; lightZone(null); });
      const watch = new ResizeObserver(() => this.fit(el));
      watch.observe(document.documentElement);
      return () => watch.disconnect();
    },
  };
}

// ---------- 看大图时切图 ----------

// afterCut 算出保存以后一套造型的图。put 是放进这套的 [{ slot, file }]，gone 是要拿掉的那张的哈希
function afterCut(files, put, gone = '') {
  const next = Object.fromEntries(SLOTS.map(({ key }) => [key, files[key].filter((f) => f.hash !== gone)]));
  for (const { slot, file } of put) next[slot] = slot === 'mood' ? uniqueFiles([...next.mood, file]) : [file];
  return next;
}
const hasMain = (files) => MAIN_SLOTS.some((s) => files[s].length > 0);

// cutDialog 切一套造型里的一张图（用户定的）：左边切，右边是这项资产的全部造型和新造型，图块拖进哪套的图位，保存以后就放在哪套。
// 保存以前什么都没改。认出来是拼图的，保存时默认把原来这张从造型里拿掉
function cutDialog(id, hash, done) {
  const from = S.lookById.get(id), slot = SLOTS.find((s) => from.files[s.key].some((f) => f.hash === hash)).key;
  const source = from.files[slot].find((f) => f.hash === hash), asset = from.asset;
  let items = [], news = [{ key: 'new1', name: '' }], seq = 1, drop = false, asked = false, step = '';
  const looks = () => { const all = S.looksOf(asset).filter((l) => l.canEdit).sort((x, y) => x.created - y.created); return [...all.filter((l) => l.id === id), ...all.filter((l) => l.id !== id)]; };
  const at = (look, key) => items.filter((x) => x.look === look && x.slot === key);
  const forget = (gone) => { for (const x of items) if (gone(x)) URL.revokeObjectURL(x.url); items = items.filter((x) => !gone(x)); };
  const replaced = () => slot !== 'mood' && at(id, slot).length > 0; // 这个图位放了新的，原来那张本来就换掉了

  // cell 是一个图位：放了新图的显示新图，不然显示原来的，空的显示虚线框
  const cell = (look, key, old) => {
    const put = at(look, key), x = key === 'mood' ? null : put[0], name = slotName(key), last = old.at(-1), mine = old.some((f) => f.hash === hash);
    const zone = dropZone('put', { accept: IMAGE_ACCEPT, multiple: key === 'mood', label: `放进${name}`, cls: x ? 'filled' : last ? 'kept' : '', arg: `${look}/${key}` },
      x ? `<img src="${x.url}" alt="">` : last && key !== 'mood' ? pic(last, name) : ico(slotIcon(key), 22));
    if (SLOTS.find((s) => s.key === key).old) return `<div class="put-cell" data-key="${key}"><div class="drop kept"><span class="hit">${pic(last, name)}</span></div><b>${name}</b><small>${mine ? '原来这张' : '已有'}</small></div>`;
    const note = x ? (last ? '换掉旧图' : '新放的') : mine ? '原来这张' : key === 'mood' ? (old.length ? `已有 ${old.length} 张` : '') : last ? '已有' : '';
    return `<div class="put-cell" data-key="${key}">${zone}${x ? takeBack(x, name) : ''}<b>${name}</b><small>${note}</small></div>
      ${key === 'mood' ? put.map((m) => `<div class="put-cell" data-key="${m.key}"><div class="drop filled"><span class="hit"><img src="${m.url}" alt=""></span></div>${takeBack(m, name)}<b>${name}</b><small>新放的</small></div>`).join('') : ''}`;
  };
  const takeBack = (x, name) => `<button type="button" class="remove-file" data-act="put-back" data-key="back" data-file="${x.key}" title="拿掉刚放的这张" aria-label="拿掉${name}">${ico('x', 14)}</button>`;
  const block = (key, head, files) => `<section class="put-look" data-key="${key}">${head}<div class="put-cells">${SLOTS.filter((s) => !s.old || files?.[s.key].length).map((s) => cell(key, s.key, files?.[s.key] ?? [])).join('')}</div></section>`;

  function view(d) {
    const all = looks();
    if (!all.some((l) => l.id === id)) return ''; // 这套造型刚被删了
    const off = attr(d.busy, 'disabled');
    return `${cutter.view(d.busy)}<form data-form="cut-save" novalidate data-key="form"><section class="pane main-pane" data-key="main-pane">
      <header><h2>${esc(S.byId.get(asset).name)} 的造型</h2><button type="button" class="icon-btn" data-act="close" aria-label="关闭"${off}>${ico('x', 20)}</button></header>
      <div class="body"><fieldset${off}>${all.map((l) => block(l.id, `<h3>${esc(l.name)}</h3>`, l.files)).join('')}
        ${news.map((n) => block(n.key, `<div class="put-new"><h3>新造型</h3><input name="${n.key}" data-input="new-look" value="${esc(n.name)}" maxlength="${MAX_LOOK_NAME}" autocomplete="off" placeholder="造型名，如 红色礼服" aria-label="新造型的名字"></div>`)).join('')}
        ${btn('plus', '新增', 'data-act="more-look" title="再加一套新造型"', 'quiet')}</fieldset></div>
      <footer>${d.error ? `<p class="error" role="alert" data-key="error">${esc(d.error)}</p>` : ''}
        <label class="check" title="保存后，「${esc(from.name)}」里不再留着切之前的这张图"><input type="checkbox" data-live data-input="drop-source"${attr(drop || replaced(), 'checked')}${attr(d.busy || replaced(), 'disabled')}>移除原来这张图</label>
        <span class="spacer"></span><small class="dim" role="status">${step}</small>${submitBtn(d, 'check', '保存', 'title="放进各套造型，马上同步给所有人"', { off: !items.length })}</footer></section></form>`;
  }

  // plan 是保存时要改的：每套造型以后的图。原来那套放最后，前面没存成时原图还在
  function plan() {
    const put = (look) => items.filter((x) => x.look === look).map((x) => ({ slot: x.slot, file: x.done ?? { hash: x.key } }));
    const list = [...news.map((n) => ({ key: n.key, name: n.name.trim(), fresh: true, files: afterCut(Object.fromEntries(SLOTS.map((s) => [s.key, []])), put(n.key)) })),
      ...looks().reverse().map((l) => ({ key: l.id, name: l.name, look: l, files: afterCut(l.files, put(l.id), l.id === id && drop ? hash : '') }))];
    return list.filter((x) => items.some((i) => i.look === x.key) || (x.key === id && drop));
  }
  async function save(values, d) {
    const list = plan();
    const bad = list.find((x) => !hasMain(x.files)), blank = list.find((x) => x.fresh && !x.name);
    if (blank) d.error = '请填写新造型的名字';
    else if (bad) d.error = `「${bad.name}」要有一张头部正视图或氛围图`;
    if (blank || bad) { d.paint(); return; }
    const total = items.reduce((n, x) => n + x.file.size, 0), names = list.filter((x) => x.fresh || items.some((i) => i.look === x.key)).map((x) => `「${x.name}」`);
    d.error = '';
    const saved = await d.run(async () => {
      const say = (text) => { step = text; d.paint(); };
      say('上传中…');
      await stageAll(items, (n) => say(n < total ? `上传 ${Math.round((100 * n) / total)}%` : '保存中…'));
      for (const x of plan()) { // 传完再算一遍：这时才有传上去的图，别人也可能刚改过
        if (x.fresh) await post('/api/library/looks', { asset, name: x.name, tags: [], files: x.files }); else await saveLook(x.look, { files: x.files });
        forget((i) => i.look === x.key); // 存好的不再存第二遍
        news = news.filter((n) => n.key !== x.key);
      }
    }, `已放进${names.join('')}`);
    step = '';
    if (!saved) { d.paint(); return; }
    d.close();
    done?.();
  }

  let unbind = null;
  const cutter = makeCutter(() => d.paint(), true);
  const d = openDialog({
    title: '切图',
    bare: true,
    cls: 'create-dialog cut-dialog',
    view,
    painted: (x) => cutter.fit(x.el),
    dirty: () => items.length > 0 || cutter.cutting(),
    forms: { 'cut-save': (values) => save(values, d) },
    inputs: {
      'new-look'(el) { news.find((n) => n.key === el.name).name = el.value; d.error = ''; },
      'drop-source'(el) { drop = el.checked; asked = true; d.error = ''; d.paint(); },
    },
    acts: {
      ...cutter.acts,
      'more-look'() { news.push({ key: `new${++seq}`, name: '' }); d.paint(); },
      'put-back'(el) { forget((x) => x.key === el.dataset.file); d.paint(); },
    },
    drops: {
      put(files, arg) {
        const [look, key] = arg.split('/');
        if (key !== 'mood') forget((x) => x.look === look && x.slot === key);
        for (const file of key === 'mood' ? files : files.slice(0, 1)) {
          if (file.size > MAX_FILE_MB << 20) d.error = `「${file.name}」超过 ${MAX_FILE_MB} MB`;
          else { d.error = ''; items.push({ key: `p${++stagedSeq}`, look, slot: key, file, kind: 'image', url: URL.createObjectURL(file) }); }
        }
        d.paint();
      },
    },
    closed() { forget(() => true); cutter.close(); unbind?.(); },
  });
  if (!d.open) return;
  unbind = cutter.bind(d.el);
  (async () => {
    cutter.c.busy = '正在打开原图…';
    d.paint();
    try {
      const res = await fetch(fileUrl(source));
      if (!res.ok) throw new Error();
      const blob = await res.blob(), file = new File([blob], source.name || `${from.name}.png`, { type: source.mime || blob.type });
      if (!d.open) return;
      await cutter.load(file);
      const kind = await sightOf(file);
      if (kind === 'collage' && !asked) { drop = true; d.paint(); }
    } catch { Object.assign(cutter.c, { busy: '', error: '存着原图的电脑都不在线，现在切不了' }); d.paint(); }
  })();
}
acts['cut-image'] = ({ dataset: d }) => cutDialog(d.look, d.hash);
