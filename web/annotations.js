'use strict';

// ---------- 画标注 ----------

function drawStrokes(ctx, strokes, w, h) {
  for (const s of strokes || []) {
    ctx.save();
    ctx.strokeStyle = ctx.fillStyle = s.color || '#ff3b30';
    ctx.lineWidth = Math.max(1.5, ((s.width || 4) * w) / 1000);
    ctx.lineCap = ctx.lineJoin = 'round';
    const P = (s.points || []).map(([x, y]) => [x * w, y * h]);
    if (s.kind === 'pen' && P.length) {
      ctx.beginPath();
      ctx.moveTo(...P[0]);
      for (const p of P.slice(1)) ctx.lineTo(...p);
      if (P.length === 1) ctx.lineTo(P[0][0] + 0.1, P[0][1]);
      ctx.stroke();
    } else if (s.kind === 'rect' && P.length === 2) {
      ctx.strokeRect(P[0][0], P[0][1], P[1][0] - P[0][0], P[1][1] - P[0][1]);
    } else if (s.kind === 'arrow' && P.length === 2) {
      const [[x1, y1], [x2, y2]] = P;
      const ang = Math.atan2(y2 - y1, x2 - x1);
      const head = Math.max(10, ctx.lineWidth * 4);
      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.lineTo(x2, y2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(x2, y2);
      ctx.lineTo(x2 - head * Math.cos(ang - 0.45), y2 - head * Math.sin(ang - 0.45));
      ctx.lineTo(x2 - head * Math.cos(ang + 0.45), y2 - head * Math.sin(ang + 0.45));
      ctx.closePath();
      ctx.fill();
    } else if (s.kind === 'text' && P.length && s.text) {
      const size = Math.max(10, h * 0.045);
      ctx.font = `600 ${size}px -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif`;
      ctx.textBaseline = 'top';
      const lines = s.text.split('\n');
      const lw = Math.max(...lines.map((l) => ctx.measureText(l).width));
      ctx.fillStyle = 'rgba(0,0,0,.55)';
      ctx.fillRect(P[0][0] - size * 0.2, P[0][1] - size * 0.15, lw + size * 0.4, lines.length * size * 1.25 + size * 0.1);
      ctx.fillStyle = s.color;
      lines.forEach((l, i) => ctx.fillText(l, P[0][0], P[0][1] + i * size * 1.25));
    }
    ctx.restore();
  }
}

function drawOverlay() {
  octx.clearRect(0, 0, overlay.width, overlay.height);
  let strokes = null;
  if (editor) {
    strokes = editor.draft ? editor.strokes.concat([editor.draft]) : editor.strokes;
  } else if (focused && video.paused) {
    const a = anns.items.find((x) => x.id === focused);
    if (a && a.content.frame === frame) strokes = a.content.strokes;
  }
  if (strokes) drawStrokes(octx, strokes, overlay.width, overlay.height);
}

function normPoint(e) {
  const r = overlay.getBoundingClientRect();
  return [round4((e.clientX - r.left) / r.width), round4((e.clientY - r.top) / r.height)];
}

overlay.addEventListener('pointerdown', (e) => {
  if (!editor || editor.sending) return;
  const p = normPoint(e);
  if (editor.tool === 'text') {
    e.preventDefault();
    placeTextInput(e, p);
    return;
  }
  overlay.setPointerCapture(e.pointerId);
  editor.draft = { kind: editor.tool, color: editor.color, width: 4, points: editor.tool === 'pen' ? [p] : [p, p] };
  drawOverlay();
});
overlay.addEventListener('pointermove', (e) => {
  const d = editor?.draft;
  if (!d) return;
  const p = normPoint(e);
  if (d.kind === 'pen') {
    const last = d.points[d.points.length - 1];
    if (Math.hypot(p[0] - last[0], p[1] - last[1]) > 0.002) d.points.push(p);
  } else {
    d.points[1] = p;
  }
  drawOverlay();
});
overlay.addEventListener('pointerup', () => {
  const d = editor?.draft;
  if (!d) return;
  editor.draft = null;
  const a = d.points[0];
  const b = d.points[d.points.length - 1];
  if (d.kind === 'pen' || Math.hypot(a[0] - b[0], a[1] - b[1]) > 0.005) editor.strokes.push(d);
  editorActions();
  drawOverlay();
});

let textInput = null; // 画面上正在写的字：{ el, commit }
function placeTextInput(e, p) {
  textInput?.commit(); // 写完一段没按回车、直接在别处点一下，前一段要留着
  const wrap = $('#video-wrap');
  const r = wrap.getBoundingClientRect();
  const input = document.createElement('input');
  input.className = 'text-input';
  input.placeholder = '输入文字，回车确定';
  input.style.left = `${Math.min(e.clientX - r.left, r.width - 220)}px`;
  input.style.top = `${e.clientY - r.top}px`;
  wrap.appendChild(input);
  const commit = () => {
    if (textInput?.el !== input) return;
    const t = input.value.trim();
    removeTextInput();
    if (t && editor) {
      editor.strokes.push({ kind: 'text', color: editor.color, width: 4, points: [p], text: t });
      editorActions();
      drawOverlay();
    }
  };
  textInput = { el: input, commit };
  input.focus();
  input.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Enter' && !composing(ev)) commit();
  });
  input.addEventListener('blur', commit);
}
function removeTextInput() {
  const t = textInput;
  textInput = null;
  t?.el.remove();
}

// ---------- 写批注 ----------
// 打开编辑器时就把画面截好（grabShot），写的时候对方掉线、文件被换掉，都不影响发布。
// 按 Esc、点“收起”、换文件只是收起来：写了东西的存成草稿（见 drafts.js），什么都没写的直接关，都不用问。

// 和程序里 checkContent 的上限一样
const TEXT_MAX = 5000;
const ATT_MAX = 20;
const STROKE_MAX = 500;
const AT_MAX = 20;
const IMAGE_MAX = 30 << 20;

// mediaReady：文件加载出来了才能批注（视频要有画面截图，图片要有尺寸，音频要有时长）
const mediaReady = () => !mediaMsg && (cur.kind === 'image' ? still.naturalWidth > 0 && still.dataset.fp === cur.fp
  : cur.kind === 'audio' ? video.duration > 0 : video.videoWidth > 0);

const newDraftKey = () => draftKey(pid, 'new', cur?.fp);
const editorKey = (d) => (d.mode === 'edit' ? draftKey(pid, 'edit', d.ann) : newDraftKey());

function openEditor(mode, ann) {
  if (!cur || editor) return;
  const saved = readDraft(mode === 'edit' ? draftKey(pid, 'edit', ann.id) : newDraftKey());
  if (mode === 'create' && !saved && !mediaReady()) {
    tell(mediaMsg ? `现在打不开这个${noun()}，不能写新的批注，已有的批注可以照常回复。\n\n${mediaMsg}` : `${noun()}还在加载，出来以后再批注。`);
    return;
  }
  const from = frame;
  if (mode === 'edit') seekFrame(ann.content.frame);
  else if (saved) seekFrame(saved.frame);
  else if (playing) seekFrame(frameAtTime());
  const c = saved || ann?.content || {};
  editor = {
    mode,
    ann: ann?.id,
    was: ann?.content,  // 修改前的内容，看有没有改动用
    stored: !!saved,    // 存过草稿
    from: saved && mode === 'create' ? from : null, // 接着写草稿之前停在哪，丢弃草稿后回到那里
    frame: mode === 'edit' ? ann.content.frame : frame,
    strokes: structuredClone(c.strokes || []),
    attachments: [...(c.attachments || [])],
    tool: 'pen',
    color: '#ff3b30',
    draft: null,
    mentions: saved ? saved.mentions : mentionsOf(ann?.content),
  };
  if (mode === 'create') editor.shot = keptShot(newDraftKey(), editor, cur);
  $('#ed-text').value = c.text || '';
  $('#ed-text').placeholder = `写下批注（输入 @ 提醒同事，可以直接粘贴图片），${S.os === 'darwin' ? '⌘' : 'Ctrl'}+回车${mode === 'edit' ? '保存' : '发布'}`;
  const where = { video: `${tc(editor.frame)}（帧 ${editor.frame}）`, audio: tc(editor.frame), image: '' }[cur.kind];
  $('#ed-frame').textContent = `${mode === 'edit' ? '修改' : '批注'} ${where}${saved ? ' · 接着写上次的草稿' : ''}`;
  editorStatus();
  $('#ed-save').title = mode === 'edit' ? '保存修改' : '发布批注';
  $('#ed-error').textContent = '';
  $('#editor').hidden = false;
  $('#toast').hidden = true; // “草稿已留着”的提示正好挡着下面的按钮
  $('#btn-annotate').disabled = true;
  if (cur.kind !== 'audio') overlay.classList.add('drawing'); // 音频没有画面可画
  renderAttachments();
  renderTextLimit($('#ed-text'), $('#ed-limit'));
  renderAnnotate();
  updateTools();
  showSavedShot();
  drawOverlay();
  $('#ed-text').focus();
  editorTour();
}

// renderAnnotate：这个文件有没发布的草稿时，“批注”按钮上有个点
function renderAnnotate() {
  const has = !!cur && !editor && !!readDraft(newDraftKey());
  $('#btn-annotate').classList.toggle('has-draft', has);
  $('#btn-annotate').title = has ? '接着写没发布的草稿（快捷键 C）'
    : { image: '在图上标注（快捷键 C）', audio: '批注这个时间点（快捷键 C）' }[cur?.kind] || '批注这一帧（快捷键 C）';
}

// canLeaveEditor：批注正在提交时先别走，等结果回来，免得以为没发出去又写一遍
function canLeaveEditor() {
  if (!editor?.submitted) return true;
  toast('批注正在提交，请稍候');
  return false;
}
function editorActions() {
  if (!editor) return;
  const written = editorWritten(editor);
  setBtn($('#ed-cancel'), written ? 'save' : 'x', written ? '收起' : '取消');
  $('#ed-stash').textContent = written ? '草稿仅留在本标签页，关页后清理' : '';
  $('#ed-drop').hidden = !written && !editor.stored;
}

function editorStatus() {
  const d = editor;
  if (!d) return;
  const edit = d.mode === 'edit';
  editorActions();
  const progress = d.uploading ? '读取' : d.sending ? '等待' : '';
  $('#ed-save').disabled = !!progress;
  $('#ed-cancel').disabled = !!d.submitted;
  $('#ed-drop').disabled = !!d.sending;
  $('#ed-text').readOnly = !!d.sending;
  $('#ed-file').disabled = !!d.sending;
  $('#editor .tools').inert = !!d.sending;
  $('#ed-attachments').inert = !!d.sending;
  setBtn($('#ed-save'), progress ? 'clock' : edit ? 'save' : 'send', progress || (edit ? '保存' : '发布'));
}

function closeEditor() {
  editor?.controller?.abort();
  editor = null;
  closeMention();
  removeTextInput();
  $('#editor').hidden = true;
  $('#btn-annotate').disabled = false;
  overlay.classList.remove('drawing');
  renderAnnotate();
  showSavedShot(); // 没有画面时，写批注用的那张换回正在看的批注
  drawOverlay();
}

// editorWritten：写了东西没有；修改时看有没有改动
function editorWritten(d) {
  const now = [$('#ed-text').value.trim(), d.strokes, d.attachments];
  if (!d.was) return now.some((x) => x.length);
  return JSON.stringify(now) !== JSON.stringify([d.was.text.trim(), d.was.strokes || [], d.was.attachments || []]);
}

// storeEditor 存下正在写的批注，返回有没有真的存进浏览器；没写东西时返回 null，并清掉它以前存的
function storeEditor(d) {
  const key = editorKey(d);
  if (!editorWritten(d)) {
    if (d.stored) dropDraft(key);
    d.stored = false;
    return null;
  }
  d.stored = true;
  if (d.shot) remember(draftShots, key, { frame: d.frame, shot: d.shot }, 6);
  return saveDraft(key, { frame: d.frame, text: $('#ed-text').value, strokes: d.strokes, attachments: d.attachments, mentions: d.mentions });
}

// stashNote 是收起草稿时的提示：点哪个按钮接着写。换文件时收起的（leaving）说清楚回哪个文件找
const stashNote = (button, saved, uploading, leaving) => `草稿已留着，${leaving && cur?.name ? `回到「${versionedName(cur)}」` : ''}再点“${button}”接着写`
  + (saved ? '。关闭本标签页后清理' : '。浏览器存不下来，刷新后会丢失') + (uploading ? '。没读完的图片要重新添加' : '');

function stashEditor(leaving = false) {
  const d = editor;
  if (!d || !canLeaveEditor()) return;
  textInput?.commit();
  const saved = storeEditor(d);
  const note = stashNote(d.mode === 'edit' ? '修改' : '批注', saved, d.uploading, leaving);
  closeEditor();
  if (saved !== null) toast(note, 4000);
  else if (d.uploading) toast('没读完的图片已取消');
}

// 丢掉接着写的草稿：回到点“批注”之前停的地方，重新写
async function dropEditor() {
  const d = editor;
  if (!d || d.sending) return;
  if (editorWritten(d) && !await askConfirm('丢弃这份草稿？', '写的文字、画的标注和加的图片都会丢掉，找不回来。', '丢弃')) return;
  if (editor !== d) return;
  storeEditor(d);
  dropDraft(editorKey(d));
  closeEditor();
  if (d.mode === 'edit') return;
  seekFrame(d.from ?? d.frame);
  if (mediaReady()) openEditor('create');
}

function updateTools() {
  if (!editor) return;
  document.querySelectorAll('.tool').forEach((b) => b.classList.toggle('active', b.dataset.tool === editor.tool));
  document.querySelectorAll('.color').forEach((b) => b.setAttribute('aria-pressed', String(b.classList.toggle('active', b.dataset.color === editor.color))));
}
document.querySelectorAll('.tool').forEach((b) => { b.onclick = () => { editor.tool = b.dataset.tool; updateTools(); }; });
document.querySelectorAll('.color').forEach((b) => { b.onclick = () => { editor.color = b.dataset.color; updateTools(); }; });
$('#ed-undo').onclick = () => { editor?.strokes.pop(); editorActions(); drawOverlay(); };
$('#ed-cancel').onclick = () => stashEditor();
$('#ed-drop').onclick = dropEditor;

// 快写满时说还剩多少。到了上限，输入框自己不再收（maxlength），也要说一声，不然粘贴进来的后半段没了都不知道
function renderTextLimit(ta, el) {
  const left = TEXT_MAX - ta.value.length;
  el.textContent = left > 200 ? '' : left > 0 ? `还能写 ${left} 字` : '一条最多 5000 字，已经写满，多出来的没有放进去';
}

// contentError 是发布前的检查，返回要改的地方
function contentError({ text, strokes = [], attachments, mentions = [] }, kind) {
  if (!text && !strokes.length && !attachments.length) return kind === 'video' || kind === 'image' ? '请写下文字、画标记或添加图片' : '请写下文字或添加图片';
  if ([...text].length > TEXT_MAX) return `一条最多 5000 字，请删掉 ${[...text].length - TEXT_MAX} 字`;
  if (strokes.length > STROKE_MAX) return `画面上最多 ${STROKE_MAX} 笔标注，请撤销一些`;
  if (mentions.length > AT_MAX) return `一条最多 @ ${AT_MAX} 个人，请删掉一些`;
  return '';
}

function draftController(d) {
  if (!d.controller && globalThis.AbortController) d.controller = new AbortController();
  return d.controller;
}

async function uploadImage(blob, project, signal) {
  if (signal?.aborted) throw new Error('已取消');
  return (await api(inP('/images', project), { method: 'POST', body: blob, signal })).name;
}

// 选中或粘贴的附图先留在本标签页。切换草稿时停止读取，不能把余图加进新的草稿。
async function stageImages(files, d, reply) {
  if (!d || d.sending) return;
  const project = pid;
  const controller = draftController(d);
  const current = () => pid === project && d === (reply ? replyDraft : editor) && !controller?.signal.aborted;
  const update = () => reply ? renderComments() : editorStatus();
  const say = (text) => { if (reply) d.error = text; else $('#ed-error').textContent = text; };
  const list = reply ? d.atts : d.attachments;
  d.uploading = (d.uploading || 0) + 1;
  say('');
  update();
  try {
    for (const f of files) {
      if (!current()) return;
      if (!f.type.startsWith('image/')) continue;
      if (list.length >= ATT_MAX) { say(`一条最多加 ${ATT_MAX} 张图片`); break; }
      try {
        const name = await stageImage(f);
        if (!current()) { releaseDraftImage(name); return; }
        list.push(name);
        if (!reply) renderAttachments();
      } catch (err) {
        if (!current()) return;
        say(err.message);
      }
    }
  } finally {
    if (current()) {
      d.uploading--;
      if (reply) storeReply(d); else storeEditor(d);
      update();
    }
  }
}

// 只改发送用的副本，失败后草稿仍使用本标签页的原图。旧稿和编辑已发布的内容时也可能有已上传的附图。
async function prepareImages(names, project, signal) {
  const gone = [];
  for (const [i, name] of names.entries()) {
    if (localImage(name)) {
      const file = draftImage(name);
      if (file) names[i] = await uploadImage(file, project, signal);
      else gone.push(name);
    } else if (!(await rawApi(inP(`/images/${name}`, project), { method: 'HEAD', cache: 'no-store', signal })).ok) gone.push(name);
  }
  return gone;
}
const imageSource = (name) => localImage(name) ? draftRaw(name) || '' : inP(`/images/${name}`);
const goneText = (n) => `${n > 1 ? `有 ${n} 张` : '这张'}图片已经过期，请移除后重新添加`;

const addAttachments = (files) => stageImages(files, editor, false);
$('#ed-file').onchange = (e) => { addAttachments([...e.target.files]); e.target.value = ''; };

// pasteImages 取出剪贴板里的图片。同时带着文字的（从 Word、飞书里复制一段图文）文字照常粘贴；
// 在访达里复制图片文件时，带的“文字”只是文件名，不要
function pasteImages(e) {
  const files = [...(e.clipboardData?.files || [])].filter((f) => f.type.startsWith('image/'));
  if (!files.length) return [];
  const names = files.map((f) => f.name);
  const lines = e.clipboardData.getData('text/plain').split(/[\r\n]+/).filter(Boolean);
  if (lines.every((line) => names.includes(line))) e.preventDefault();
  return files;
}
$('#ed-text').addEventListener('paste', (e) => {
  const files = pasteImages(e);
  if (files.length) addAttachments(files);
});

// attHTML 是草稿里的附图，gone 是已经过期、要重新添加的
const attHTML = (names, gone, attrs = '') => names.map((name, i) => {
  const src = imageSource(name);
  const thumb = src ? `<img src="${esc(src)}" alt="附图 ${i + 1}">` : '<span class="error">请重新添加图片</span>';
  return `<div class="att ${!src || gone?.includes(name) ? 'gone' : ''}">${thumb}<button ${attrs} data-i="${i}" title="移除附图" aria-label="移除第 ${i + 1} 张附图">×</button></div>`;
}).join('');
function renderAttachments() {
  editorActions();
  $('#ed-attachments').innerHTML = attHTML(editor.attachments, editor.gone);
}
$('#ed-attachments').addEventListener('click', (e) => {
  const b = e.target.closest('button');
  if (b && editor && !editor.sending) { releaseDraftImage(editor.attachments.splice(+b.dataset.i, 1)[0]); storeEditor(editor); renderAttachments(); }
});

// ---------- 批注的截图 ----------

const canvasBlob = (c, type, q) => new Promise((res) => c.toBlob(res, type, q));

// keptShot：接着写草稿时用收起前截的那张；没有（刷新过网页），或者当时没截到的，现在再截
function keptShot(key, d, file) {
  const kept = d.stored && draftShots.get(key);
  if (!kept || kept.frame !== d.frame) return grabShot(d, file);
  return kept.shot.then((blob) => blob || grabShot(d, file));
}

// grabShot 截下编辑器打开时的画面：视频是当前帧，图片是原图，音频没有。
// 画面还在跳转、加载的最多等 8 秒；截不到就是 null，照样能发布，只是没有截图
async function grabShot(d, file) {
  if (file.kind === 'audio' || mediaMsg) return null;
  try {
    if (!await pictureReady(file, 8000) || cur !== file) return null;
    if (file.kind === 'image') return await stillShot();
    // 中途重新加载过的画面停在别的帧上，宁可不要截图
    if (Math.abs(video.currentTime * fps() - d.frame - 0.5) > 1) return null;
    return await drawShot(video, video.videoWidth, video.videoHeight);
  } catch {
    return null;
  }
}

// pictureReady 等画面到位：视频跳到了那一帧，图片加载完了。出错、等了 ms 毫秒还没好时返回 false
function pictureReady(file, ms) {
  const el = file.kind === 'image' ? still : video;
  const events = el === still ? ['load', 'error'] : ['seeked', 'loadeddata', 'canplay', 'error'];
  return new Promise((resolve) => {
    let timer = null;
    const done = (ok) => {
      clearTimeout(timer);
      events.forEach((type) => el.removeEventListener(type, check));
      resolve(ok);
    };
    const check = (e) => {
      if (e?.type === 'error' || (el === video && video.error)) done(false);
      else if (el === still ? mediaReady() : !video.seeking && video.readyState >= 2) done(true);
    };
    events.forEach((type) => el.addEventListener(type, check));
    timer = setTimeout(() => done(false), ms);
    check();
  });
}

// 图片的截图就用原图：同一张图的批注共用一份（图片按内容去重），原主人不在时也看得到批注画在哪。
// 程序不收的格式（BMP、AVIF）和超过 30 MB 的重新画一张
async function stillShot() {
  try {
    const blob = await (await fetch(still.src)).blob();
    const head = String.fromCharCode(...new Uint8Array(await blob.slice(0, 12).arrayBuffer()));
    if (blob.size <= IMAGE_MAX && /^(\x89PNG|\xff\xd8\xff|GIF8|RIFF....WEBP)/s.test(head)) return blob;
  } catch { /* 读不到原文件，用已经显示出来的画 */ }
  return drawShot(still, still.naturalWidth, still.naturalHeight);
}

// drawShot 按原始大小画成无损 PNG。5K 以上、颗粒多的画面会超过程序收的 30 MB，缩到长边 4096 像素存成 JPEG
async function drawShot(source, width, height) {
  if (!width || !height) return null;
  const draw = (from, scale) => {
    const c = document.createElement('canvas');
    c.width = Math.round(width * scale);
    c.height = Math.round(height * scale);
    c.getContext('2d').drawImage(from, 0, 0, c.width, c.height);
    return c;
  };
  const full = draw(source, 1);
  const png = await canvasBlob(full, 'image/png');
  if (png && png.size <= IMAGE_MAX) return png;
  return canvasBlob(draw(full, Math.min(1, 4096 / Math.max(width, height))), 'image/jpeg', 0.92);
}

// captureShot 把打开编辑器时截好的画面传上去，返回图片名；没截到时是空的
async function captureShot(d, project, signal) {
  const blob = await d.shot;
  return blob ? uploadImage(blob, project, signal) : '';
}

async function publish() {
  const d = editor, file = cur, project = pid;
  if (!d || !file || d.sending || d.uploading) return;
  textInput?.commit();
  const text = $('#ed-text').value.trim();
  const content = { text, strokes: [...d.strokes], attachments: [...d.attachments], mentions: pickMentions(text, d.mentions) };
  $('#ed-error').textContent = contentError(content, file.kind);
  if ($('#ed-error').textContent) return;
  const key = editorKey(d);
  storeEditor(d);
  const sent = draftRaw(key);
  const current = () => editor === d && cur === file && pid === project;
  const signal = draftController(d)?.signal;
  d.sending = true;
  editorStatus();
  try {
    const video = { fp: file.fp, name: file.name, owner: file.owner, ownerName: file.ownerName, fps: fps() };
    if (d.mode === 'create') {
      content.frame = d.frame;
      content.seconds = d.frame / video.fps;
      const shot = await captureShot(d, project, signal);
      if (!current()) return;
      if (shot) content.shot = shot;
    }
    if (content.attachments.length) {
      d.gone = await prepareImages(content.attachments, project, signal);
      if (!current()) return;
      renderAttachments();
      if (d.gone.length) throw new Error(goneText(d.gone.length));
    }
    d.submitted = true;
    editorStatus();
    const result = d.mode === 'create' ? await post(inP('/annotations', project), { video, content })
      : await post(inP(`/annotations/${d.ann}/edit`, project), { content });
    clearSentDraft(key, sent);
    if (!current()) return;
    focused = d.ann || result.id;
    closeEditor();
    await loadAnns();
    revealCard(focused);
    if (d.mode === 'create' && file.kind !== 'audio' && !content.shot) toast('已发布。没截到画面，这条批注没有截图', 4000);
  } catch (err) {
    if (current()) $('#ed-error').textContent = err.message;
  } finally {
    d.submitted = d.sending = false;
    if (current()) editorStatus();
  }
}
$('#ed-save').onclick = publish;

// ---------- 批注列表 ----------

let annRequest = 0, appliedAnns = 0;
let annFailed = false; // 这个文件的批注还没读出来过，最近一次又失败了
let annsKey = '';      // 正在显示的批注内容，没变就不重画
async function loadAnns() {
  if (!cur) return;
  const target = cur;
  const project = pid;
  const request = ++annRequest;
  let r;
  try {
    r = await api(inP(`/annotations?fp=${encodeURIComponent(target.fp)}`, project));
  } catch {
    // 下次轮询再试。一次都没读出来过的要说清楚，不能写成“还没有批注”
    if (cur === target && pid === project && annVersion === null) {
      annFailed = true;
      renderComments();
    }
    return;
  }
  if (cur !== target || pid !== project || request <= appliedAnns) return;
  // 项目里哪个文件有新批注，版本号都会变。这个文件的没变就不重画，免得打断选字、写回复
  const key = JSON.stringify([r.items, r.deleted]);
  const same = annVersion !== null && key === annsKey;
  const lostBefore = replyLost(replyDraft);
  appliedAnns = request;
  anns = r;
  annVersion = r.version;
  annsKey = key;
  annFailed = false;
  if (!same) {
    const lost = !!replyDraft && !lostBefore && replyLost(replyDraft);
    showLostReply();
    renderComments();
    drawOverlay();
    if (lost) {
      toast('你正在回复的批注被作者删除了，写好的内容还在', 4000);
      reveal($('#comment-list .reply-box'));
    }
  }
  applyPendingFocus();
  readCurrentVideo();
}

// 打拼音时重画，会把输入框换掉、把没选完的拼音留在文字里，等这几个字打完再画
let composingIn = null;
let renderLate = false;
$('#comment-list').addEventListener('compositionstart', (e) => { composingIn = e.target; });
$('#comment-list').addEventListener('compositionend', () => {
  composingIn = null;
  if (renderLate) setTimeout(renderComments); // 等最后这几个字进了草稿
});

function renderComments() {
  const list = $('#comment-list');
  renderLate = !!replyDraft && !!composingIn?.isConnected && composingIn === document.activeElement;
  if (renderLate) return;
  if (!cur) {
    list.innerHTML = tourDemo ? demoCommentHTML() : '<div class="muted pad">选中文件后，批注会显示在这里。</div>';
    $('#tl-markers').innerHTML = '';
    return;
  }
  drawWave(); // 波形上也标着批注的位置
  const { roots, replies, orphans } = threads();
  const total = totalFrames();
  $('#tl-markers').innerHTML = total
    ? roots.map((a) => `<div class="marker" data-id="${esc(a.id)}"
        style="left:${((a.content.frame + 0.5) / total) * 100}%"
        title="${esc(nameOf(a.author, a.authorName))}：${esc(a.content.text.slice(0, 40))}"></div>`).join('')
    : '';
  if (annVersion === null) {
    const failed = annFailed && !S.project?.opening; // 共享文件夹还没打开完，不算没读出来
    list.innerHTML = `<div class="muted pad">${failed ? '批注没读出来，正在重试…' : '正在读取批注…'}</div>`;
    return;
  }
  retargetReply();
  // 正在回复的批注被删了、下面也没有别的回复：没有卡片可以待，单独摆一张，写好的内容不能跟着消失
  const homeless = replyDraft && !roots.some((a) => a.id === replyDraft.root) && !orphans.has(replyDraft.root);
  if (!anns.items.length && !anns.deleted.length && !homeless) {
    list.innerHTML = `<div class="muted pad">${{
      video: '这个视频还没有批注。暂停到想说的那一帧，点“批注”或按 C。',
      image: '这张图片还没有批注。点“批注”或按 C，在图上标出位置、写下意见。',
      audio: '这段音频还没有批注。播放或者在波形上点到想说的地方，点“批注”或按 C。',
    }[cur.kind]}</div>`;
    return;
  }
  // 重画前记下回复框的输入位置和大小，重画后还原，不打断正在写的回复
  const old = list.querySelector('.reply-box textarea');
  const box = old && { height: old.style.height, top: old.scrollTop, caret: old === document.activeElement && [old.selectionStart, old.selectionEnd] };
  list.innerHTML = (homeless ? orphanHTML(replyDraft.root, []) : '')
    + sortRoots(roots).map((a) => cardHTML(a, replies.get(a.id) || [])).join('')
    + [...orphans].map(([key, rs]) => orphanHTML(key, rs)).join('')
    + anns.deleted.map((d) => `<div class="deleted-row">${esc(d.authorName)} 删除了一条批注 · ${fmtTime(d.time)}</div>`).join('');
  list.querySelectorAll('canvas[data-id]').forEach(drawThumb);
  const ta = list.querySelector('.reply-box textarea');
  if (box && ta) {
    ta.style.height = box.height;
    if (box.caret) {
      ta.focus({ preventScroll: !homeless });
      ta.setSelectionRange(...box.caret);
    }
    ta.scrollTop = box.top;
  }
  // 回复框重画过，@ 的列表跟到新的输入框上
  if (mentionPop.ta && !mentionPop.ta.isConnected) {
    if (ta && ta === document.activeElement) onMentionInput(ta);
    else closeMention();
  }
}

// reveal 把批注栏里的一块滚到看得见的地方。只滚批注栏：窗口窄时批注在播放器下面，不能带着整个页面走
const revealCard = (id) => reveal([...document.querySelectorAll('#comment-list .card')].find((c) => c.dataset.id === id));
function reveal(el) {
  if (!el) return;
  const list = $('#comment-list');
  const view = list.getBoundingClientRect();
  const r = el.getBoundingClientRect();
  if (r.top < view.top) list.scrollTop += r.top - view.top;
  else if (r.bottom > view.bottom) list.scrollTop += Math.min(r.bottom - view.bottom, r.top - view.top);
}

// 批注排序：默认按时间码（程序给的顺序就是），也可以按批注时间。回复始终按时间先后挂在原批注下面
function sortRoots(roots) {
  const mode = cur?.kind === 'image' && $('#sort-anns').value === 'tc' ? 'new' : $('#sort-anns').value;
  if (mode === 'tc') return roots;
  const dir = mode === 'new' ? -1 : 1;
  return [...roots].sort((x, y) => dir * (x.created - y.created));
}

// 记住这台电脑上选的排序方式（浏览器存不了时就用默认的）
try {
  const saved = localStorage.getItem('annSort');
  if (saved && [...$('#sort-anns').options].some((o) => o.value === saved)) $('#sort-anns').value = saved;
} catch { /* 用默认排序 */ }
let preferredSort = $('#sort-anns').value || 'tc';
function syncAnnSort() {
  const image = cur?.kind === 'image';
  const timecode = $('#sort-anns option[value="tc"]');
  if (timecode) timecode.hidden = timecode.disabled = image;
  $('#sort-anns').value = image && preferredSort === 'tc' ? 'new' : preferredSort;
}
$('#sort-anns').addEventListener('change', () => {
  preferredSort = $('#sort-anns').value;
  try { localStorage.setItem('annSort', $('#sort-anns').value); } catch { /* 不影响排序 */ }
  renderComments();
});

// 主批注和回复分开：回复挂在原批注下面；原批注被删了，回复归到"原批注已被删除"下面
function threads() {
  const ids = new Set(anns.items.map((a) => a.id));
  const roots = [];
  const replies = new Map();
  const orphans = new Map();
  for (const a of anns.items) {
    if (!a.replyTo) roots.push(a);
    else {
      const m = ids.has(a.replyTo) ? replies : orphans;
      if (!m.has(a.replyTo)) m.set(a.replyTo, []);
      m.get(a.replyTo).push(a);
    }
  }
  for (const m of [replies, orphans]) for (const rs of m.values()) rs.sort((x, y) => x.created - y.created);
  return { roots, replies, orphans };
}

const expanded = new Set(); // 展开了完整内容的卡片
let replyDraft = null;       // 正在写的回复：{ root, fp, to, edit, text, atts, mentions }，to 是在回复哪一条回复，回复原批注时是 null

// 收起来的、写了内容的回复，再点“回复”或“修改”时接着写。按在改的那条回复、或者回复所在的原批注分开，
// 也存在浏览器里（见 drafts.js），刷新后读回来
const replyDrafts = new Map();
const replyKey = (id, project = pid) => draftKey(project, 'reply', id);
const loadReply = (key) => { const d = readDraft(key); if (d) replyDrafts.set(key, { ...d, stored: true }); };
draftKeys('draft:').filter((k) => k.includes(':reply:')).forEach(loadReply);

// draftWritten：除了默认带上的 @，写了东西没有；修改时看有没有改动
function draftWritten(d) {
  const text = d.text.trim();
  if (d.edit) return text !== d.was.text.trim() || d.atts.join() !== d.was.atts.join();
  return !!d.atts.length || (!!text && text !== d.to?.at.trim());
}

// replyLost：要回复（或者在改）的那一条已经没了，写好的发不出去
const replyLost = (d) => !!d && annVersion !== null && !anns.items.some((a) => a.id === (d.edit || d.to?.id || d.root));

// 要回复的那条回复被删了、原批注还在：改成回复原批注，写好的留着
function retargetReply() {
  const d = replyDraft;
  if (!d?.to || !replyLost(d) || !anns.items.some((a) => a.id === d.root)) return;
  if (!draftWritten(d)) d.text = '';
  d.to = null;
}

// 原批注已经没了的草稿，没有“回复”按钮可以点开它，打开这个文件时直接摆出来
function showLostReply() {
  if (replyDraft || !replyDrafts.size) return;
  const here = new Set(anns.items.flatMap((a) => [a.id, a.replyTo]));
  for (const [key, d] of replyDrafts) {
    if (d.project !== pid || d.fp !== cur.fp || here.has(d.root)) continue;
    replyDrafts.delete(key);
    replyDraft = d;
    return;
  }
}

function hasProjectDrafts(id) {
  return (pid === id && ((editor && editorWritten(editor)) || (replyDraft && draftWritten(replyDraft))))
    || draftKeys(`draft:${id}:`).length > 0;
}

function forgetProjectDrafts(id) {
  if (pid === id) {
    replyDraft?.controller?.abort();
    replyDraft = null;
    if (editor) closeEditor();
  }
  draftKeys(`draft:${id}:`).forEach((key) => dropDraft(key));
}

// storeReply 存下回复草稿，返回值和 storeEditor 一样
function storeReply(d) {
  const key = replyKey(d.edit || d.root, d.project);
  if (!draftWritten(d)) {
    if (d.stored) dropDraft(key);
    d.stored = false;
    return null;
  }
  const { root, fp, to, edit, text, atts, mentions, was, project } = d;
  d.stored = true;
  return saveDraft(key, { root, fp, to, edit, text, atts, mentions, was, project });
}

function stashReply(leaving = false) {
  const d = replyDraft;
  replyDraft = null;
  if (!d) return;
  d.controller?.abort();
  d.controller = null;
  const { uploading } = d;
  d.uploading = 0;
  d.project ??= pid;
  const saved = storeReply(d);
  if (saved === null) {
    if (uploading) toast('没读完的图片已取消');
    return;
  }
  replyDrafts.set(replyKey(d.edit || d.root, d.project), d);
  if (!d.sending) toast(stashNote(d.edit ? '修改' : '回复', saved, uploading, leaving), 4000);
}

// closeReply 收起回复框。发不出去的收起来就再也点不开了，先问一句，同意了才丢掉
async function closeReply() {
  const d = replyDraft;
  if (replyLost(d) && draftWritten(d)) {
    if (!await askConfirm('丢弃这条回复？', '原批注已经被作者删除，这条回复发不出去了。丢弃以后找不回来。', '丢弃') || replyDraft !== d) return;
    dropReply();
    return;
  }
  stashReply();
  renderComments();
}
function dropReply() {
  const d = replyDraft;
  dropDraft(replyKey(d.edit || d.root, d.project));
  replyDraft = null;
  renderComments();
}

function takeReply(id, fresh) {
  stashReply();
  const key = replyKey(id);
  replyDraft = replyDrafts.get(key) || { ...fresh, fp: cur?.fp, project: pid };
  replyDrafts.delete(key);
}

// repliedTo：r 回复的是别的回复时，返回被回复的人；回复的是原批注时返回 null。
// 记录里带着被回复的内容（quote），和原批注的作者、各个版本的文字对得上的，就是在回复原批注。
// name 是怎么写人名：页面上自己的后面带“（我）”，导出时不带
function repliedTo(r, name = nameOf) {
  const q = r.quote;
  const root = anns.items.find((x) => x.id === r.replyTo);
  if (!q || (root && q.author === root.author && root.history.some((h) => h.content.text === q.text))) return null;
  // 默认是“@用户名”开头的，前面只用再加“回复”两个字
  const at = [rawName(q.author, q.authorName), q.authorName].some((n) => n && r.content.text.startsWith(`@${n}`));
  // 原批注删了的，不再显示被回复的内容
  return { lead: at ? '回复 ' : `回复 ${name(q.author, q.authorName)}：`, text: root ? q.text : '' };
}

// replyTo 把正在写的回复换成回复 a 这一条（a 是空的就是回复原批注），默认 @ 对方。写到一半换人，写好的内容留着
function replyTo(a) {
  const d = replyDraft;
  if (d.sending) return;
  if (d.to?.at && d.text.startsWith(d.to.at)) {
    d.text = d.text.slice(d.to.at.length);
    d.mentions = d.mentions.filter((m) => m.id !== d.to.author || d.text.includes(`@${m.name}`));
  }
  d.to = a ? { id: a.id, author: a.author, name: nameOf(a.author, a.authorName), at: '' } : null;
  const name = a && a.author !== S.me.id && rawName(a.author, a.authorName);
  if (!name || d.text.includes(`@${name}`)) return;
  d.to.at = `@${name} `;
  d.text = d.to.at + d.text;
  d.mentions = [...d.mentions.filter((m) => m.id !== a.author), { id: a.author, name }];
}

// textHTML 是批注文字，@ 的人加上高亮（@ 我的更醒目）。文字里写的是 @ 时的用户名，对方改过名的就不高亮了
function textHTML(c) {
  const html = esc(c.text);
  const names = new Map();
  for (const id of c.mentions || []) {
    const name = rawName(id);
    if (name) names.set(esc('@' + name), id === S.me.id);
  }
  if (!names.size) return html;
  // 长的先匹配，"@小王子"不会被当成"@小王"
  const re = new RegExp([...names.keys()].sort((a, b) => b.length - a.length)
    .map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|'), 'g');
  return html.replace(re, (t) => `<span class="at ${names.get(t) ? 'me' : ''}">${t}</span>`);
}

// 批注内容：收起时附图只显示成 [图片]；展开时显示全文和附图
function contentHTML(c, open, emptyText) {
  const imgs = c.attachments || [];
  const text = c.text ? textHTML(c) : (imgs.length ? '' : `<span class="muted">${emptyText}</span>`);
  if (!open) return `${imgs.length ? `<span class="img-mark">[图片${imgs.length > 1 ? ` ×${imgs.length}` : ''}]</span> ` : ''}${text}`;
  return `${text}${imgs.length ? `<div class="atts">${imgs.map((n) => { const src = esc(inP(`/images/${n}`)); return `<a href="${src}" target="_blank" title="查看原图"><img src="${src}" data-name="${esc(n)}"></a>`; }).join('')}</div>` : ''}`;
}

// 缩略图显示得很小，画 360 宽就够清楚。画之前就按素材的比例占好位置，列表重画时不会跳
const THUMB_W = 360;
function thumbHeight() {
  const ratio = cur.shotRatio || (cur.kind === 'image' ? still.naturalHeight / still.naturalWidth : video.videoHeight / video.videoWidth || cur.height / cur.width);
  return Math.round(THUMB_W * (ratio || 9 / 16));
}

// 卡片：上面是批注人和时间；下面左边缩略图，右边依次是批注内容、时间码、按钮；回复在截图和内容下面，只缩进一点，占满整行。
function cardHTML(a, replies) {
  const open = expanded.has(a.id);
  const edited = a.history.length > 1
    ? btn('history', '历史', 'class="mini" data-act="history" title="改过，点开看修改历史"') : '';
  return `<div class="card ${open ? 'expanded' : ''} ${focused === a.id ? 'active' : ''}" data-id="${esc(a.id)}">
    <div class="card-head">
      <span class="author">${esc(nameOf(a.author, a.authorName))}</span>${newTag(a.id)}
      <span class="spacer"></span>${edited}
      <span class="muted">${fmtTime(a.created)}</span>
    </div>
    <div class="card-body ${cur.kind === 'audio' ? 'no-thumb' : ''}">
      ${cur.kind === 'audio' ? '' : `<div class="thumb">${a.content.shot ? `<canvas data-id="${esc(a.id)}" width="${THUMB_W}" height="${thumbHeight()}"></canvas><div class="no-shot late">截图还没传到</div>
        <button class="zoom" data-act="zoom" title="看大图：批注时的截图和标注" aria-label="看大图">${ico('zoom')}</button>` : '<div class="no-shot">没有截图</div>'}</div>`}
      <div class="card-main">
        <div class="text" data-act="expand" title="${open ? '点击收起' : '点击展开完整批注'}">${contentHTML(a.content, open, '（只有画面标注）')}${open ? '<div class="fold">收起</div>' : ''}</div>
        ${cur.kind === 'image' ? '' : `<div class="tc">${tc(a.content.frame)}</div>`}
        <div class="actions">${a.canEdit ? btn('edit', '修改', 'data-act="edit"') + btn('trash', '删除', 'data-act="delete" class="danger"') : ''}${btn('reply', '回复', 'data-act="reply"')}</div>
        <div class="history" hidden></div>
      </div>
    </div>
    ${replies.length ? `<div class="replies">${replies.map((r) => replyHTML(r, open)).join('')}</div>` : ''}
    ${replyDraft?.root === a.id ? replyBoxHTML() : ''}
  </div>`;
}

function replyHTML(r, open) {
  const to = repliedTo(r);
  return `<div class="reply" data-id="${esc(r.id)}">
    <div class="reply-head"><span class="author">${esc(nameOf(r.author, r.authorName))}</span>${newTag(r.id)}
      <span class="muted">${fmtTime(r.created)}${r.history.length > 1 ? ' · 已修改' : ''}</span></div>
    <div class="text" data-act="expand">${to ? `<span class="reply-to" title="${esc(to.text.slice(0, 120))}">${esc(to.lead)}</span>` : ''}${contentHTML(r.content, open, '')}</div>
    <div class="actions">${r.canEdit ? btn('edit', '修改', 'data-act="edit"') + btn('trash', '删除', 'data-act="delete" class="danger"') : ''}${btn('reply', '回复', `data-act="reply" title="回复 ${esc(nameOf(r.author, r.authorName))} 的这一条"`)}</div>
  </div>`;
}

// 原批注被删了的回复，单独归成一组
function orphanHTML(key, replies) {
  const open = expanded.has(key);
  return `<div class="card orphan ${open ? 'expanded' : ''}" data-orphan="${esc(key)}">
    <div class="orphan-head">原批注已被作者删除</div>
    ${replies.length ? `<div class="replies">${replies.map((r) => replyHTML(r, open)).join('')}</div>` : ''}
    ${replyDraft?.root === key ? replyBoxHTML() : ''}
  </div>`;
}

function replyBoxHTML() {
  const d = replyDraft;
  const lost = replyLost(d);
  const send = lost ? btn('trash', '丢弃', 'class="danger" data-rb="drop" title="这条回复发不出去了，丢掉它"')
    : d.uploading || d.sending ? btn('clock', d.uploading ? '读取' : '等待', 'disabled data-rb="send"')
      : d.edit ? btn('save', '保存', 'class="primary" data-rb="send"') : btn('send', '发送', 'class="primary" data-rb="send"');
  const why = d.edit ? '这条回复已经被删除，改动保存不了' : '这条回复发不出去了';
  return `<div class="reply-box">
    ${lost ? `<div class="error">${why}。需要的话先把文字复制走。</div>` : d.to ? `<div class="reply-to">回复 ${esc(d.to.name)}</div>` : ''}
    <textarea ${d.sending ? 'readonly' : ''} maxlength="${TEXT_MAX}" placeholder="写回复（输入 @ 提醒同事，可以直接粘贴图片），${S.os === 'darwin' ? '⌘' : 'Ctrl'}+回车发送">${esc(d.text)}</textarea>
    ${d.atts.length ? `<div class="reply-atts">${attHTML(d.atts, d.gone, 'data-rb="unatt"')}</div>` : ''}
    <div class="row"><span class="error" id="rb-err">${esc(d.error || '')}</span><span class="spacer"></span>
      ${lost ? '' : btn('save', '收起', 'data-rb="close" title="草稿留在本标签页，关页后清理（Esc）"') + btn('image', '图片', `data-rb="pick" title="添加图片，也可以直接粘贴" ${d.sending ? 'disabled' : ''}`)}
      ${send}</div>
  </div>`;
}

const imgCache = new Map();
function loadImg(name, project = pid) {
  const path = inP(`/images/${name}`, project);
  if (!imgCache.has(path)) {
    imgCache.set(path, new Promise((res, rej) => {
      const i = new Image();
      i.onload = () => res(i);
      i.onerror = () => { imgCache.delete(path); rej(new Error('图片还没同步过来')); };
      i.src = path;
    }));
  }
  return imgCache.get(path);
}

// paintShot 把截图和画面标注画到画布上，宽 w 像素
function paintShot(cv, img, strokes, w) {
  const h = Math.round((w * img.height) / img.width);
  cv.width = w;
  cv.height = h;
  const ctx = cv.getContext('2d');
  ctx.drawImage(img, 0, 0, w, h);
  drawStrokes(ctx, strokes, w, h);
}

async function drawThumb(cv) {
  const a = anns.items.find((x) => x.id === cv.dataset.id);
  if (!a) return;
  const file = cur;
  const box = cv.parentElement;
  let img;
  try {
    img = await loadImg(a.content.shot);
  } catch {
    box.classList.add('waiting'); // 同步时批注先到、图片后到，见 retryImages
    return;
  }
  box.classList.remove('waiting');
  file.shotRatio = img.height / img.width;
  paintShot(cv, img, a.content.strokes, THUMB_W);
}

// 展开后的附图也一样，没到时先占个位置
$('#comment-list').addEventListener('error', (e) => {
  if (e.target.matches('.atts img')) e.target.parentElement.classList.add('waiting');
}, true);

// retryImages 每次轮询时把还没到、又看得见的图片再取一次，到了就自己出来
function retryImages() {
  const view = $('#comment-list').getBoundingClientRect();
  const top = Math.max(view.top, 0) - 200;
  const bottom = Math.min(view.bottom, innerHeight) + 200;
  document.querySelectorAll('#comment-list .waiting').forEach((el) => {
    const r = el.getBoundingClientRect();
    if (r.bottom < top || r.top > bottom) return;
    const cv = el.querySelector('canvas');
    if (cv) { drawThumb(cv); return; }
    const att = el.querySelector('img');
    loadImg(att.dataset.name).then((img) => { att.src = img.src; el.classList.remove('waiting'); }).catch(() => {});
  });
}

// shotWhere 是截图的说明：视频写第几帧，图片没有时间
const shotWhere = (a) => (cur.kind === 'image' ? '批注时的原图' : `批注时的截图 · ${tc(a.content.frame)}（帧 ${a.content.frame}）`);

// openShot 看大图：批注时的截图加上画面标注。原片放不了的时候也能看清意见指的是哪里
async function openShot(a) {
  let img;
  try { img = await loadImg(a.content.shot); } catch { toast('截图还没传到，稍等一会儿'); return; }
  if (covered()) return;
  openModal('shot', `<h2>${shotWhere(a)}</h2>
    <canvas id="shot-big"></canvas>
    ${a.content.text ? `<p class="shot-text">${textHTML(a.content)}</p>` : ''}
    <div class="modal-actions">${btn('x', '关闭', 'class="primary" id="shot-close"')}</div>`);
  paintShot($('#shot-big'), img, a.content.strokes, Math.min(img.width, 2560));
  $('#shot-close').onclick = closeModal;
}

function focusAnn(id) {
  const a = anns.items.find((x) => x.id === id);
  if (!a || editor) return;
  focused = id;
  seekFrame(a.content.frame);
  document.querySelectorAll('.card').forEach((c) => c.classList.toggle('active', c.dataset.id === id));
  revealCard(id);
  showSavedShot();
  drawOverlay();
}

$('#comment-list').addEventListener('click', async (e) => {
  const card = e.target.closest('.card');
  if (!card || e.target.closest('a')) return;
  if (e.target.closest('.reply-box')) { onReplyBoxClick(e); return; }
  const root = anns.items.find((x) => x.id === card.dataset.id); // 原批注被删了的那组回复没有 root
  const a = anns.items.find((x) => x.id === e.target.closest('.reply')?.dataset.id) || root;
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (!act) {
    if (root) focusAnn(root.id);
    return;
  }
  try {
    if (act === 'zoom') { await openShot(root); return; }
    if (act === 'expand') {
      const key = card.dataset.id || card.dataset.orphan;
      if (expanded.has(key)) expanded.delete(key);
      else expanded.add(key);
      renderComments();
      return;
    }
    if (act === 'history') {
      const box = card.querySelector('.history');
      box.hidden = !box.hidden;
      box.innerHTML = a.history.slice(0, -1).reverse()
        .map((h) => `<div>${fmtTime(h.time)}：${esc(h.content.text || '（没有文字）')}</div>`).join('');
      return;
    }
    if (act === 'reply') {
      const key = card.dataset.id || card.dataset.orphan;
      if (!replyDraft || replyDraft.edit || replyDraft.root !== key) takeReply(key, { root: key, edit: null, text: '', atts: [], mentions: [] });
      const target = a === root ? null : a;
      if (replyDraft.to?.id !== target?.id) replyTo(target);
      renderComments();
      const ta = $('#comment-list .reply-box textarea');
      ta?.focus();
      ta?.setSelectionRange(ta.value.length, ta.value.length);
      return;
    }
    if (act === 'edit') {
      if (a.replyTo) {
        // 回复就在卡片里改，不进画面标注编辑器
        const was = { text: a.content.text, atts: a.content.attachments || [] };
        if (replyDraft?.edit !== a.id) takeReply(a.id, { root: a.replyTo, edit: a.id, text: was.text, atts: [...was.atts], mentions: mentionsOf(a.content), was });
        renderComments();
        $('#comment-list .reply-box textarea')?.focus();
        return;
      }
      if (editor) { toast('先发布或收起正在写的批注'); return; }
      focusAnn(a.id);
      openEditor('edit', a);
      return;
    }
    if (act === 'delete') {
      const what = a.replyTo ? '回复' : '批注';
      const preview = (a.content.text || '（没有文字）').slice(0, 60);
      const project = pid;
      const ok = await askConfirm(`删除这条${what}？`,
        `「${preview}」\n\n删除后，这条${what}会从讨论中移除，已有回复会保留。已导出的文件和其他人保存的副本不会改变。`, '删除');
      if (!ok) return;
      await post(inP(`/annotations/${a.id}/delete`, project));
      dropDraft(draftKey(project, 'edit', a.id));
      if (a.replyTo) dropDraft(replyKey(a.id, project));
      await loadAnns();
    }
  } catch (err) {
    tell(err.message);
  }
});

// ---------- 回复框 ----------

function onReplyBoxClick(e) {
  const act = e.target.closest('[data-rb]')?.dataset;
  if (!act || !replyDraft || replyDraft.sending) return;
  if (act.rb === 'unatt') {
    releaseDraftImage(replyDraft.atts.splice(+act.i, 1)[0]);
    storeReply(replyDraft);
    renderComments();
  } else if (act.rb === 'pick') $('#reply-file').click();
  else if (act.rb === 'drop' || act.rb === 'close') closeReply();
  else if (act.rb === 'send') sendReply();
}

const addReplyImages = (files) => stageImages(files, replyDraft, true);
// 选图片用页面上固定的文件框：放在回复框里的话，选图片时别人发了批注、列表一重画，选好的就丢了
$('#reply-file').onchange = (e) => { addReplyImages([...e.target.files]); e.target.value = ''; };

// 点回复框外面、按 Esc 就收起。写了内容时点播放器不收，方便边看边写；
// 在框里按下、拖到外面才松开的（选文字）也不算点外面。发不出去的不收，收起来就再也点不开了
let pressedInReply = false;
document.addEventListener('pointerdown', (e) => { pressedInReply = !!e.target.closest('.reply-box'); });
document.addEventListener('click', (e) => {
  if (!replyDraft || pressedInReply || replyLost(replyDraft)
    || e.target.closest('.reply-box, #reply-file, [data-act=reply], [data-act=edit], #mention-pop, #modal, #dialog')) return;
  if (e.target.closest('#stage') && draftWritten(replyDraft)) return;
  stashReply();
  renderComments();
});

async function sendReply() {
  const d = replyDraft, project = pid, target = cur;
  if (!d || d.sending || d.uploading || replyLost(d) || (d.project && d.project !== project)) return;
  const text = d.text.trim();
  const content = { text, attachments: [...d.atts], mentions: pickMentions(text, d.mentions) };
  const bad = contentError({ ...content, text: text === d.to?.at.trim() ? '' : text });
  if (bad) { $('#rb-err').textContent = bad; return; }
  const key = replyKey(d.edit || d.root, project);
  d.project ??= project;
  storeReply(d);
  const sent = draftRaw(key);
  d.sending = true;
  d.error = '';
  renderComments();
  try {
    if (d.atts.length) {
      d.gone = await prepareImages(content.attachments, project);
      if (d.gone.length) throw new Error(goneText(d.gone.length));
    }
    if (d.edit) await post(inP(`/annotations/${d.edit}/edit`, project), { content });
    else await post(inP('/annotations', project), { replyTo: d.to?.id || d.root, content });
    clearSentDraft(key, sent);
    if (replyDraft === d) replyDraft = null;
    if (pid === project && target === cur) await loadAnns();
  } catch (err) {
    d.error = err.message;
    if (replyDrafts.get(key) === d) toast('回复发送失败，已保留草稿');
  } finally {
    d.sending = false;
    if (replyDraft === d) renderComments();
  }
}

$('#comment-list').addEventListener('input', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  if (replyDraft) Object.assign(replyDraft, { text: e.target.value, error: '' });
  renderTextLimit(e.target, $('#rb-err'));
  onMentionInput(e.target);
});
$('#comment-list').addEventListener('paste', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  const files = pasteImages(e);
  if (files.length) addReplyImages(files);
});
$('#comment-list').addEventListener('keydown', (e) => {
  if (!e.target.matches('.reply-box textarea') || composing(e)) return;
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    sendReply();
  }
});

// ---------- @ 同事 ----------
// 写批注、回复时输入 @ 弹出成员列表，选中后插入“@用户名 ”，并记下这个人的设备 ID。
// 发布时只留下文字里还在的 @（pickMentions），删掉“@用户名”就等于不 @ 了。

const mentionPop = { el: $('#mention-pop'), ta: null, start: 0, items: [], sel: 0 };

// mentionsOf 是修改批注时草稿里已有的 @：设备 ID 和现在的用户名
const mentionsOf = (c) => (c?.mentions || []).map((id) => ({ id, name: rawName(id) })).filter((m) => m.name);
const pickMentions = (text, picked) => [...new Set((picked || []).filter((m) => text.includes(`@${m.name}`)).map((m) => m.id))];
const draftOf = (ta) => (ta.id === 'ed-text' ? editor : ta.closest('.reply-box') ? replyDraft : null);

function onMentionInput(ta) {
  const before = ta.value.slice(0, ta.selectionStart);
  const m = before.match(/@([^\s@]{0,20})$/);
  if (!m || !draftOf(ta)) { closeMention(); return; }
  const q = m[1].toLowerCase();
  // 在线的在前，名字开头就对上的在前
  const items = (S.people || []).filter((p) => p.name.toLowerCase().includes(q))
    .sort((a, b) => (b.online - a.online) || (b.name.toLowerCase().startsWith(q) - a.name.toLowerCase().startsWith(q)) || a.name.localeCompare(b.name, 'zh'))
    .slice(0, 8);
  if (!items.length) { closeMention(); return; }
  Object.assign(mentionPop, { ta, start: before.length - m[0].length, items, sel: 0 });
  renderMention();
}

function renderMention() {
  const { el, ta, items, sel } = mentionPop;
  el.innerHTML = items.map((p, i) => `<div class="mp-item ${i === sel ? 'sel' : ''}" data-i="${i}">
    <span class="dot ${p.online ? 'on' : ''}"></span>${esc(p.name)}<span class="muted">${esc(p.code)}</span></div>`).join('');
  el.hidden = false;
  // 放在输入框下面，下面放不下就放上面
  const r = ta.getBoundingClientRect();
  const h = el.offsetHeight;
  el.style.left = `${Math.max(8, Math.min(r.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${r.bottom + 4 + h > innerHeight ? r.top - h - 4 : r.bottom + 4}px`;
}

function closeMention() {
  mentionPop.el.hidden = true;
  mentionPop.ta = null;
}

function pickMention(i) {
  const { ta, start, items } = mentionPop;
  const p = items[i];
  const d = ta && draftOf(ta);
  if (!p || !d) { closeMention(); return; }
  const ins = `@${p.name} `;
  ta.value = ta.value.slice(0, start) + ins + ta.value.slice(ta.selectionStart);
  const caret = start + ins.length;
  ta.setSelectionRange(caret, caret);
  d.mentions = [...(d.mentions || []).filter((m) => m.id !== p.id), { id: p.id, name: p.name }];
  if (d === replyDraft) replyDraft.text = ta.value;
  closeMention();
  ta.focus();
}

$('#ed-text').addEventListener('input', (e) => {
  $('#ed-error').textContent = '';
  editorActions();
  renderTextLimit(e.target, $('#ed-limit'));
  onMentionInput(e.target);
});
// 捕获阶段处理，列表开着时上下键、回车、Tab 只给列表用（回车不换行，Ctrl+回车也不发送）；
// 正在选字的是给输入法的。Esc 在 main.js 里统一处理
document.addEventListener('keydown', (e) => {
  if (mentionPop.el.hidden || e.target !== mentionPop.ta || composing(e)) return;
  const n = mentionPop.items.length;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    mentionPop.sel = (mentionPop.sel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
    renderMention();
  } else if (e.key === 'Enter' || e.key === 'Tab') {
    pickMention(mentionPop.sel);
  } else {
    return;
  }
  e.preventDefault();
  e.stopPropagation();
}, true);
mentionPop.el.addEventListener('mousedown', (e) => {
  e.preventDefault(); // 不让输入框失去焦点
  const item = e.target.closest('[data-i]');
  if (item) pickMention(+item.dataset.i);
});
document.addEventListener('focusout', (e) => { if (e.target === mentionPop.ta) closeMention(); });
