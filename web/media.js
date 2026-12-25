'use strict';

// selectVideo 打开一个视频。ref 是批注里记的视频信息（从提醒打开时给）：谁的列表里都找不到这个视频时
// （比如主人离线、这次运行没见过他），用它打开一个只能看批注的占位，视频出现后 refresh 会重新打开。
function selectVideo(ownerId, fp, ref, entry) {
  if (!canLeaveEditor()) return false;
  let { v, ownerName } = findVideo(ownerId, fp);
  v ||= entry;
  if (!v && ref) {
    v = { fp, name: ref.name, fps: ref.fps, size: 0, versions: 1, version: 1, placeholder: true };
    ownerName = personName(ownerId, ref.ownerName);
  }
  if (!v) return false;
  closeEditor();
  stashReply();
  appliedState = stateSeq;
  cur = { ...v, kind: kindOfV(v), owner: ownerId, ownerName };
  focused = null;
  frame = 0;
  annVersion = null;
  anns = { items: [], deleted: [] };
  $('#empty-hint').hidden = true;
  $('#player').hidden = false;
  applyKind();
  renderTitle();
  renderMeta();
  if (v.placeholder) {
    videoOffline = true;
    clearMedia();
    showMsg(`${noun()}所在的电脑不在线，只能看批注${cur.kind === 'audio' ? '' : '和截图'}。${ownerName || '对方'}上线后会自动加载。`);
  } else if (v.missing) {
    videoOffline = false;
    clearMedia();
    showMsg(`这个版本的文件已经不在${ownerName}的电脑上了，只能查看批注${cur.kind === 'audio' ? '' : '和截图'}。`);
  } else {
    reloadVideo();
  }
  renderVersionBar();
  lastListKey = '';
  renderVideos();
  renderComments();
  onFrameChanged();
  loadAnns();
  return true;
}

// reloadVideo 打开当前文件：视频、音频交给 <video>，图片交给 <img>
function reloadVideo() {
  videoOffline = false;
  showMsg('');
  const src = inP(`/stream/${cur.fp}?owner=${encodeURIComponent(cur.owner)}`);
  if (cur.kind === 'image') {
    clearMedia();
    still.dataset.fp = cur.fp;
    still.src = src;
  } else {
    still.removeAttribute('src');
    video.src = src;
  }
}

function clearMedia() {
  video.removeAttribute('src');
  video.load();
  still.removeAttribute('src');
  delete still.dataset.fp;
}

// applyKind 按当前文件的类型切换播放区（见 style.css 里的 #player[data-kind]）和按钮说明
function applyKind() {
  $('#player').dataset.kind = cur.kind;
  wave = null;
  $('#btn-annotate').title = cur.kind === 'image' ? '在图上标注（快捷键 C）' : cur.kind === 'audio' ? '批注这个时间点（快捷键 C）' : '批注这一帧（快捷键 C）';
  $('#btn-play').title = cur.kind === 'audio' ? '播放 / 暂停（空格）；← → 前后 1 秒，按住 Shift 一次 10 秒' : '播放 / 暂停（空格）；← → 逐帧，按住 Shift 一次 10 帧';
}

// renderMeta 是控制栏中间灰字：视频的分辨率、帧率、编码；图片的尺寸；音频的格式。图片尺寸和音频时长要等浏览器读出来
function renderMeta() {
  if (!cur) return;
  const v = cur;
  const meta = [];
  let warn = '';
  const fmt = extOf(v.name).slice(1).toUpperCase();
  if (v.kind === 'image') {
    if (still.naturalWidth && still.dataset.fp === v.fp) meta.push(`${still.naturalWidth}×${still.naturalHeight}`);
    meta.push(fmt);
  } else if (v.kind === 'audio') {
    meta.push(fmt);
  } else {
    if (v.width) meta.push(`${v.width}×${v.height}`);
    if (v.fps) meta.push(`${Math.round(v.fps * 100) / 100} fps`);
    if (v.codec) meta.push(v.codec);
    if (!v.fps) warn = '读不到帧率，按 25fps 计算';
    else if (v.vfr) warn = '可变帧率素材，帧号可能不准';
  }
  $('#video-meta').textContent = meta.join(' · ') + (warn ? ` · ${warn}` : '');
  $('#video-meta').classList.toggle('warn', !!warn);
}

// 标题：先是带版本号的名称，后面灰字是本地文件名
// 控制栏左边：带版本号的名称（自己的视频后面跟着"改名""版本"），下面灰字是本地文件名、分享者、大小、版本数
function renderTitle() {
  const mine = cur.owner === S.me.id;
  const title = `<span class="vname" title="${esc(versionedName(cur))}">${esc(versionedName(cur))}</span>`
    + (mine ? btn('rename', '改名', `class="mini" data-ver="rename" title="修改${noun()}名称"`) + btn('layers', '版本', `class="mini" data-ver="adjust" title="调整版本：归到别的${noun()}下面，或者单独拆出来"`) : '');
  const sub = [cur.name, `${personName(cur.owner, cur.ownerName)} 分享${cur.backup ? '（备份版）' : ''}`];
  if (cur.size) sub.push(fmtBytes(cur.size));
  if (cur.holders?.length) sub.push(`备份在${cur.holders.join('、')}`);
  if (cur.versions > 1) sub.push(`共 ${cur.versions} 个版本`);
  if ($('#video-title').innerHTML !== title) $('#video-title').innerHTML = title;
  $('#video-sub').textContent = sub.join(' · ');
  $('#video-sub').title = $('#video-sub').textContent;
}

// 视频上方的提示，只给分享者自己看：疑似新版本、需要确认时；文件名里的版本号比按顺序该有的小时
function renderVersionBar() {
  const bar = $('#version-bar');
  let html = '';
  if (cur && cur.owner === S.me.id && cur.suggest) {
    html += `<div class="vb-row"><span>这个文件和「${esc(cur.suggest)}」名字相近，是它的新版本吗？</span>
      ${btn('check', '是的', 'class="primary" data-ver="yes" title="是，归为新版本"')}${btn('x', '不是', 'data-ver="no"')}</div>`;
  }
  if (cur && cur.owner === S.me.id && !cur.missing && cur.fileVer && cur.fileVer !== cur.version) {
    // 上一个版本：同组里号比它小的最大的那个
    const prev = Math.max(...(S.mine || []).filter((v) => v.group === cur.group && v.version < cur.version).map((v) => v.version));
    html += `<div class="vb-row"><span>文件名里是 ${verLabel(cur.fileVer)}，${Number.isFinite(prev) ? `但它比 ${verLabel(prev)} 新，` : ''}按顺序应该是 ${verLabel(cur.version)}。</span>
      ${btn('rename', '改正', `class="primary" data-ver="fixname" title="把文件名改成 ${esc(fixedName(cur))}"`)}</div>`;
  }
  if (bar.innerHTML !== html) bar.innerHTML = html;
  bar.hidden = !html;
}

// fixedName 是"改正"以后的文件名：把文件名里偏小的版本号换成程序编的号
const fixedName = (v) => withVersion(v.name.replace(/\.[^.]+$/, ''), v.version) + extOf(v.name);

async function fixVersionName() {
  const to = fixedName(cur);
  const ok = await askConfirm('改正文件名', `「${cur.name}」改成「${to}」。\n\n剪辑软件工程里引用了这个文件的，会显示素材离线。批注不受影响。`, '改正', 'rename');
  if (!ok) return;
  try {
    await post(inP('/versions/fixname'), { fp: cur.fp });
    lastListKey = '';
    await refresh();
    toast(`已改成「${to}」`);
  } catch (err) {
    alert(err.message);
  }
}

$('#player').addEventListener('click', async (e) => {
  const act = e.target.closest('button')?.dataset.ver;
  if (!act || !cur) return;
  if (act === 'adjust' || act === 'rename') {
    const selected = cur;
    const data = S.project.folded?.[S.me.id] != null ? await readCatalog() : S.project;
    if (!data || cur !== selected || modalKind) return;
    if (act === 'adjust') openAdjustVersion(data.mine); else openRename(data.mine);
    return;
  }
  if (act === 'fixname') { fixVersionName(); return; }
  try {
    await post(inP('/versions/answer'), { fp: cur.fp, yes: act === 'yes' });
    lastListKey = '';
    await refresh();
  } catch (err) {
    alert(err.message);
  }
});

function openAdjustVersion(mine) {
  // 视频、图片、音频之间不能互相归成版本
  const others = groupVersions(mine || []).filter((vs) => vs[0].group !== cur.group && kindOfV(vs[0]) === cur.kind);
  const options = (cur.versions > 1 ? `<option value="">单独作为一个${noun()}</option>` : '')
    + others.map((vs) => `<option value="${vs[0].group}">${esc(videoName(vs[0]))}（${vs[0].versions} 个版本）</option>`).join('');
  openModal('version', `
    <h2>调整版本</h2>
    <p class="muted">把「${esc(cur.name)}」归到哪个${noun()}下面，作为它的一个版本？版本号按文件修改时间排列，每个版本的批注各自独立。</p>
    <div class="field">${options ? `<select id="vm-group">${options}</select>` : `<p>你没有其他${noun()}可以归入。</p>`}</div>
    <div class="modal-actions"><span class="error" id="vm-err"></span>${btn('x', '取消', 'id="vm-cancel"')}
      ${btn('check', '确定', `class="primary" id="vm-ok" ${options ? '' : 'disabled'}`)}</div>`);
  $('#vm-cancel').onclick = closeModal;
  $('#vm-ok').onclick = async () => {
    try {
      await post(inP('/versions/move'), { fp: cur.fp, group: $('#vm-group').value });
      closeModal();
      lastListKey = '';
      await refresh();
    } catch (e) {
      $('#vm-err').textContent = e.message;
    }
  };
}

const extOf = (name) => (name.match(/\.[^.]+$/) || [''])[0];
const BAD_CHARS = /[\\/:*?"<>|\u0000-\u001f]/;

// 改名：视频名称是整个版本组的名称；可以顺便把本机文件改成"名称_v版本号"
function openRename(mine) {
  const members = (mine || []).filter((v) => v.group === cur.group).sort((a, b) => a.version - b.version);
  const latest = members[members.length - 1] || cur;
  // 默认值：已有名称，否则用最新版本的文件名去掉扩展名和末尾的版本号
  const initial = cur.title || baseName(latest.name);
  openModal('rename', `
    <h2>修改${noun()}名称</h2>
    <div class="field"><label>${noun()}名称（同事看到的名字），例如 LAX43_EP03</label>
      <input type="text" id="rn-name" maxlength="100" value="${esc(initial)}"></div>
    <label class="row"><input type="checkbox" id="rn-files" checked> 同时把我电脑上的文件改名为"名称_v版本号"</label>
    <div id="rn-preview" class="muted" style="margin-top:8px"></div>
    <p class="muted">改名不影响批注。如果这个文件被剪辑软件的工程引用，改名后工程里会显示素材离线。</p>
    <div class="modal-actions"><span class="error" id="rn-err"></span>${btn('x', '取消', 'id="rn-cancel"')}${btn('save', '保存', 'class="primary" id="rn-ok"')}</div>`);
  const check = () => {
    const name = $('#rn-name').value.trim();
    let err = '';
    if (!name) err = '名称不能为空';
    else if (BAD_CHARS.test(name) || name.endsWith('.')) err = '名称不能包含 \\ / : * ? " < > |，也不能以句点结尾';
    $('#rn-err').textContent = err;
    $('#rn-preview').innerHTML = !err && $('#rn-files').checked
      ? members.map((v) => (v.missing
        ? `<div>${verLabel(v.version)}：文件已经不在了，跳过</div>`
        : `<div>${esc(v.name)} → <b>${esc(`${name}_${verLabel(v.version)}${extOf(v.name)}`)}</b></div>`)).join('')
      : '';
    return !err;
  };
  $('#rn-name').addEventListener('input', check);
  $('#rn-files').addEventListener('change', check);
  $('#rn-cancel').onclick = closeModal;
  $('#rn-ok').onclick = async () => {
    if (!check()) return;
    try {
      const r = await post(inP('/versions/rename'), { group: cur.group, name: $('#rn-name').value.trim(), renameFiles: $('#rn-files').checked });
      closeModal();
      lastListKey = '';
      await refresh();
      if (r.failed?.length) alert(`${noun()}名称已修改，但有文件没能改名：\n${r.failed.join('\n')}`);
    } catch (e) {
      $('#rn-err').textContent = e.message;
    }
  };
  check();
  $('#rn-name').select();
}

function showMsg(t) {
  $('#video-msg').hidden = !t;
  $('#video-msg').textContent = t;
}

// 放不了、显示不了：先看是对方不在线，还是浏览器不支持这个格式
async function onMediaError(src) {
  if (!cur) return;
  const fp = cur.fp;
  let offline = false;
  try {
    const r = await fetch(src, { headers: { Range: 'bytes=0-0' } });
    offline = !r.ok;
  } catch { offline = true; }
  if (!cur || cur.fp !== fp) return;
  videoOffline = offline;
  const cannot = {
    video: `浏览器无法播放这个文件${cur.codec ? `（编码 ${cur.codec}）` : ''}。目前只支持浏览器能直接解码的格式，比如 H.264 编码的 MP4。`,
    image: '浏览器无法显示这张图片，文件可能损坏了，或者扩展名和实际格式不一样。',
    audio: '浏览器无法播放这个音频，文件可能损坏了，或者扩展名和实际格式不一样。',
  };
  showMsg(offline
    ? `${noun()}所在的电脑不在线，暂时${cur.kind === 'image' ? '看不了' : '不能播放'}。对方上线后会自动恢复，批注${cur.kind === 'audio' ? '' : '和截图'}仍然可以查看。`
    : cannot[cur.kind]);
}
video.addEventListener('error', () => { if (cur && cur.kind !== 'image' && video.error) onMediaError(video.src); });
still.addEventListener('error', () => { if (cur && cur.kind === 'image' && still.dataset.fp === cur.fp && still.getAttribute('src')) onMediaError(still.src); });
still.addEventListener('load', () => { layoutVideo(); renderMeta(); mediaTour(); });

// ---------- 画面尺寸 ----------

function layoutVideo() {
  if (!cur) {
    if (tourDemo) layoutDemo();
    return;
  }
  const area = $('#video-area');
  let w = area.clientWidth;
  let h;
  if (cur.kind === 'audio') {
    // 音频：波形占满宽度，高度不超过宽度的 3/10
    h = Math.min(area.clientHeight, Math.max(120, w * 0.3));
  } else {
    let ratio = cur.width && cur.height ? cur.width / cur.height : 16 / 9;
    if (cur.kind === 'image' && still.naturalWidth && still.dataset.fp === cur.fp) ratio = still.naturalWidth / still.naturalHeight;
    else if (cur.kind === 'video' && video.videoWidth && video.videoHeight) ratio = video.videoWidth / video.videoHeight;
    h = w / ratio;
    if (h > area.clientHeight) {
      h = area.clientHeight;
      w = h * ratio;
    }
  }
  const wrap = $('#video-wrap');
  wrap.style.width = `${w}px`;
  wrap.style.height = `${h}px`;
  const dpr = window.devicePixelRatio || 1;
  overlay.width = Math.round(w * dpr);
  overlay.height = Math.round(h * dpr);
  if (cur.kind === 'audio') {
    waveCv.width = Math.round(w * dpr);
    waveCv.height = Math.round(h * dpr);
    drawWave();
  }
  drawOverlay();
}
new ResizeObserver(layoutVideo).observe($('#video-area'));
video.addEventListener('loadedmetadata', layoutVideo);

// ---------- 帧和播放 ----------

function setFrame(f) {
  if (f === frame) return;
  frame = f;
  onFrameChanged();
}

function onFrameChanged() {
  $('#tc').textContent = tc(frame);
  const total = totalFrames();
  // 音频这里写总时长
  $('#frame-no').textContent = !total ? '' : cur?.kind === 'audio' ? `共 ${tc(total)}` : `帧 ${frame} / ${total - 1}`;
  $('#tl-progress').style.width = total ? `${Math.min(100, ((frame + 1) / total) * 100)}%` : '0';
  drawOverlay();
  drawWave();
}

// requestVideoFrameCallback 能拿到真正显示出来的那一帧的时间
let rvfc = null;
function onVideoFrame(now, meta) {
  setFrame(Math.round(meta.mediaTime * fps()));
  rvfc = video.requestVideoFrameCallback(onVideoFrame);
}
if ('requestVideoFrameCallback' in HTMLVideoElement.prototype) {
  video.addEventListener('loadedmetadata', () => {
    if (rvfc !== null) video.cancelVideoFrameCallback(rvfc);
    rvfc = video.requestVideoFrameCallback(onVideoFrame);
  });
} else {
  const sync = () => setFrame(Math.floor(video.currentTime * fps() + 1e-6));
  video.addEventListener('timeupdate', sync);
  video.addEventListener('seeked', sync);
}

function seekFrame(f) {
  if (!cur) return;
  if (cur.kind === 'image') { setFrame(0); return; }
  const total = totalFrames();
  f = Math.max(0, total ? Math.min(f, total - 1) : f);
  video.pause();
  // 跳到这一帧显示区间的中间，避免浮点误差落到前一帧
  video.currentTime = (f + 0.5) / fps();
  setFrame(f);
}

function togglePlay() {
  if (!cur || editor || cur.kind === 'image') return;
  if (video.paused) {
    focused = null;
    video.play().catch(() => {});
  } else {
    video.pause();
  }
}

const frameAtTime = () => Math.floor(video.currentTime * fps() + 1e-4);

video.addEventListener('play', () => { setBtn($('#btn-play'), 'pause', '暂停'); drawOverlay(); audioTick(); });

// 音频没有画面帧，requestVideoFrameCallback 不会触发：播放时每次刷新屏幕读一次当前时间，波形上的播放位置跟着走
let audioRAF = null;
function audioTick() {
  if (audioRAF !== null || cur?.kind !== 'audio') return;
  const step = () => {
    audioRAF = null;
    if (cur?.kind !== 'audio') return;
    setFrame(frameAtTime());
    if (!video.paused) audioRAF = requestAnimationFrame(step);
  };
  audioRAF = requestAnimationFrame(step);
}
for (const ev of ['seeked', 'timeupdate', 'durationchange']) {
  video.addEventListener(ev, () => {
    if (cur?.kind !== 'audio') return;
    setFrame(frameAtTime());
    if (ev === 'durationchange') { onFrameChanged(); renderComments(); } // 时长出来了：总时长、时间轴上的批注位置
  });
}
// 播放中的帧回调可能被节流，暂停时以当前时间为准对齐到整帧，保证画面和帧号一致
video.addEventListener('pause', () => {
  setBtn($('#btn-play'), 'play', '播放');
  if (!video.seeking) seekFrame(frameAtTime());
});
$('#btn-play').onclick = togglePlay;
video.addEventListener('click', () => {
  if (cur?.kind === 'video' && !modalKind && !videoOffline && !cur.missing && !cur.placeholder) togglePlay();
});
$('#btn-annotate').onclick = () => openEditor('create');

$('#timeline').addEventListener('click', (e) => {
  const m = e.target.closest('.marker');
  if (m) { focusAnn(m.dataset.id); return; }
  if (editor) return;
  const r = e.currentTarget.getBoundingClientRect();
  seekFrame(Math.floor(((e.clientX - r.left) / r.width) * totalFrames()));
});

document.addEventListener('keydown', (e) => {
  if (e.target.matches('input, textarea, select, [contenteditable=true]') || !cur || modalKind || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === ' ' && e.target.closest('.member-toggle, #tab-menu')) return;
  // 视频一次一帧（Shift 10 帧），音频一次 1 秒（Shift 10 秒），图片没有
  const step = (cur.kind === 'audio' ? AUDIO_FPS : 1) * (e.shiftKey ? 10 : 1);
  if (e.key === ' ') { e.preventDefault(); togglePlay(); }
  else if (e.key === 'ArrowLeft' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame - step); }
  else if (e.key === 'ArrowRight' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame + step); }
  else if ((e.key === 'c' || e.key === 'C') && !editor) { e.preventDefault(); openEditor('create'); }
  else if (e.key === 'Escape' && editor && !editor.submitted) closeEditor();
});

// ---------- 音频波形 ----------
// 浏览器把整个音频读下来解码，按画布宽度取每一段的峰值画成竖条；播放过的部分换个颜色。
// 解码结果降到 8000Hz，只为看个大概的起伏。浏览器解码时先按原采样率整个解出来，48kHz 立体声一分钟要 23MB 内存，
// 所以太长（超过 20 分钟）、太大的不画，只画一条线，照样能点、能拖。

const WAVE_RATE = 8000;
const WAVE_BARS = 2000;              // 存下来的峰值个数，画的时候再按画布宽度合并
const WAVE_MAX_BYTES = 400 << 20;
const WAVE_MAX_SECONDS = 20 * 60;
const waveCache = new Map();         // 指纹 -> { peaks } 或 { note }，切回来不用重新解码
let wave = null;                     // 当前音频的波形：{ fp, peaks } 或 { fp, note }
let waveLayers = null;               // 画好的两层（没播放的、播放过的），画布大小或波形变了才重画

async function loadWave() {
  if (cur?.kind !== 'audio' || !video.duration) return;
  const fp = cur.fp;
  if (wave?.fp === fp) return;
  if (waveCache.has(fp)) {
    wave = { fp, ...waveCache.get(fp) };
    drawWave();
    return;
  }
  const done = (w) => {
    if (!w.note || w.keep) waveCache.set(fp, w);
    if (cur?.fp === fp) { wave = { fp, ...w }; drawWave(); }
  };
  if (video.duration > WAVE_MAX_SECONDS || cur.size > WAVE_MAX_BYTES) {
    done({ note: video.duration > WAVE_MAX_SECONDS ? '音频超过 20 分钟，不显示波形' : '文件超过 400 MB，不显示波形', keep: true });
    return;
  }
  wave = { fp, note: '正在读取波形…' };
  drawWave();
  try {
    const buf = await (await fetch(video.src)).arrayBuffer();
    if (cur?.fp !== fp) return;
    const audio = await new OfflineAudioContext(1, 1, WAVE_RATE).decodeAudioData(buf);
    const chans = [...Array(audio.numberOfChannels).keys()].map((i) => audio.getChannelData(i));
    const n = Math.min(WAVE_BARS, audio.length);
    const peaks = new Float32Array(n);
    let top = 0;
    for (let i = 0; i < n; i++) {
      const from = Math.floor((i * audio.length) / n);
      const to = Math.floor(((i + 1) * audio.length) / n);
      let m = 0;
      for (const c of chans) for (let j = from; j < to; j++) m = Math.max(m, Math.abs(c[j]));
      peaks[i] = m;
      top = Math.max(top, m);
    }
    // 按最响的地方放大，声音小的录音也看得出起伏
    if (top > 0) for (let i = 0; i < n; i++) peaks[i] /= top;
    done({ peaks });
  } catch {
    done({ note: '读不出波形' });
  }
}
video.addEventListener('loadedmetadata', () => { renderMeta(); loadWave(); mediaTour(); });

function waveLayer(peaks, W, H, color) {
  const c = document.createElement('canvas');
  c.width = W;
  c.height = H;
  const g = c.getContext('2d');
  g.fillStyle = color;
  const dpr = window.devicePixelRatio || 1;
  const bar = Math.max(1, Math.round(2 * dpr));
  const gap = Math.max(1, Math.round(dpr));
  for (let x = 0; x < W; x += bar + gap) {
    const i0 = Math.floor((x / W) * peaks.length);
    const i1 = Math.max(i0 + 1, Math.floor(((x + bar) / W) * peaks.length));
    let m = 0;
    for (let i = i0; i < i1 && i < peaks.length; i++) m = Math.max(m, peaks[i]);
    const h = Math.max(dpr, m * H * 0.86);
    g.fillRect(x, (H - h) / 2, bar, h);
  }
  return c;
}

function drawWave() {
  if (cur?.kind !== 'audio') return;
  const W = waveCv.width;
  const H = waveCv.height;
  if (!W || !H) return;
  const g = waveCv.getContext('2d');
  const dpr = window.devicePixelRatio || 1;
  g.clearRect(0, 0, W, H);
  const total = totalFrames();
  const x = total ? Math.min(1, frame / total) * W : 0;
  if (wave?.peaks) {
    if (waveLayers?.fp !== wave.fp || waveLayers.W !== W || waveLayers.H !== H) {
      waveLayers = { fp: wave.fp, W, H, base: waveLayer(wave.peaks, W, H, '#4a5568'), played: waveLayer(wave.peaks, W, H, '#5aa9ff') };
    }
    g.drawImage(waveLayers.base, 0, 0);
    g.save();
    g.beginPath();
    g.rect(0, 0, x, H);
    g.clip();
    g.drawImage(waveLayers.played, 0, 0);
    g.restore();
  } else {
    g.fillStyle = '#4a5568';
    g.fillRect(0, H / 2 - dpr, W, 2 * dpr);
    g.fillStyle = '#5aa9ff';
    g.fillRect(0, H / 2 - dpr, x, 2 * dpr);
    if (wave?.note) {
      g.fillStyle = '#8b8f98';
      g.font = `${12 * dpr}px -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif`;
      g.textAlign = 'center';
      g.fillText(wave.note, W / 2, H / 2 - 12 * dpr);
    }
  }
  // 批注的位置：顶上一个小三角
  if (total) {
    g.fillStyle = '#ffcc00';
    for (const a of anns.items) {
      if (a.replyTo) continue;
      const mx = ((a.content.frame + 0.5) / total) * W;
      g.beginPath();
      g.moveTo(mx - 4 * dpr, 0);
      g.lineTo(mx + 4 * dpr, 0);
      g.lineTo(mx, 6 * dpr);
      g.fill();
    }
  }
  g.fillStyle = '#fff';
  g.fillRect(Math.round(x - dpr / 2), 0, Math.max(1, Math.round(dpr)), H);
}

// 在波形上点一下或者拖动，跳到那个位置（写批注时不动）
function scrubWave(e) {
  const r = waveCv.getBoundingClientRect();
  seekFrame(Math.floor(Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)) * totalFrames()));
}
waveCv.addEventListener('pointerdown', (e) => {
  if (!cur || editor || !totalFrames()) return;
  waveCv.setPointerCapture(e.pointerId);
  scrubWave(e);
});
waveCv.addEventListener('pointermove', (e) => { if (waveCv.hasPointerCapture(e.pointerId)) scrubWave(e); });
