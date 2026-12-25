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
  drawOverlay();
});

let textInput = null;
function placeTextInput(e, p) {
  removeTextInput();
  const wrap = $('#video-wrap');
  const r = wrap.getBoundingClientRect();
  const input = document.createElement('input');
  input.className = 'text-input';
  input.placeholder = '输入文字，回车确定';
  input.style.left = `${Math.min(e.clientX - r.left, r.width - 220)}px`;
  input.style.top = `${e.clientY - r.top}px`;
  wrap.appendChild(input);
  textInput = input;
  input.focus();
  const commit = () => {
    if (textInput !== input) return;
    const t = input.value.trim();
    removeTextInput();
    if (t && editor) {
      editor.strokes.push({ kind: 'text', color: editor.color, width: 4, points: [p], text: t });
      drawOverlay();
    }
  };
  input.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Enter') commit();
    if (ev.key === 'Escape') removeTextInput();
  });
  input.addEventListener('blur', commit);
}
function removeTextInput() {
  if (!textInput) return;
  const t = textInput;
  textInput = null;
  t.remove();
}

// ---------- 写批注 ----------

// mediaReady：文件加载出来了才能批注（视频要有画面截图，图片要有尺寸，音频要有时长）
const mediaReady = () => (cur.kind === 'image' ? still.naturalWidth > 0 && still.dataset.fp === cur.fp
  : cur.kind === 'audio' ? video.duration > 0 : video.videoWidth > 0);

function openEditor(mode, ann) {
  if (!cur || editor) return;
  if (mode === 'create' && !mediaReady()) {
    alert(`${noun()}还没加载出来，暂时不能批注。`);
    return;
  }
  if (mode === 'edit') seekFrame(ann.content.frame);
  else if (!video.paused) seekFrame(frameAtTime());
  editor = {
    mode,
    ann: ann?.id,
    frame: mode === 'edit' ? ann.content.frame : frame,
    strokes: structuredClone(ann?.content.strokes || []),
    attachments: [...(ann?.content.attachments || [])],
    tool: 'pen',
    color: '#ff3b30',
    draft: null,
    mentions: mentionsOf(ann?.content),
  };
  $('#ed-text').value = ann?.content.text || '';
  const where = { video: `${tc(editor.frame)}（帧 ${editor.frame}）`, audio: tc(editor.frame), image: '' }[cur.kind];
  $('#ed-frame').textContent = `${mode === 'edit' ? '修改' : '批注'} ${where}`;
  editorStatus();
  $('#ed-save').title = mode === 'edit' ? '保存修改' : '发布批注';
  $('#ed-error').textContent = '';
  $('#editor').hidden = false;
  $('#btn-annotate').disabled = true;
  if (cur.kind !== 'audio') overlay.classList.add('drawing'); // 音频没有画面可画
  renderAttachments();
  updateTools();
  drawOverlay();
  $('#ed-text').focus();
  editorTour();
}

// 截图上传时可取消。批注已经提交到服务端时，等待结果以免误以为已撤回。
function canLeaveEditor() {
  if (editor?.submitted) { toast('批注正在提交，请稍候'); return false; }
  return !editor || confirm('正在写的批注还没发布，确定离开吗？');
}
function editorStatus() {
  const d = editor;
  if (!d) return;
  const edit = d.mode === 'edit';
  const progress = d.uploading ? '上传图片中…' : d.sending ? (edit ? '保存中…' : '发布中…') : '';
  $('#ed-save').disabled = !!progress;
  $('#ed-cancel').disabled = !!d.submitted;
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
  drawOverlay();
}

function updateTools() {
  if (!editor) return;
  document.querySelectorAll('.tool').forEach((b) => b.classList.toggle('active', b.dataset.tool === editor.tool));
  document.querySelectorAll('.color').forEach((b) => b.setAttribute('aria-pressed', String(b.classList.toggle('active', b.dataset.color === editor.color))));
}
document.querySelectorAll('.tool').forEach((b) => { b.onclick = () => { editor.tool = b.dataset.tool; updateTools(); }; });
document.querySelectorAll('.color').forEach((b) => { b.onclick = () => { editor.color = b.dataset.color; updateTools(); }; });
$('#ed-undo').onclick = () => { editor?.strokes.pop(); drawOverlay(); };
$('#ed-cancel').onclick = () => { if (!editor?.submitted) closeEditor(); };

function draftController(d) {
  if (!d.controller && globalThis.AbortController) d.controller = new AbortController();
  return d.controller;
}

async function uploadImage(blob, project, signal) {
  if (signal?.aborted) throw new Error('已取消');
  return (await api(inP('/images', project), { method: 'POST', body: blob, signal })).name;
}

// 给每批附件固定项目和草稿。收起回复时停止未完成的上传，已完成的随草稿保留。
async function uploadImages(files, d, reply) {
  if (!d || d.sending) return;
  const project = pid;
  const controller = draftController(d);
  const current = () => pid === project && d === (reply ? replyDraft : editor) && !controller?.signal.aborted;
  const update = () => reply ? renderComments() : editorStatus();
  d.uploading = (d.uploading || 0) + 1;
  if (!reply) $('#ed-error').textContent = '';
  else d.error = '';
  update();
  try {
    for (const f of files) {
      if (!current()) return;
      if (!f.type.startsWith('image/')) continue;
      try {
        const name = await uploadImage(f, project, controller?.signal);
        if (!current()) return;
        (reply ? d.atts : d.attachments).push(name);
        if (!reply) renderAttachments();
      } catch (err) {
        if (!current()) return;
        if (reply) d.error = err.message;
        else $('#ed-error').textContent = err.message;
      }
    }
  } finally {
    if (current()) {
      d.uploading--;
      update();
    }
  }
}

const addAttachments = (files) => uploadImages(files, editor, false);
$('#ed-file').onchange = (e) => { addAttachments([...e.target.files]); e.target.value = ''; };
$('#ed-text').addEventListener('paste', (e) => {
  const files = [...(e.clipboardData?.files || [])];
  if (files.length) { e.preventDefault(); addAttachments(files); }
});

function renderAttachments() {
  $('#ed-attachments').innerHTML = editor.attachments
    .map((n, i) => `<div class="att"><img src="${inP(`/images/${n}`)}"><button data-i="${i}" title="移除">×</button></div>`).join('');
}
$('#ed-attachments').addEventListener('click', (e) => {
  const b = e.target.closest('button');
  if (b && editor) { editor.attachments.splice(+b.dataset.i, 1); renderAttachments(); }
});

// captureShot 是批注的截图：视频是当前帧，图片是原图，音频没有
async function captureShot(project, signal) {
  if (cur.kind === 'audio') return '';
  if (cur.kind === 'image') return imageShot(project, signal);
  return captureFrame(project, signal);
}

const canvasBlob = (c, type, q) => new Promise((res) => c.toBlob(res, type, q));

// 图片的截图就用原图：同一张图的批注共用一份（图片按内容去重），原主人不在时也看得到批注画在哪。
// 程序不收的格式（BMP、AVIF）或者超过 30MB 的，画成 PNG；还是太大就缩到长边 4096 像素存成 JPEG
async function imageShot(project, signal) {
  try {
    const blob = await (await fetch(still.src, { signal })).blob();
    if (blob.size <= 30 << 20) return await uploadImage(blob, project, signal);
  } catch { /* 下面重新画一张 */ }
  if (signal?.aborted) return '';
  const draw = (scale) => {
    const c = document.createElement('canvas');
    c.width = Math.round(still.naturalWidth * scale);
    c.height = Math.round(still.naturalHeight * scale);
    c.getContext('2d').drawImage(still, 0, 0, c.width, c.height);
    return c;
  };
  let blob = await canvasBlob(draw(1), 'image/png');
  if (blob.size > 30 << 20) blob = await canvasBlob(draw(Math.min(1, 4096 / Math.max(still.naturalWidth, still.naturalHeight))), 'image/jpeg', 0.92);
  return uploadImage(blob, project, signal);
}

// 截图取视频原始分辨率的当前帧，存成无损 PNG
async function captureFrame(project, signal) {
  if (video.seeking) await new Promise((resolve) => {
    const done = () => {
      video.removeEventListener('seeked', done);
      signal?.removeEventListener('abort', done);
      resolve();
    };
    video.addEventListener('seeked', done, { once: true });
    signal?.addEventListener('abort', done, { once: true });
  });
  if (signal?.aborted) return '';
  const c = document.createElement('canvas');
  c.width = video.videoWidth;
  c.height = video.videoHeight;
  c.getContext('2d').drawImage(video, 0, 0);
  const blob = await new Promise((res) => c.toBlob(res, 'image/png'));
  return uploadImage(blob, project, signal);
}

$('#ed-save').onclick = async () => {
  const d = editor, file = cur, project = pid;
  if (!d || !file || d.sending || d.uploading) return;
  const current = () => editor === d && cur === file && pid === project;
  d.sending = true;
  editorStatus();
  $('#ed-error').textContent = '';
  try {
    const text = $('#ed-text').value.trim();
    const content = { text, strokes: [...d.strokes], attachments: [...d.attachments], mentions: pickMentions(text, d.mentions) };
    if (!text && !content.strokes.length && !content.attachments.length) {
      throw new Error(file.kind === 'audio' ? '请写下文字或添加图片' : '请写下文字、画标记或添加图片');
    }
    const video = { fp: file.fp, name: file.name, owner: file.owner, ownerName: file.ownerName, fps: fps() };
    if (d.mode === 'create') {
      content.frame = d.frame;
      content.seconds = d.frame / video.fps;
      const shot = await captureShot(project, draftController(d)?.signal);
      if (!current()) return;
      if (shot) content.shot = shot;
    }
    d.submitted = true;
    editorStatus();
    const result = d.mode === 'create' ? await post(inP('/annotations', project), { video, content })
      : await post(inP(`/annotations/${d.ann}/edit`, project), { content });
    if (!current()) return;
    focused = d.ann || result.id;
    closeEditor();
    await loadAnns();
  } catch (err) {
    if (current()) $('#ed-error').textContent = err.message;
  } finally {
    d.submitted = d.sending = false;
    if (current()) editorStatus();
  }
};

// ---------- 批注列表 ----------

let annRequest = 0, appliedAnns = 0;
async function loadAnns() {
  if (!cur) return;
  const target = cur;
  const project = pid;
  const request = ++annRequest;
  try {
    const r = await api(inP(`/annotations?fp=${target.fp}`, project));
    if (cur !== target || pid !== project || request <= appliedAnns) return;
    appliedAnns = request;
    anns = r;
    annVersion = r.version;
    renderComments();
    drawOverlay();
    applyPendingFocus();
    readCurrentVideo();
  } catch { /* 下次轮询再试 */ }
}

function renderComments() {
  const list = $('#comment-list');
  if (!cur) {
    list.innerHTML = tourDemo ? demoCommentHTML() : '<div class="muted pad">还没有选视频、图片或音频</div>';
    $('#tl-markers').innerHTML = '';
    return;
  }
  drawWave(); // 波形上也标着批注的位置
  const { roots, replies, orphans } = threads();
  const total = totalFrames();
  $('#tl-markers').innerHTML = total
    ? roots.map((a) => `<div class="marker" data-id="${a.id}"
        style="left:${((a.content.frame + 0.5) / total) * 100}%"
        title="${esc(nameOf(a.author, a.authorName))}：${esc(a.content.text.slice(0, 40))}"></div>`).join('')
    : '';
  if (!anns.items.length && !anns.deleted.length) {
    list.innerHTML = `<div class="muted pad">${{
      video: '这个视频还没有批注。暂停到想说的那一帧，点"批注"或按 C。',
      image: '这张图片还没有批注。点"批注"或按 C，在图上标出位置、写下意见。',
      audio: '这段音频还没有批注。播放或者在波形上点到想说的地方，点"批注"或按 C。',
    }[cur.kind]}</div>`;
    return;
  }
  // 重画前记下回复框的输入位置，重画后还原，同步刷新时不打断正在写的回复
  const box = document.activeElement?.closest?.('.reply-box') ? document.activeElement : null;
  const caret = box ? [box.selectionStart, box.selectionEnd] : null;
  list.innerHTML = sortRoots(roots).map((a) => cardHTML(a, replies.get(a.id) || [])).join('')
    + [...orphans].map(([key, rs]) => orphanHTML(key, rs)).join('')
    + anns.deleted.map((d) => `<div class="deleted-row">${esc(d.authorName)} 删除了一条批注 · ${fmtTime(d.time)}</div>`).join('');
  list.querySelectorAll('canvas[data-id]').forEach(drawThumb);
  if (caret) {
    const ta = list.querySelector('.reply-box textarea');
    ta?.focus();
    ta?.setSelectionRange(...caret);
  }
  // 回复框重画过，@ 的列表跟到新的输入框上
  if (mentionPop.ta && !mentionPop.ta.isConnected) {
    const ta = list.querySelector('.reply-box textarea');
    if (ta && ta === document.activeElement) onMentionInput(ta);
    else closeMention();
  }
}

// 批注排序：默认按时间码（程序给的顺序就是），也可以按批注时间。回复始终按时间先后挂在原批注下面
function sortRoots(roots) {
  const mode = $('#sort-anns').value;
  if (mode === 'tc') return roots;
  const dir = mode === 'new' ? -1 : 1;
  return [...roots].sort((x, y) => dir * (x.created - y.created));
}

// 记住这台电脑上选的排序方式（浏览器存不了时就用默认的）
try {
  const saved = localStorage.getItem('annSort');
  if (saved && [...$('#sort-anns').options].some((o) => o.value === saved)) $('#sort-anns').value = saved;
} catch { /* 用默认排序 */ }
$('#sort-anns').addEventListener('change', () => {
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
let replyDraft = null;       // 正在写的回复：{ root, to, edit, text, atts, mentions }，to 是在回复哪一条回复，回复原批注时是 null

// 收起来的、写了内容的回复，再点"回复"或"修改"时接着写。键是在改的那条回复，或者回复所在的原批注
const replyDrafts = new Map();

// draftWritten：除了默认带上的 @，写了东西没有；修改时看有没有改动
function draftWritten(d) {
  const text = d.text.trim();
  if (d.edit) return text !== d.was.text.trim() || d.atts.join() !== d.was.atts.join();
  return !!d.atts.length || (!!text && text !== d.to?.at.trim());
}

const replyKey = (key, project = pid) => JSON.stringify([project, key]);

function hasProjectDrafts(id) {
  return (pid === id && (editor || replyDraft)) || [...replyDrafts.values()].some((d) => d.project === id);
}

function forgetProjectDrafts(id) {
  if (pid === id) {
    replyDraft?.controller?.abort();
    replyDraft = null;
    if (editor) closeEditor();
  }
  for (const [key, d] of replyDrafts) {
    if (d.project === id) replyDrafts.delete(key);
  }
}

function stashReply() {
  const d = replyDraft;
  replyDraft = null;
  if (!d) return;
  d.controller?.abort();
  d.controller = null;
  if (d.uploading) {
    d.uploading = 0;
    toast('未传完的图片已取消，请重新添加');
  }
  if (!draftWritten(d)) return;
  d.project ??= pid;
  replyDrafts.set(replyKey(d.edit || d.root, d.project), d);
  if (!d.sending) toast(`草稿已留在本页，再点“${d.edit ? '修改' : '回复'}”继续。刷新后会丢失。`);
}

function takeReply(key, fresh) {
  stashReply();
  const id = replyKey(key);
  replyDraft = replyDrafts.get(id) || { ...fresh, project: pid };
  replyDrafts.delete(id);
}

// repliedTo：r 回复的是别的回复时，返回被回复的人；回复的是原批注时返回 null。
// 记录里带着被回复的内容（quote），和原批注的作者、各个版本的文字对得上的，就是在回复原批注
function repliedTo(r) {
  const q = r.quote;
  const root = anns.items.find((x) => x.id === r.replyTo);
  if (!q || (root && q.author === root.author && root.history.some((h) => h.content.text === q.text))) return null;
  // 默认是"@昵称"开头的，前面只用再加"回复"两个字
  const at = [rawName(q.author, q.authorName), q.authorName].some((n) => n && r.content.text.startsWith(`@${n}`));
  // 原批注删了的，不再显示被回复的内容
  return { lead: at ? '回复 ' : `回复 ${nameOf(q.author, q.authorName)}：`, text: root ? q.text : '' };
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

// textHTML 是批注文字，@ 的人加上高亮（@ 我的更醒目）。文字里写的是 @ 时的昵称，对方改过名的就不高亮了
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
  return `${text}${imgs.length ? `<div class="atts">${imgs.map((n) => `<a href="${inP(`/images/${n}`)}" target="_blank" title="查看原图"><img src="${inP(`/images/${n}`)}"></a>`).join('')}</div>` : ''}`;
}

// 卡片：上面是批注人和时间；下面左边缩略图，右边依次是批注内容、时间码、按钮；回复在截图和内容下面，只缩进一点，占满整行。
function cardHTML(a, replies) {
  const open = expanded.has(a.id);
  const edited = a.history.length > 1
    ? btn('history', '历史', 'class="mini" data-act="history" title="改过，点开看修改历史"') : '';
  return `<div class="card ${open ? 'expanded' : ''} ${focused === a.id ? 'active' : ''}" data-id="${a.id}">
    <div class="card-head">
      <span class="author">${esc(nameOf(a.author, a.authorName))}</span>
      <span class="spacer"></span>${edited}
      <span class="muted">${fmtTime(a.created)}</span>
    </div>
    <div class="card-body ${cur.kind === 'audio' ? 'no-thumb' : ''}">
      ${cur.kind === 'audio' ? '' : `<div class="thumb">${a.content.shot ? `<canvas data-id="${a.id}"></canvas>` : '<div class="no-shot">没有截图</div>'}</div>`}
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
  return `<div class="reply" data-id="${r.id}">
    <div class="reply-head"><span class="author">${esc(nameOf(r.author, r.authorName))}</span>
      <span class="muted">${fmtTime(r.created)}${r.history.length > 1 ? ' · 已修改' : ''}</span></div>
    <div class="text" data-act="expand">${to ? `<span class="reply-to" title="${esc(to.text.slice(0, 120))}">${esc(to.lead)}</span>` : ''}${contentHTML(r.content, open, '')}</div>
    <div class="actions">${r.canEdit ? btn('edit', '修改', 'data-act="edit"') + btn('trash', '删除', 'data-act="delete" class="danger"') : ''}${btn('reply', '回复', `data-act="reply" title="回复 ${esc(nameOf(r.author, r.authorName))} 的这一条"`)}</div>
  </div>`;
}

// 原批注被删了的回复，单独归成一组
function orphanHTML(key, replies) {
  const open = expanded.has(key);
  return `<div class="card orphan ${open ? 'expanded' : ''}" data-orphan="${key}">
    <div class="orphan-head">原批注已被作者删除</div>
    <div class="replies">${replies.map((r) => replyHTML(r, open)).join('')}</div>
    ${replyDraft?.root === key ? replyBoxHTML() : ''}
  </div>`;
}

function replyBoxHTML() {
  const d = replyDraft;
  return `<div class="reply-box">
    ${d.to ? `<div class="reply-to">回复 ${esc(d.to.name)}</div>` : ''}
    <textarea ${d.sending ? 'readonly' : ''} placeholder="写回复（输入 @ 提醒同事，可以直接粘贴图片），${S.os === 'darwin' ? '⌘' : 'Ctrl'}+Enter 发送">${esc(d.text)}</textarea>
    ${d.atts.length ? `<div class="reply-atts">${d.atts.map((n, i) => `<div class="att"><img src="${inP(`/images/${n}`)}"><button data-rb="unatt" data-i="${i}" title="移除">×</button></div>`).join('')}</div>` : ''}
    <div class="row"><span class="error" id="rb-err">${esc(d.error || '')}</span><span class="spacer"></span>
      <label class="btn" title="添加图片，也可以直接粘贴">${ico('image')}<span>添加图片</span><input type="file" accept="image/*" multiple hidden data-rb="file" ${d.sending ? 'disabled' : ''}></label>
      ${d.uploading || d.sending ? btn('clock', d.uploading ? '上传图片中…' : '发送中…', 'disabled data-rb="send"') : d.edit ? btn('save', '保存', 'class="primary" data-rb="send"') : btn('send', '发送', 'class="primary" data-rb="send"')}</div>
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

async function drawThumb(cv) {
  const a = anns.items.find((x) => x.id === cv.dataset.id);
  if (!a) return;
  try {
    const img = await loadImg(a.content.shot);
    // 缩略图显示得很小，画 360 宽就够清楚
    const w = 360;
    const h = Math.round((w * img.height) / img.width);
    cv.width = w;
    cv.height = h;
    const ctx = cv.getContext('2d');
    ctx.drawImage(img, 0, 0, w, h);
    drawStrokes(ctx, a.content.strokes, w, h);
  } catch {
    cv.remove();
  }
}

function focusAnn(id) {
  const a = anns.items.find((x) => x.id === id);
  if (!a || editor) return;
  focused = id;
  seekFrame(a.content.frame);
  document.querySelectorAll('.card').forEach((c) => c.classList.toggle('active', c.dataset.id === id));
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
      if (editor) return;
      focusAnn(a.id);
      openEditor('edit', a);
      return;
    }
    if (act === 'delete') {
      const what = a.replyTo ? '回复' : '批注';
      const preview = (a.content.text || '（没有文字）').slice(0, 60);
      const ok = await askConfirm(`删除这条${what}？`,
        `「${preview}」\n\n删除后，这条${what}会从讨论中移除，已有回复会保留。已导出的文件和其他人保存的副本不会改变。`, '删除');
      if (!ok) return;
      await post(inP(`/annotations/${a.id}/delete`));
      await loadAnns();
    }
  } catch (err) {
    alert(err.message);
  }
});

// ---------- 回复框 ----------

async function onReplyBoxClick(e) {
  const btn = e.target.closest('[data-rb]');
  if (!btn || !replyDraft || replyDraft.sending) return;
  if (btn.dataset.rb === 'unatt') {
    replyDraft.atts.splice(+btn.dataset.i, 1);
    renderComments();
  } else if (btn.dataset.rb === 'send') {
    sendReply();
  }
}

// 点回复框外面、按 Esc 就收起。写了内容时点播放器不收，方便边看边写；
// 在框里按下、拖到外面才松开的（选文字）也不算点外面
let pressedInReply = false;
document.addEventListener('pointerdown', (e) => { pressedInReply = !!e.target.closest('.reply-box'); });
document.addEventListener('click', (e) => {
  if (!replyDraft || pressedInReply || e.target.closest('.reply-box, [data-act=reply], [data-act=edit], #mention-pop, #modal')) return;
  if (e.target.closest('#stage') && draftWritten(replyDraft)) return;
  stashReply();
  renderComments();
});

async function sendReply() {
  const d = replyDraft, project = pid, target = cur;
  if (!d || d.sending || d.uploading || (d.project && d.project !== project)) return;
  const text = d.text.trim();
  if ((!text || text === d.to?.at.trim()) && !d.atts.length) {
    $('#rb-err').textContent = '请写下文字或添加图片';
    return;
  }
  const key = replyKey(d.edit || d.root, project);
  d.sending = true;
  d.error = '';
  renderComments();
  try {
    const content = { text, attachments: [...d.atts], mentions: pickMentions(text, d.mentions) };
    if (d.edit) await post(inP(`/annotations/${d.edit}/edit`, project), { content });
    else await post(inP('/annotations', project), { replyTo: d.to?.id || d.root, content });
    if (replyDrafts.get(key) === d) replyDrafts.delete(key);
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

const addReplyImages = (files) => uploadImages(files, replyDraft, true);

$('#comment-list').addEventListener('input', (e) => {
  if (replyDraft && e.target.matches('.reply-box textarea')) replyDraft.text = e.target.value;
  if (e.target.matches('.reply-box textarea')) onMentionInput(e.target);
});
$('#comment-list').addEventListener('change', (e) => {
  if (e.target.matches('[data-rb=file]')) {
    addReplyImages([...e.target.files]);
    e.target.value = '';
  }
});
$('#comment-list').addEventListener('paste', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  const files = [...(e.clipboardData?.files || [])];
  if (files.length) {
    e.preventDefault();
    addReplyImages(files);
  }
});
$('#comment-list').addEventListener('keydown', (e) => {
  if (!e.target.matches('.reply-box textarea')) return;
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    sendReply();
  } else if (e.key === 'Escape') {
    stashReply();
    renderComments();
  }
});

// ---------- @ 同事 ----------
// 写批注、回复时输入 @ 弹出成员列表，选中后插入"@昵称 "，并记下这个人的设备 ID。
// 发布时只留下文字里还在的 @（pickMentions），删掉"@昵称"就等于不 @ 了。

const mentionPop = { el: $('#mention-pop'), ta: null, start: 0, items: [], sel: 0 };

// mentionsOf 是修改批注时草稿里已有的 @：设备 ID 和现在的昵称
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

$('#ed-text').addEventListener('input', (e) => onMentionInput(e.target));
// 捕获阶段处理，列表开着时上下键、回车、Tab、Esc 只给列表用（回车不换行，Ctrl+Enter 也不发送）
document.addEventListener('keydown', (e) => {
  if (mentionPop.el.hidden || e.target !== mentionPop.ta) return;
  const n = mentionPop.items.length;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    mentionPop.sel = (mentionPop.sel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
    renderMention();
  } else if (e.key === 'Enter' || e.key === 'Tab') {
    pickMention(mentionPop.sel);
  } else if (e.key === 'Escape') {
    closeMention();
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
