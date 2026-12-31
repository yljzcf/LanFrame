'use strict';

// 小工具：请求、图标、局部重画、窗口、提示、选文件、选文件夹。

const $ = (s, el = document) => el.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

// ---------- 请求 ----------

const OFFLINE = '连不上程序，请确认它还开着，再试一次';
// 程序自己的错误都是中文，直接给用户看。没有中文的是标准库的默认回应，不拿给用户看
const readable = (text) => (/[\u4e00-\u9fff]/.test(text) ? text.trim() : '没有成功，请刷新页面再试');

async function api(path, opts = {}) {
  let r, text;
  try {
    r = await fetch(path, { ...opts, headers: { 'X-LanFrame': '1', ...opts.headers } });
    text = await r.text();
  } catch { throw new Error(OFFLINE); }
  if (!r.ok) throw Object.assign(new Error(readable(text)), { status: r.status });
  return text ? JSON.parse(text) : null;
}
const post = (path, body) => api(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body ?? {}) });

// stageFile 上传一个图片（image）或音频（audio），返回程序认得的 File，提交时放进资料里。fetch 看不到上传进度，所以用 XMLHttpRequest
function stageFile(file, kind, onProgress, signal) {
  return new Promise((done, fail) => {
    const x = new XMLHttpRequest();
    x.open('POST', `/api/library/stage?${new URLSearchParams({ kind, name: file.name })}`);
    x.setRequestHeader('X-LanFrame', '1');
    x.upload.onprogress = (e) => onProgress?.(e.loaded);
    x.onerror = () => fail(new Error('上传中断，请确认程序还开着，再试一次'));
    x.onabort = () => fail(new Error('已停止'));
    x.onload = () => {
      if (x.status !== 200) fail(new Error(readable(x.responseText)));
      else done(JSON.parse(x.responseText));
    };
    signal?.addEventListener('abort', () => x.abort());
    if (signal?.aborted) fail(new Error('已停止')); else x.send(file);
  });
}

// stageAll 一次传几张。items 是 { file, kind }，传好的记在 item.done 里，失败以后再试不用重传。progress 收到的是一共传了多少字节
const UPLOADERS = 3;
async function stageAll(items, progress, signal) {
  const sent = items.map((x) => (x.done ? x.file.size : 0));
  const tell = () => progress?.(sent.reduce((a, b) => a + b, 0));
  const queue = items.map((x, i) => [x, i]).filter(([x]) => !x.done);
  const stop = new AbortController();
  signal?.addEventListener('abort', () => stop.abort());
  if (signal?.aborted) stop.abort();
  await Promise.all(Array.from({ length: UPLOADERS }, async () => {
    for (let next; (next = queue.shift());) {
      const [x, i] = next;
      try {
        x.done = await stageFile(x.file, x.kind, (n) => { sent[i] = Math.min(n, x.file.size); tell(); }, stop.signal);
      } catch (e) { queue.length = 0; stop.abort(); throw e; }
      sent[i] = x.file.size;
      tell();
    }
  }));
  return items.map((x) => x.done);
}

// ---------- 显示 ----------

const ico = (name, size = 18) => `<svg class="ico" width="${size}" height="${size}" viewBox="0 0 24 24" aria-hidden="true"><use href="#i-${name}"></use></svg>`;
const attr = (on, name) => (on ? ` ${name}` : '');
// 操作按钮统一是图标加两个字，对象和影响写在旁边，细节写在 title 里。cls：primary、danger、quiet
const btn = (icon, text, attrs = '', cls = '') => `<button type="button" class="btn${cls && ` ${cls}`}" ${attrs}>${ico(icon, 15)}<span>${text}</span></button>`;
const pad2 = (n) => String(n).padStart(2, '0');
function when(ms) {
  const d = new Date(ms);
  return ms ? `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}` : '';
}
const mb = (n) => (n >= 1048576 ? `${(n / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`);
// 磁盘空间按 1000 进位，和访达里看到的一致
function space(n) {
  const units = ['字节', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++; }
  return `${n.toFixed(i > 1 && n < 100 ? 1 : 0)} ${units[i]}`;
}

// patch 把 el 里面改成 html 的样子，已有的元素能留就留：正在填的内容、焦点、滚动位置、正在放的声音都不会丢。
//   data-key   同一层里换了顺序、前后多了少了东西，也认得出是同一个
//   data-live  输入框、下拉框、勾选框的值跟着 html 走。不写的只有初始值，之后归用户
//   data-own   里面由别处管，不碰
const painted = new WeakMap();
function patch(el, html) {
  if (painted.get(el) === html) {
    el.querySelectorAll('[data-live]').forEach(syncLive);
    return;
  }
  painted.set(el, html);
  const t = document.createElement('template');
  t.innerHTML = html;
  mergeInto(el, t.content);
}
const keyOf = (n) => (n.nodeType === 1 ? n.getAttribute('data-key') : null);
function mergeInto(from, to) {
  const next = [...to.childNodes];
  const wanted = new Set(next.map(keyOf).filter(Boolean));
  const keyed = new Map();
  for (const c of [...from.children]) {
    const k = keyOf(c);
    if (k && wanted.has(k)) keyed.set(k, c); else if (k) c.remove();
  }
  let at = from.firstChild;
  for (const n of next) {
    const k = keyOf(n);
    let old = k ? keyed.get(k) : at;
    if (k && old && old.nodeName !== n.nodeName) {
      if (at === old) at = at.nextSibling;
      old.remove();
      old = null;
    }
    while (!k && old && (keyOf(old) || old.nodeName !== n.nodeName)) old = old.nextSibling;
    if (!old) { from.insertBefore(n, at); continue; }
    // 夹在中间、没有编号的旧元素不要了，省得挪动后面正在用的那个，一挪焦点就没了
    while (at && at !== old && !keyOf(at)) {
      const gone = at;
      at = at.nextSibling;
      gone.remove();
    }
    if (at === old) at = at.nextSibling; else from.insertBefore(old, at);
    mergeNode(old, n);
  }
  while (at) {
    const gone = at;
    at = at.nextSibling;
    gone.remove();
  }
}
function mergeNode(el, n) {
  if (el.nodeType !== 1) {
    if (el.data !== n.data) el.data = n.data;
    return;
  }
  for (const { name, value } of [...n.attributes]) if (el.getAttribute(name) !== value) el.setAttribute(name, value);
  // style 是脚本量出来的（瀑布流的行数），open 是用户自己展开的
  for (const { name } of [...el.attributes]) if (!n.hasAttribute(name) && name !== 'style' && name !== 'open') el.removeAttribute(name);
  if (!el.hasAttribute('data-own')) mergeInto(el, n);
  if (el.hasAttribute('data-live')) syncLive(el);
}
function syncLive(el) {
  if (el.type === 'checkbox') el.checked = el.hasAttribute('checked');
  else {
    const value = el.options ? [...el.options].find((o) => o.hasAttribute('selected'))?.value ?? '' : el.type === 'textarea' ? el.textContent : el.getAttribute('value') ?? '';
    if (el.value !== value) el.value = value;
  }
}

// ---------- 点击和填写 ----------
// 按钮写 data-act，输入框写 data-input，拖放区写 data-drop，表单写 data-form，名字对应下面几张表里的处理。
// 窗口里的先找窗口自己的，见 openDialog。

const acts = {}, inputs = {}, drops = {}, forms = {};
const dialogOf = (el) => dialogs.findLast((d) => d.el.contains(el));
const handlerOf = (table, el, name) => dialogOf(el)?.[table]?.[name] || { acts, inputs, drops, forms }[table][name];

document.addEventListener('click', (e) => {
  const el = e.target.closest?.('[data-act]');
  if (el && !el.disabled) handlerOf('acts', el, el.dataset.act)?.(el, e);
});
document.addEventListener('input', (e) => {
  const el = e.target.closest?.('[data-input]');
  if (el) handlerOf('inputs', el, el.dataset.input)?.(el, e);
});
document.addEventListener('submit', (e) => {
  e.preventDefault();
  handlerOf('forms', e.target, e.target.dataset.form)?.(Object.fromEntries(new FormData(e.target)), e.target);
});

// dropZone 点击选文件，也可以把文件拖进来。opts：accept、multiple、label、cls、disabled、arg（一起交给处理函数）
const dropZone = (name, opts, inner) => `<div class="drop ${opts.cls || ''}" data-drop="${name}" data-arg="${esc(opts.arg ?? '')}">
  <button type="button" class="hit" data-act="choose" aria-label="${esc(opts.label)}"${attr(opts.disabled, 'disabled')}>${inner}</button>
  <input type="file" accept="${opts.accept}"${attr(opts.multiple, 'multiple')} hidden></div>`;
acts.choose = (el) => $('input', el.parentElement).click();

const takeFiles = (zone, files) => {
  const input = $('input', zone);
  if (files.length) handlerOf('drops', zone, zone.dataset.drop)?.(input.multiple ? files : files.slice(0, 1), zone.dataset.arg, zone);
};
document.addEventListener('change', (e) => {
  const zone = e.target.type === 'file' && e.target.closest('[data-drop]');
  if (!zone) return;
  const files = [...e.target.files];
  e.target.value = '';
  takeFiles(zone, files);
});
const zoneAt = (e) => {
  const zone = e.target.closest?.('[data-drop]');
  return zone && $('.hit', zone)?.matches(':enabled') ? zone : null;
};
// 现在拖在哪一块上面，亮起来的只有它
let dragAt = null;
function lightZone(zone) {
  if (dragAt === zone) return;
  dragAt?.classList.remove('over');
  zone?.classList.add('over');
  dragAt = zone;
}
// carried 是正从切图里拖着的图块 { file, done() }，见 lib-cut.js，和拖文件进来一样放
let carried = null;
// 拖到别处松手时，浏览器会离开网页去打开那个文件，一律拦下
document.addEventListener('dragover', (e) => {
  if (!carried && !e.dataTransfer.types.includes('Files')) return;
  e.preventDefault();
  const zone = zoneAt(e);
  e.dataTransfer.dropEffect = zone ? 'copy' : 'none';
  lightZone(zone);
});
document.addEventListener('dragleave', (e) => { if (!dragAt?.contains(e.relatedTarget)) lightZone(null); });
document.addEventListener('drop', (e) => {
  if (!carried && !e.dataTransfer.types.includes('Files')) return;
  e.preventDefault();
  const zone = zoneAt(e);
  lightZone(null);
  if (carried) { if (zone) { takeFiles(zone, [carried.file]); carried.done(); } } else if (zone?.hasAttribute('data-folder')) dropFolders(zone, e.dataTransfer); // 见 lib-batch.js
  else if (zone) takeFiles(zone, [...e.dataTransfer.files]);
});

// ---------- 提示 ----------

let toastTimer = 0;
function toast(text, bad = false) {
  const el = $('#toasts');
  el.innerHTML = `<p class="${bad ? 'toast bad' : 'toast'}">${esc(text)}</p>`;
  // 每次都重新放到最上层，窗口开着时提示也不会被遮罩压住
  if (el.matches(':popover-open')) el.hidePopover();
  el.showPopover();
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.hidePopover(), bad ? 7000 : 3000);
}

// act 做一件不在窗口里的事：防重复点击、统一报错、做完刷新
const running = new Set();
async function act(key, fn, ok) {
  if (running.has(key)) return false;
  running.add(key);
  try {
    await fn();
    await refresh();
    if (ok) toast(ok);
    return true;
  } catch (e) {
    toast(e.message, true);
    await refresh();
    return false;
  } finally { running.delete(key); }
}

// ---------- 窗口 ----------

const dialogs = []; // 开着的窗口，后开的在上面

// openDialog 打开一个窗口。资料更新时也会重画，填了一半的内容不受影响（见 patch）。
//   title、cls   标题（可以是函数）和样式
//   view(d)      标题下面的内容，返回空的就关掉（要显示的东西已经不在了）
//   acts、inputs、drops、forms   这个窗口自己的处理
//   key(e)       按键，只有最上面的窗口收到
//   dirty()      有没有还没保存的东西，不给时看输入框改过没有。有的话，按 Esc、点外面时先问一句
//   painted(d)   每次画完以后
//   bare         窗口里分几块、各有各的标题栏，view 给出全部内容
//   closed()     关掉以后收拾
// 返回的 d：busy 时关不掉、按钮不能点；run(fn, ok) 做一件事，出错写在 d.error 里
function openDialog(o) {
  const el = document.createElement('dialog');
  el.className = `dialog ${o.cls || ''}`;
  const d = { ...o, el, busy: false, error: '', open: true };
  const touched = new Set(); // 用户动过的输入框，搜索框不算
  el.addEventListener('input', (e) => { if (e.target.type !== 'search') touched.add(e.target); });
  d.acts = { close: () => d.close(), ...o.acts };
  d.paint = () => {
    if (!d.open) return;
    const body = o.view(d);
    if (!body) { d.close(); return; }
    const title = typeof o.title === 'function' ? o.title(d) : o.title;
    const note = o.note?.(d); // 标题旁边的小字
    el.setAttribute('aria-label', title);
    patch(el, o.bare ? body : `<header><h2>${note ? `<span>${esc(title)}</span><small>${esc(note)}</small>` : esc(title)}</h2><button type="button" class="icon-btn" data-act="close" aria-label="关闭"${attr(d.busy, 'disabled')}>${ico('x', 20)}</button></header>${body}`);
    o.painted?.(d);
  };
  d.close = () => {
    if (!d.open) return;
    d.open = false;
    dialogs.splice(dialogs.indexOf(d), 1);
    el.close();
    el.remove();
    o.closed?.();
  };
  d.run = async (fn, ok) => {
    if (d.busy) return false;
    d.busy = true;
    d.error = '';
    d.paint();
    try {
      await fn();
      await refresh();
      if (ok) toast(ok);
      return true;
    } catch (e) {
      if (d.open) d.error = e.message; else toast(e.message, true);
      await refresh();
      return false;
    } finally {
      d.busy = false;
      d.paint();
    }
  };
  // dismiss 是按 Esc、点窗口外面：不是明确要关，所以有没保存的东西时先问一句
  d.dismiss = () => {
    if (d.busy) return;
    const dirty = o.dirty ? o.dirty() : [...touched].some((x) => x.isConnected && (x.type === 'checkbox' ? x.checked !== x.defaultChecked : x.options ? !x.selectedOptions[0]?.defaultSelected : x.value !== x.defaultValue));
    if (!dirty) { d.close(); return; }
    confirmDo({ title: '放弃没保存的内容？', body: '<p class="dim">关掉以后，刚才填的、选的都不会保留。</p>', icon: 'x', action: '放弃', danger: true, run: () => {}, then: d.close });
  };
  el.addEventListener('cancel', (e) => {
    if (e.target !== el) return; // 选文件的窗口点了取消，也会冒出来一个 cancel
    e.preventDefault();
    d.dismiss();
  });
  // 按下和松开都在窗口外面，才算点外面。从输入框里拖着选字、拖过了头才松手的不算
  let down = false, up = false;
  const outside = (e) => {
    const r = el.getBoundingClientRect();
    return e.target === el && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom);
  };
  el.addEventListener('pointerdown', (e) => { down = outside(e); });
  el.addEventListener('pointerup', (e) => { up = outside(e); });
  el.addEventListener('click', (e) => { if (down && up && outside(e)) d.dismiss(); });
  el.addEventListener('close', () => { // 连按两次 Esc 时浏览器会强行关掉
    if (d.open && d.busy) el.showModal(); else d.close();
  });
  document.body.append(el);
  dialogs.push(d);
  d.paint();
  if (!d.open) return d;
  el.showModal();
  $('[data-focus]', el)?.focus();
  watchCards();
  return d;
}
// composing：正在用输入法打字，这时的回车、Esc 是给输入法的。Safari 上收尾的那次回车 isComposing 已经是假的，要看 keyCode
const composing = (e) => e.isComposing || e.keyCode === 229;
document.addEventListener('keydown', (e) => {
  if (composing(e)) {
    if (e.key === 'Enter' || e.key === 'Escape') e.preventDefault(); // 不提交、不关窗口
    return;
  }
  const d = dialogs.at(-1);
  if (e.key !== 'Escape') { d?.key?.(e); return; }
  if (!d) return;
  e.preventDefault(); // 一次只关最上面一层，自己来关，才好先问一句
  d.dismiss();
});

const errorLine = (d) => (d.error ? `<p class="error" role="alert" data-key="error">${esc(d.error)}</p>` : '');
const cancelBtn = (d, text = '取消') => btn('x', text, `data-act="close"${attr(d.busy, 'disabled')}`);
// okBtn 是窗口右下角做事的按钮，正在做的时候变成“等待”。off 是现在还不能点
const okBtn = (d, icon, text, attrs, { off = false, danger = false } = {}) => btn(d.busy ? 'spinner' : icon, d.busy ? '等待' : text, `${attrs}${attr(d.busy || off, 'disabled')}`, danger ? 'danger' : 'primary');
const submitBtn = (...args) => okBtn(...args).replace('type="button"', 'type="submit"');

// confirmDo 先问一句再做。body 是 HTML，ok 是做完以后的提示，then 在成功以后做。焦点放在“取消”上，顺手按回车不会真的做了
function confirmDo({ title, body, icon, action, danger, run, ok, then }) {
  openDialog({
    title,
    view: (d) => `<div class="body">${body}${errorLine(d)}</div>
      <footer>${cancelBtn(d).replace('data-act', 'data-focus data-act')}${okBtn(d, icon, action, 'data-act="yes"', { danger })}</footer>`,
    acts: { async yes(_, e) { const d = dialogOf(e.target); if (await d.run(run, ok)) { d.close(); then?.(); } } },
  });
}

const field = (label, control, hint = '') => `<label class="field"><span>${label}</span>${control}${hint && `<small>${hint}</small>`}</label>`;

// tagBox 是标签的输入框：打完一个按空格、逗号或者回车就变成一个胶囊，点叉去掉，空着时按退格去掉最后一个。
// 窗口里用时，把 view() 放进内容，acts、inputs 接上，保存时用 take()，还没变成胶囊的也算
const MAX_TAGS = 20;
function tagBox(start, paint, changed = () => {}) {
  const box = {
    list: [...start],
    changed: () => box.list.join('\n') !== start.join('\n'),
    add(text) {
      for (const t of splitTags(text)) if (!box.list.includes(t) && box.list.length < MAX_TAGS) box.list.push(t);
      changed();
      paint();
    },
    view: (off = '') => `<div class="tag-box" data-key="tag-box">${box.list.map((t) => `<span class="tag-pill" data-key="tag-${esc(t)}">${esc(t)}<button type="button" data-act="tag-x" data-tag="${esc(t)}" aria-label="去掉标签 ${esc(t)}"${off}>${ico('x', 12)}</button></span>`).join('')}
      <input type="text" data-key="tag-typing" data-input="tag" maxlength="60" autocomplete="off" aria-label="风格标签" placeholder="${box.list.length ? '' : '打完一个按空格或逗号'}"${off || attr(box.list.length >= MAX_TAGS, 'disabled')}></div>`,
    // take 是最后的结果。root 是窗口，里面可能还有没变成胶囊的字
    take(root) {
      const el = $('[data-input=tag]', root);
      if (el?.value.trim()) { const text = el.value; el.value = ''; box.add(text); }
      return box.list;
    },
    inputs: { tag(el, e) {
      if (e?.isComposing || !/[\s,，、;；]/.test(el.value)) return; // 正在用输入法打字，空格是选字
      const parts = el.value.split(/[\s,，、;；]+/), rest = parts.pop();
      el.value = rest;
      box.add(parts.join(','));
    } },
    acts: { 'tag-x'(el) { const at = el.closest?.('.tag-box'); box.list = box.list.filter((t) => t !== el.dataset.tag); changed(); paint(); at && $('[data-input=tag]', at)?.focus(); } },
    enter(el) { const text = el.value; el.value = ''; box.add(text); },
    back() { box.list.pop(); changed(); paint(); },
  };
  return box;
}
const tagBoxOf = (el) => { const t = dialogOf(el)?.tagBox; return typeof t === 'function' ? t(el) : t; }; // 一个窗口里有好几个时是函数
document.addEventListener('click', (e) => { if (e.target.classList?.contains('tag-box')) $('input', e.target).focus(); }); // 点空白处也能接着打字
document.addEventListener('keydown', (e) => {
  const el = e.target.closest?.('[data-input=tag]');
  if (!el || composing(e)) return;
  if (e.key === 'Enter' && el.value.trim()) { e.preventDefault(); tagBoxOf(el)?.enter(el); } // 先变成胶囊，不提交
  if (e.key === 'Backspace' && !el.value) tagBoxOf(el)?.back();
}, true);
// 用输入法打出来的逗号、空格，打完才算
document.addEventListener('compositionend', (e) => { const el = e.target.closest?.('[data-input=tag]'); if (el) setTimeout(() => tagBoxOf(el)?.inputs.tag(el)); });

// choice 是几个里选一个。name 对应 acts 里的处理，选中的在 data-value 里
const choice = (label, name, value, options) => `<div class="choice" role="radiogroup" aria-label="${label}">${options
  .map(([v, text]) => `<button type="button" role="radio" aria-checked="${v === value}" data-act="${name}" data-value="${esc(v)}">${esc(text)}</button>`).join('')}</div>`;

// ---------- 选文件夹 ----------

// 浏览器拿不到本地路径，由程序列出目录（/api/fs），从桌面开始。makePicker 返回的 path 是当前选中的文件夹，正在读、读不出来时是空的
const pickers = new Map();
let pickerSeq = 0;
function makePicker(paint) {
  const id = String(++pickerSeq);
  const p = { path: '', note: '正在读取文件夹…', error: '', roots: [], dirs: [], parent: '' };
  let asked = 0;
  p.go = async (path) => {
    const seq = ++asked;
    p.path = '';
    p.note = '正在读取文件夹…';
    paint();
    try {
      const r = await api(`/api/fs?path=${encodeURIComponent(path)}`);
      if (seq !== asked) return;
      Object.assign(p, { path: r.path, roots: r.roots, dirs: r.dirs, parent: r.parent, error: '', note: `当前选中：${r.path}` });
    } catch (e) {
      if (seq !== asked) return;
      p.note = '请重新选择文件夹';
      p.error = e.message;
    }
    paint();
    const list = $(`[data-picker="${id}"] .dirs`);
    if (list) list.scrollTop = 0;
  };
  p.view = () => `<div class="picker" data-picker="${id}"><div class="path">${esc(p.note)}</div>
    <div class="roots">${p.roots.map((r) => `<button type="button" class="btn" data-act="folder" data-path="${esc(r.path)}">${esc(r.label)}</button>`).join('')}</div>
    <div class="dirs">${p.parent ? `<button type="button" data-act="folder" data-path="${esc(p.parent)}">${ico('up', 14)}上一级</button>` : ''}${p.dirs
  .map((x) => `<button type="button" data-act="folder" data-path="${esc(x.path)}">${ico('folder', 14)}${esc(x.name)}</button>`).join('') || '<p class="dim">没有子文件夹</p>'}</div>
    ${p.error ? `<p class="error" role="alert">${esc(p.error)}</p>` : ''}</div>`;
  pickers.set(id, p);
  p.go('').then(() => { // 不给位置时程序从自己的文件夹列起，里面有各个地方的入口
    const desk = p.roots.find((r) => r.label === '桌面');
    if (desk && p.path !== desk.path) p.go(desk.path);
  });
  return p;
}
acts.folder = (el) => pickers.get(el.closest('.picker').dataset.picker)?.go(el.dataset.path);
