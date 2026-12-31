'use strict';

let mediaMsg = '';       // 播放器上写着的说明（对方不在线、放不了……），空的就是画面正常
let retriedAt = 0;       // 取得到却放不了时，上一次自动重新加载是什么时候
let loadSeq = 0;         // 每加载一次加一，迟到的出错结果靠它丢掉
let playing = false;     // 正在播放。暂停以后要等画面对齐到整帧才算停下来
let pendingSeek = null;  // 加载出来后跳到哪一帧：断线恢复、切回标签页时接着看。play 为真时跳过去接着播

// 打开的时候文件还好好的，后来被同名的新导出换掉了才提示（见 findNext）；特意打开旧版本看的不提示
const isLive = (v) => !v.placeholder && !v.missing && !v.backup && !v.old;

// selectVideo 打开一个视频。ref 是批注里记的视频信息（从提醒打开时给）：谁的列表里都找不到这个视频时
// （比如主人离线、这次运行没见过他），用它打开一个只能看批注的占位，视频出现后 followCurrent 会换上。
function selectVideo(ownerId, fp, ref, entry) {
  if (cur && cur.fp === fp && cur.owner === ownerId && !cur.placeholder) {
    // 点的就是正在看的：好好的不动它，放不了的再试一次
    if (mediaMsg && !cur.missing && !editor) reloadVideo();
    return true;
  }
  if (!canLeaveEditor()) return false;
  let { v, ownerName } = findVideo(ownerId, fp);
  v ||= entry;
  if (!v && ref) {
    v = { fp, name: ref.name, fps: ref.fps, size: 0, versions: 1, version: 1, placeholder: true };
    ownerName = personName(ownerId, ref.ownerName);
  }
  if (!v) return false;
  markOpened(ownerId, fp);
  newAnns.clear();
  stashEditor(true);
  stashReply(true);
  hideShot(); // 上一个文件的截图不能留在这个文件上
  appliedState = stateSeq;
  cur = { ...v, kind: kindOfV(v), owner: ownerId, ownerName, live: isLive(v) };
  focused = null;
  frame = 0;
  pendingSeek = null;
  retriedAt = 0;
  annVersion = null;
  annFailed = false;
  anns = { items: [], deleted: [] };
  $('#empty-hint').hidden = true;
  $('#player').hidden = false;
  applyKind();
  renderTitle();
  renderMeta();
  if (v.placeholder || v.missing) {
    videoOffline = true;
    clearMedia();
    showMsg(whyNoMedia());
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

// markOpened 记下打开过这个文件，列表里不再加粗，见 unopened.go
function markOpened(owner, fp) {
  if (S.unopened.get(owner)?.delete(fp)) post(inP('/opened'), { owner, fp }).catch(() => {});
}

// reloadVideo 打开当前文件：视频、音频交给 <video>，图片交给 <img>。
// 断线后重新加载时回到原来的位置。还在第 0 帧的不记：刚从提醒打开的，要跳到批注那一帧
function reloadVideo() {
  if (frame > 0 && cur.kind !== 'image') pendingSeek = { fp: cur.fp, frame };
  if (wave && !wave.peaks && !wave.keep) wave = null; // 断线时没读出来的波形重新读
  videoOffline = false;
  loadSeq++;
  showMsg('');
  if (cur.kind === 'image') {
    clearMedia();
    still.dataset.fp = cur.fp;
    still.src = mediaSrc();
  } else {
    still.removeAttribute('src');
    video.src = mediaSrc();
  }
}
const mediaSrc = () => inP(`/stream/${encodeURIComponent(cur.fp)}?owner=${encodeURIComponent(cur.owner)}`);

function clearMedia() {
  loadSeq++;
  video.removeAttribute('src');
  video.load();
  still.removeAttribute('src');
  delete still.dataset.fp;
}

// letGo：要删的备份里有正在看的文件时，先放开它，不然 Windows 上移不走。别处还有的话，followCurrent 会接着放
function letGo(project, fps) {
  if (!cur || pid !== project || !fps.includes(cur.fp)) return;
  if (cur.kind !== 'image') video.pause();
  clearMedia();
  videoOffline = true;
  showMsg('正在移走备份…');
  showSavedShot();
}

// followCurrent 每次轮询后让正在看的文件跟上列表：改了名称、归了版本，文件回来了，或者被新导出换掉了。
// 正在写批注时不重新加载，画面一动就和正在写的对不上了
function followCurrent() {
  if (!cur) return;
  const { v } = findVideo(cur.owner, cur.fp);
  if (cur.placeholder && v) {
    // 从提醒打开时找不到的文件，现在出现了：原地换上，正在看的批注、写了一半的回复都不动
    if (editor) return;
    Object.assign(cur, v, { kind: kindOfV(v), placeholder: false, live: isLive(v) });
    renderMeta();
    onFrameChanged();
    renderComments(); // 知道总帧数了，时间轴上才标得出批注
  } else if (v) Object.assign(cur, { name: v.name, title: v.title, group: v.group, version: v.version, versions: v.versions, fileVer: v.fileVer, missing: v.missing, suggest: v.suggest, holders: v.holders, backup: v.backup, local: v.local, old: v.old });
  findNext(v);
  renderTitle();
  renderVersionBar();
  if (!videoOffline) return;
  if (!sourceOnline(cur.fp)) showMsg(whyNoMedia()); // 原因可能变了，比如对方上线了、文件却没了
  else if (!editor) retryMedia();
}

// retryMedia 先悄悄问一下，取得到才重新加载。对方刚掉线的十几秒里还显示在线，直接重新加载的话画面会一直闪
let retrying = false;
async function retryMedia() {
  if (retrying) return;
  retrying = true;
  const seq = loadSeq;
  const found = await probeMedia();
  retrying = false;
  if (found === 'ok' && seq === loadSeq && cur && videoOffline && !editor) reloadVideo();
}

// probeMedia 问一下正在看的文件取不取得到：ok，gone（对方不在线、没有回应，或者文件没了），down（自己电脑上的程序没有回应）。
// 不走缓存：开头那一段浏览器存着，从缓存里读到的话，会以为对方还在线
async function probeMedia() {
  try {
    const signal = globalThis.AbortSignal?.timeout?.(6000);
    return (await fetch(mediaSrc(), { headers: { Range: 'bytes=0-0' }, cache: 'no-store', signal })).ok ? 'ok' : 'gone';
  } catch (e) {
    return e.name === 'TimeoutError' ? 'gone' : 'down';
  }
}

// findNext 看正在看的文件是不是被同名的新导出换掉了，是的话记在 cur.next 里。
// 收起来的成员，轮询只带着正在看的那个文件，要另外取一次列表
let nextAsked = '';
function findNext(v) {
  const file = cur;
  if (!file.live) return;
  if (v && !v.missing && !v.backup && !v.old) { file.next = null; return; } // 还在原来的位置
  const owner = (S.peers || []).find((p) => p.id === file.owner);
  if (file.owner !== S.me.id && (!owner?.online || owner.scanning)) return; // 列表是旧的，先不下结论
  const pick = (list) => { file.next = list.find((x) => x.fp !== file.fp && x.name === file.name && x.dir === file.dir && !x.missing && !x.backup && !x.old) || null; };
  if (S.project.folded?.[file.owner] == null) { pick(catalogList(S.project, file.owner)); return; }
  const asked = `${file.fp}|${Math.floor(Date.now() / 10000)}`;
  if (asked === nextAsked) return;
  nextAsked = asked;
  readCatalog().then((project) => {
    if (!project || cur !== file) return;
    pick(catalogList(project, file.owner));
    renderVersionBar();
  });
}

// 切到新导出的那一版。写了一半的批注跟着过去：多半说的是同一处，位置和标注都还在
async function openNext() {
  const { fp, owner, next } = cur;
  if (!next || !canLeaveEditor()) return;
  const project = pid;
  if (!await openListedVideo(owner, next.fp)) { toast('新的一版还没准备好，稍等一会儿再试'); return; }
  const [from, to] = [fp, next.fp].map((x) => draftKey(project, 'new', x));
  const draft = readDraft(from);
  if (!draft || readDraft(to)) return;
  saveDraft(to, draft);
  dropDraft(from, true);
  renderAnnotate();
  toast('写了一半的批注跟到了新的一版，点“批注”接着写', 4000);
}

// applyKind 按当前文件的类型切换播放区（见 style.css 里的 #player[data-kind]）和按钮说明
function applyKind() {
  $('#player').dataset.kind = cur.kind;
  syncAnnSort();
  wave = null;
  renderAnnotate();
  $('#btn-play').title = cur.kind === 'audio' ? '播放 / 暂停（空格）；← → 前后 1 秒，按住 Shift 一次 10 秒' : '播放 / 暂停（空格）；← → 逐帧，按住 Shift 一次 10 帧';
}

// 编码的通用名称。文件里记的是四个字母的代号，用户看不懂
const CODECS = {
  avc1: 'H.264', avc3: 'H.264', hvc1: 'H.265', hev1: 'H.265', dvh1: 'H.265（杜比视界）', dvhe: 'H.265（杜比视界）', av01: 'AV1', vp08: 'VP8', vp09: 'VP9',
  apch: 'ProRes 422 HQ', apcn: 'ProRes 422', apcs: 'ProRes 422 LT', apco: 'ProRes 422 Proxy', ap4h: 'ProRes 4444', ap4x: 'ProRes 4444 XQ', aprn: 'ProRes RAW', aprh: 'ProRes RAW HQ',
  AVdn: 'DNxHD', AVdh: 'DNxHR', CFHD: 'CineForm', mp4v: 'MPEG-4', jpeg: 'Motion JPEG', mjpa: 'Motion JPEG', mjpb: 'Motion JPEG', icod: 'Apple Intermediate',
};
const codecName = (code) => (Object.hasOwn(CODECS, code || '') ? CODECS[code] : /^(xd|hdv|mx)/.test(code || '') ? 'MPEG-2' : (code || '').trim());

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
    if (v.codec) meta.push(codecName(v.codec));
    if (!v.fps) warn = '读不到帧率，按 25fps 计算';
    else if (v.vfr) warn = '可变帧率素材，帧号可能不准';
  }
  $('#video-meta').textContent = meta.join(' · ') + (warn ? ` · ${warn}` : '');
  $('#video-meta').classList.toggle('warn', !!warn);
}

// 标题：先是带版本号的名称，后面灰字是本地文件名
// 控制栏左边：带版本号的名称（自己的视频后面跟着"改名""版本"），下面灰字是本地文件名、分享者、大小、版本数
function renderTitle() {
  const mine = cur.owner === S.me.id && !cur.placeholder;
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

// 视频上方的提示。谁都会看到的：正在看的文件被同名的新导出换掉了。
// 只给分享者自己看的：疑似新版本，需要确认；文件名里的版本号比按顺序该有的小
function renderVersionBar() {
  const bar = $('#version-bar');
  const mine = cur?.owner === S.me.id;
  let html = '';
  if (cur?.next) {
    html += `<div class="vb-row"><span>这个文件刚换了新的一版，你看的还是旧版。</span>
      ${btn('swap', '切换', 'class="primary" data-ver="switch" title="打开新的这一版"')}</div>`;
  }
  if (mine && cur.suggest) {
    html += `<div class="vb-row"><span>这个文件和「${esc(cur.suggest)}」名字相近，是它的新版本吗？</span>
      ${btn('check', '是的', 'class="primary" data-ver="yes" title="是，归为新版本"')}${btn('x', '不是', 'data-ver="no"')}</div>`;
  }
  if (mine && !cur.missing && cur.fileVer && cur.fileVer !== cur.version && !ignoredFixes().includes(cur.fp)) {
    // 上一个版本：同组里号比它小的最大的那个
    const prev = Math.max(...(S.mine || []).filter((v) => v.group === cur.group && v.version < cur.version).map((v) => v.version));
    html += `<div class="vb-row"><span>文件名里是 ${verLabel(cur.fileVer)}，${Number.isFinite(prev) ? `但它比 ${verLabel(prev)} 新，` : ''}按顺序应该是 ${verLabel(cur.version)}。</span>
      ${btn('rename', '改正', `class="primary" data-ver="fixname" title="把文件名改成 ${esc(fixedName(cur))}"`)}${btn('x', '忽略', 'data-ver="ignore" title="不改了，这个文件以后不再提示"')}</div>`;
  }
  if (bar.innerHTML !== html) bar.innerHTML = html;
  bar.hidden = !html;
}

// 点过“忽略”的文件记在这个浏览器里，按项目分开。只留最近的一些，免得越记越多
function ignoredFixes() {
  try { return JSON.parse(localStorage.getItem(`ignore-fix:${pid}`)) || []; } catch { return []; }
}
function ignoreFix(fp) {
  try { localStorage.setItem(`ignore-fix:${pid}`, JSON.stringify([...ignoredFixes(), fp].slice(-300))); } catch { toast('浏览器存不下来，下次还会提示'); }
  renderVersionBar();
}

// fixedName 是“改正”以后的文件名：把文件名里偏小的版本号换成程序编的号
const fixedName = (v) => withVersion(v.name.replace(/\.[^.]+$/, ''), v.version) + extOf(v.name);

// 下面几个窗口都只认打开时的那个文件：窗口开着的时候点桌面通知，正在看的会换成别的
async function fixVersionName(file, project) {
  const to = fixedName(file);
  const ok = await askConfirm('改正文件名', `「${file.name}」改成「${to}」。\n\n剪辑软件工程里引用了这个文件的，会显示素材离线。批注不受影响。`, '改正', 'rename');
  if (!ok) return;
  try {
    await post(inP('/versions/fixname', project), { fp: file.fp });
    lastListKey = '';
    await refresh();
    toast(`已改成「${to}」`);
  } catch (err) {
    tell(err.message);
  }
}

$('#player').addEventListener('click', async (e) => {
  const act = e.target.closest('button')?.dataset.ver;
  if (!act || !cur) return;
  const file = cur;
  const project = pid;
  if (act === 'adjust' || act === 'rename') {
    const data = S.project.folded?.[S.me.id] != null ? await readCatalog() : S.project;
    if (!data || cur !== file || covered()) return;
    (act === 'adjust' ? openAdjustVersion : openRename)(file, project, data.mine || []);
    return;
  }
  if (act === 'switch') { openNext(); return; }
  if (act === 'ignore') { ignoreFix(file.fp); return; }
  if (act === 'fixname') { fixVersionName(file, project); return; }
  try {
    await post(inP('/versions/answer', project), { fp: file.fp, yes: act === 'yes' });
    lastListKey = '';
    await refresh();
  } catch (err) {
    tell(err.message);
  }
});

function openAdjustVersion(file, project, mine) {
  const what = noun(file);
  // 视频、图片、音频之间不能互相归成版本
  const others = groupVersions(mine).filter((vs) => vs[0].group !== file.group && kindOfV(vs[0]) === file.kind);
  const options = (file.versions > 1 ? `<option value="">单独作为一个${what}</option>` : '')
    + others.map((vs) => `<option value="${esc(vs[0].group)}">${esc(videoName(vs[0]))}（${vs[0].versions} 个版本）</option>`).join('');
  openModal('version', `
    <h2>调整版本</h2>
    <p class="muted">把「${esc(file.name)}」归到哪个${what}下面，作为它的一个版本？版本号按文件修改时间排列，每个版本的批注各自独立。</p>
    <div class="field">${options ? `<select id="vm-group">${options}</select>` : `<p>你没有其他${what}可以归入。</p>`}</div>
    <div class="modal-actions"><span class="error" id="vm-err"></span>${btn('x', '取消', 'id="vm-cancel"')}
      ${btn('check', '确定', `class="primary" id="vm-ok" ${options ? '' : 'disabled'}`)}</div>`);
  const modal = modalId;
  $('#vm-cancel').onclick = closeModal;
  $('#vm-ok').onclick = async () => {
    try {
      await post(inP('/versions/move', project), { fp: file.fp, group: $('#vm-group').value });
      if (modal === modalId) closeModal();
      lastListKey = '';
      await refresh();
    } catch (e) {
      if (modal === modalId) $('#vm-err').textContent = e.message; else tell(e.message);
    }
  };
}

const extOf = (name) => (name.match(/\.[^.]+$/) || [''])[0];
const BAD_CHARS = /[\\/:*?"<>|\u0000-\u001f]/;

// titleError 是名称哪里不行，可以用时是空的。规则和程序里的 renameVideo 一样，边填边说，不用等点了“保存”才知道
function titleError(name) {
  if (!name) return '名称不能为空';
  if ([...name].length > 100) return '名称最多 100 个字';
  if (BAD_CHARS.test(name)) return '名称不能包含 \\ / : * ? " < > |';
  if (/^\.|\.$/.test(name)) return '名称不能以句点开头或结尾'; // 句点开头的文件在 Mac 上是隐藏的，改完就从列表里消失了
  return '';
}

// 改名：视频名称是整个版本组的名称；可以顺便把本机文件改成“名称_v版本号”
function openRename(file, project, mine) {
  const what = noun(file);
  const members = mine.filter((v) => v.group === file.group).sort((a, b) => a.version - b.version);
  const latest = members[members.length - 1] || file;
  // 默认值：已有名称，否则用最新版本的文件名去掉扩展名和末尾的版本号
  const initial = file.title || baseName(latest.name);
  openModal('rename', `
    <h2>修改${what}名称</h2>
    <div class="field"><label for="rn-name">${what}名称（同事看到的名字），例如 LAX43_EP03</label>
      <input type="text" id="rn-name" maxlength="100" value="${esc(initial)}"></div>
    <label class="row"><input type="checkbox" id="rn-files" checked> 同时把我电脑上的文件改名为“名称_v版本号”</label>
    <div id="rn-preview" class="muted" style="margin-top:8px"></div>
    <p class="muted">改名不影响批注。如果这个文件被剪辑软件的工程引用，改名后工程里会显示素材离线。</p>
    <div class="modal-actions"><span class="error" id="rn-err"></span>${btn('x', '取消', 'id="rn-cancel"')}${btn('save', '保存', 'class="primary" id="rn-ok"')}</div>`);
  const modal = modalId;
  const input = $('#rn-name');
  const files = $('#rn-files');
  const check = () => {
    const name = input.value.trim();
    const err = titleError(name);
    $('#rn-err').textContent = err;
    $('#rn-preview').innerHTML = !err && files.checked
      ? members.map((v) => (v.missing
        ? `<div>${verLabel(v.version)}：文件已经不在了，跳过</div>`
        : `<div>${esc(v.name)} → <b>${esc(`${name}_${verLabel(v.version)}${extOf(v.name)}`)}</b></div>`)).join('')
      : '';
    return !err;
  };
  input.addEventListener('input', check);
  files.addEventListener('change', check);
  $('#rn-cancel').onclick = closeModal;
  $('#rn-ok').onclick = async () => {
    if (!check()) return;
    try {
      const r = await post(inP('/versions/rename', project), { group: file.group, name: input.value.trim(), renameFiles: files.checked });
      if (modal === modalId) closeModal();
      lastListKey = '';
      await refresh();
      if (r.failed?.length) tell(`${what}名称已修改，但有文件没能改名：\n${r.failed.join('\n')}`);
    } catch (e) {
      if (modal === modalId) $('#rn-err').textContent = e.message; else tell(e.message);
    }
  };
  check();
  input.select();
}

// ---------- 没有画面的时候 ----------

function showMsg(t) {
  mediaMsg = t;
  if ($('#video-msg').textContent !== t) $('#video-msg').textContent = t;
  if (!t) hideShot();
  $('#video-msg').hidden = !t || !!shotView?.img;
}

// fileGone：列表里标着已经不在，或者同事在线、列表也到了，里面却没有。是真的没了，不是没连上、没查完
function fileGone() {
  const { v } = findVideo(cur.owner, cur.fp);
  if (v) return !!v.missing;
  const p = (S.peers || []).find((x) => x.id === cur.owner);
  // 收起来的成员只带着正在看的那个文件，没带就是没有了
  return !!p?.online && !p.scanning && (!!p.videos || S.project.folded?.[cur.owner] > 0);
}

// whyNoMedia 说清楚为什么放不了、接下来怎么办。down 表示自己电脑上的程序没有回应
function whyNoMedia(down = false) {
  const verb = cur.kind === 'image' ? '看不了' : '放不了';
  const rest = `${cur.kind === 'audio' ? '批注' : '批注和截图'}仍然可以查看。`;
  const who = personName(cur.owner, cur.ownerName) || '对方';
  if (down) return `连不上程序，暂时${verb}。重新打开“资产与审片”后会自动恢复。`;
  if (cur.next) return `这个文件已经换成新的一版，旧的${verb}了。点上面的“切换”看新的，旧版的${rest}`;
  if (cur.owner === S.me.id && S.shareError) return `共享文件夹打不开，暂时${verb}。先按页面顶部的提示处理，好了以后会自动恢复。`;
  if (cur.owner === S.me.id && (S.project?.opening || S.project?.scan) && !fileGone()) return `共享文件夹还在准备，暂时${verb}，好了以后会自动恢复。`;
  if (cur.owner === S.me.id) return `这个版本的文件已经不在你的共享文件夹里了，可能被替换、移走或删掉了。${rest}`;
  if (fileGone()) return `这个版本的文件已经不在 ${who} 的电脑上了，可能被替换、移走或删掉了。${rest}`;
  const p = (S.peers || []).find((x) => x.id === cur.owner);
  if (p?.online && cur.backup) return `${who} 那边已经没有这个文件了，存着备份的同事现在不在线，暂时${verb}。他上线后会自动恢复，${rest}`;
  if (p?.online && (p.scanning || !p.videos)) return `${who} 的文件列表还没取到，暂时${verb}。取到以后会自动恢复，${rest}`;
  return `${who} 的电脑不在线，暂时${verb}。上线后会自动恢复，${rest}`;
}

// cannotPlay：文件取得到，是浏览器解不开。说清楚要导出成什么
function cannotPlay() {
  const who = cur.owner === S.me.id ? '请' : `请 ${personName(cur.owner, cur.ownerName) || '对方'} `;
  if (cur.kind !== 'image' && video.error?.code === 3 && frame > 0) { // 前面都好好的，放到这里解不开了
    return `放到 ${tc(frame)} 就放不下去了，文件的这一段可能坏了。${who}重新导出一次；也可以点时间轴，跳过这一段接着看。`;
  }
  if (cur.kind !== 'video') return `浏览器打不开这个${noun()}，文件可能损坏了，或者扩展名和实际格式不一样。`;
  const codec = codecName(cur.codec);
  if (codec === 'H.264') return '浏览器放不了这个 H.264 文件，可能没导出完整，也可能是 10 位或 4:2:2 的。请重新导出成 8 位、4:2:0 的 H.264 MP4。';
  return `浏览器放不了${codec ? ` ${codec} 编码的视频` : '这个文件'}。${who}重新导出成 H.264 编码的 MP4。`;
}

// 放不了、显示不了：先问一下文件取不取得到，分清是对方不在线、文件没了，还是浏览器解不开
async function onMediaError() {
  const file = cur;
  const seq = loadSeq;
  const cut = cur.kind !== 'image' && video.error?.code === 2; // 放到一半断了，不是解不开
  const play = playing;
  if (cur.kind !== 'image') video.pause();
  const found = await probeMedia();
  if (cur !== file || seq !== loadSeq) return;
  const ok = found === 'ok';
  // 刚才取不到、这会儿又取得到了，也会走到这里，所以先重新加载一次，原来在放的接着放；马上又放不了，才说是文件的问题
  const again = ok && (cut || Date.now() - retriedAt > 30000);
  if (again && !cut && !editor) {
    retriedAt = Date.now();
    reloadVideo();
    if (pendingSeek) pendingSeek.play = play;
    return;
  }
  videoOffline = again || !ok; // 等 followCurrent 重新加载
  showMsg(!ok ? whyNoMedia(found === 'down') : again ? '画面断了一下，正在重新加载…' : cannotPlay());
  showSavedShot();
}

// 没有画面时，在画面的位置放上保存的截图，标注照样叠在上面：
// 写新批注时用打开编辑器时截的那张，对方中途掉线也能接着画；看批注、改批注时用当时存的
let shotView = null; // 正在显示（或者正在取）的：{ id, frame, img }
function savedShot() {
  if (!mediaMsg || !cur) return null;
  const why = `原${noun()}现在${cur.kind === 'image' ? '看不了' : '放不了'}`;
  if (editor?.mode === 'create') {
    const { frame: at, shot } = editor;
    return { id: 'new', frame: at, note: `写批注时截下的画面。${why}，不影响发布`, load: async () => blobImg(await shot) };
  }
  const a = anns.items.find((x) => x.id === (editor?.ann || focused));
  return a?.content.shot && a.content.frame === frame ? { id: a.id, frame: a.content.frame, note: `${shotWhere(a)}。${why}`, load: () => loadImg(a.content.shot) } : null;
}
async function blobImg(blob) {
  const img = new Image();
  img.src = URL.createObjectURL(blob);
  await img.decode();
  return img;
}
async function showSavedShot() {
  const view = savedShot();
  if (!view) { hideShot(); return; }
  if (shotView?.id === view.id && shotView.frame === view.frame) return;
  freeShot();
  shotView = view;
  try { view.img = await view.load(); } catch { if (shotView === view) hideShot(); return; }
  if (shotView !== view) return;
  $('#shot').src = view.img.src;
  $('#shot-note').textContent = view.note;
  $('#shot').hidden = $('#shot-note').hidden = false;
  $('#video-msg').hidden = true;
  layoutVideo();
}
const freeShot = () => { if (shotView?.img?.src.startsWith('blob:')) URL.revokeObjectURL(shotView.img.src); };
function hideShot() {
  if (!shotView) return;
  freeShot();
  shotView = null;
  $('#shot').hidden = $('#shot-note').hidden = true;
  $('#video-msg').hidden = !mediaMsg;
  layoutVideo();
}

video.addEventListener('error', () => { if (cur && cur.kind !== 'image' && video.error && !mediaMsg) onMediaError(); });
still.addEventListener('error', () => { if (cur && cur.kind === 'image' && still.dataset.fp === cur.fp && still.getAttribute('src')) onMediaError(); });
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
    if (shotView?.img) ratio = shotView.img.width / shotView.img.height;
    else if (cur.kind === 'image' && still.naturalWidth && still.dataset.fp === cur.fp) ratio = still.naturalWidth / still.naturalHeight;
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
video.addEventListener('loadedmetadata', () => {
  const p = pendingSeek;
  pendingSeek = null;
  if (!p || cur?.fp !== p.fp) return;
  seekFrame(p.frame);
  if (p.play) video.play().catch(() => {});
});

// ---------- 帧和播放 ----------

function setFrame(f) {
  if (f === frame) return;
  frame = f;
  if (shotView && shotView.frame !== f) hideShot(); // 走开了，截图对不上这个位置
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
  pendingSeek = null; // 以最后一次跳转为准
  if (!mediaMsg) { // 没有画面时只记位置，恢复后从这里接着看
    video.pause();
    // 跳到这一帧显示区间的中间，避免浮点误差落到前一帧
    video.currentTime = (f + 0.5) / fps();
  }
  setFrame(f);
}

function togglePlay() {
  if (!cur || editor || mediaMsg || cur.kind === 'image') return;
  if (video.paused) {
    focused = null;
    video.play().catch(() => {});
  } else {
    video.pause();
  }
}

const frameAtTime = () => Math.floor(video.currentTime * fps() + 1e-4);

video.addEventListener('play', () => { playing = true; setBtn($('#btn-play'), 'pause', '暂停'); drawOverlay(); audioTick(); });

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
for (const ev of ['seeked', 'timeupdate']) {
  video.addEventListener(ev, () => { if (cur?.kind === 'audio') setFrame(frameAtTime()); });
}
// 时长出来了：总时长、时间轴上的批注位置。视频的帧数程序多半已经读出来了，读不出来的也靠时长算
video.addEventListener('durationchange', () => {
  if (!cur || cur.kind === 'image' || cur.frames) return;
  if (cur.kind === 'audio') setFrame(frameAtTime());
  onFrameChanged();
  renderComments();
});
// 播放中的帧回调可能被节流，暂停时以当前时间为准对齐到整帧，保证画面和帧号一致
video.addEventListener('pause', () => {
  stopped();
  if (!video.seeking && !video.error && video.readyState) seekFrame(frameAtTime());
});
// 重新加载时播放会直接停掉，不一定有 pause
video.addEventListener('emptied', stopped);
function stopped() {
  playing = false;
  setBtn($('#btn-play'), 'play', '播放');
}
$('#btn-play').onclick = togglePlay;
video.addEventListener('click', () => {
  if (cur?.kind === 'video' && !covered() && !videoOffline) togglePlay();
});
$('#btn-annotate').onclick = () => openEditor('create');

$('#timeline').addEventListener('click', (e) => {
  const m = e.target.closest('.marker');
  if (m) { focusAnn(m.dataset.id); return; }
  if (!cur || editor) return;
  const r = e.currentTarget.getBoundingClientRect();
  seekFrame(Math.floor(((e.clientX - r.left) / r.width) * totalFrames()));
  if (mediaMsg && !videoOffline) reloadVideo(); // 文件坏了一段，别处多半还能放
});

document.addEventListener('keydown', (e) => {
  if (!cur || covered() || composing(e)) return;
  const typing = e.target.matches('input, textarea, select, [contenteditable=true]');
  // Ctrl/⌘+回车发布：在文字框里，或者刚在画面上画完、焦点不在别的输入框里
  if (editor && e.key === 'Enter' && (e.ctrlKey || e.metaKey) && (!typing || e.target.id === 'ed-text')) {
    e.preventDefault();
    publish();
    return;
  }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === ' ' && e.target.closest('button, a, [role=button], #tab-menu')) return;
  // 视频一次一帧（Shift 10 帧），音频一次 1 秒（Shift 10 秒），图片没有
  const step = (cur.kind === 'audio' ? AUDIO_FPS : 1) * (e.shiftKey ? 10 : 1);
  if (e.key === ' ') { e.preventDefault(); togglePlay(); }
  else if (e.key === 'ArrowLeft' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame - step); }
  else if (e.key === 'ArrowRight' && !editor && cur.kind !== 'image') { e.preventDefault(); seekFrame(frame + step); }
  else if ((e.key === 'c' || e.key === 'C') && !editor) { e.preventDefault(); openEditor('create'); }
});

// 上下键切换左侧列表里的文件，按看到的顺序，收起来的不算（用户定的）。正在打字、写批注，或者焦点在菜单、标签上时不管
let steppedAt = 0;
document.addEventListener('keydown', (e) => {
  const step = { ArrowUp: -1, ArrowDown: 1 }[e.key];
  if (!step || e.defaultPrevented || editor || !S?.project || covered() || composing(e) || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
  if (e.target.matches('input, textarea, select, [contenteditable=true]') || e.target.closest('[role=menu]')) return;
  e.preventDefault(); // 列表自己不滚
  if (e.repeat && Date.now() - steppedAt < 250) return; // 按住不放时慢一点，免得每个都去读
  steppedAt = Date.now();
  stepFile(step);
});
// stepFile 打开列表里的上一个、下一个文件。没有在看的时候，从头或者从尾开始
function stepFile(step) {
  const rows = [...document.querySelectorAll('#video-list .video-item[data-fp]')];
  const at = rows.findIndex((r) => r.classList.contains('active'));
  for (let i = at < 0 ? (step > 0 ? 0 : rows.length - 1) : at + step; rows[i]; i += step) {
    const { owner, fp } = rows[i].dataset;
    if (!selectVideo(owner, fp, null, catalogList(searchCatalog, owner).find((v) => v.fp === fp))) continue;
    document.activeElement?.blur?.(); // 焦点留在点过的那一行上的话，空格会按到它
    $('#video-list .video-item.active')?.scrollIntoView({ block: 'nearest' });
    return;
  }
}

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
