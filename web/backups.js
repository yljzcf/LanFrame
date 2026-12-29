'use strict';

// ---------- 从同事电脑备份文件 ----------
// 同事共享文件夹里的文件都能浏览和备份（只读）。备份由程序在后台做：网页关了也继续，断了从断点接着传。

let fileSel = null; // 文件窗口：{ peer, path, checked: 路径 -> 条目 }，在不同文件夹里勾的都算

async function openFiles(peerId, dir) {
  const peer = (S.peers || []).find((p) => p.id === peerId);
  if (!peer) return;
  if (!fileSel || fileSel.peer !== peerId || modalKind !== 'files') fileSel = { peer: peerId, checked: new Map() };
  fileSel.path = dir;
  const selection = fileSel;
  const request = Symbol();
  selection.request = request;
  const stale = () => modalKind !== 'files' || fileSel !== selection || selection.request !== request;
  if (modalKind !== 'files') {
    openModal('files', `<h2>${esc(personName(peer.id, peer.name))} 的文件</h2>
      <div class="crumbs" id="fl-crumbs"></div>
      <div class="file-list" id="fl-list"></div>
      <p class="muted">存到你的“备份”文件夹里，按文件是谁的分开放。原主人不在线时，同事也能从你这里看这些视频、图片和音频。</p>
      <div class="modal-actions"><span class="muted" id="fl-sum"></span><span class="error" id="fl-err"></span>${btn('x', '关闭', 'id="fl-close"')}${btn('download', '备份', 'class="primary" id="fl-ok" disabled title="备份勾选的文件和文件夹"')}</div>`,
    { dirty: () => !fileSel.busy && fileSel.checked.size > 0 });
    $('#fl-close').onclick = closeModal;
    $('#fl-ok').onclick = startDownload;
    $('#fl-crumbs').onclick = (e) => {
      const c = e.target.closest('[data-crumb]');
      if (c && !fileSel.busy) openFiles(fileSel.peer, c.dataset.crumb);
    };
    $('#fl-list').onclick = (e) => {
      if (fileSel.busy) return;
      const row = e.target.closest('[data-path]');
      if (!row) return;
      const entry = fileSel.entries.find((x) => x.path === row.dataset.path);
      // 点文件夹的名字进入；点勾选框或者文件的名字是勾选
      if (entry.dir && !e.target.closest('input')) { openFiles(fileSel.peer, entry.path); return; }
      if (selectedParent(entry.path, fileSel.checked)) return;
      if (!e.target.closest('input')) row.querySelector('input').checked = !row.querySelector('input').checked;
      if (row.querySelector('input').checked) {
        if (entry.dir) {
          for (const key of fileSel.checked.keys()) if (key.startsWith(entry.path + '/')) fileSel.checked.delete(key);
        }
        fileSel.checked.set(entry.path, entry);
      } else fileSel.checked.delete(entry.path);
      renderFileSel();
    };
  }
  const parts = dir ? dir.split('/') : [];
  $('#fl-crumbs').innerHTML = [`<span class="crumb" data-crumb="">共享文件夹</span>`,
    ...parts.map((name, i) => `<span class="crumb" data-crumb="${esc(parts.slice(0, i + 1).join('/'))}">${esc(name)}</span>`)].join('<span class="muted"> / </span>');
  $('#fl-list').innerHTML = '<div class="muted pad">正在读取…</div>';
  $('#fl-err').textContent = '';
  try {
    const entries = await api(inP(`/peer-files?peer=${encodeURIComponent(peerId)}&path=${encodeURIComponent(dir)}`));
    if (stale()) return;
    fileSel.entries = entries;
  } catch (e) {
    if (stale()) return;
    fileSel.entries = [];
    $('#fl-list').innerHTML = '';
    $('#fl-err').textContent = e.message;
    return;
  }
  if (modalKind !== 'files' || fileSel.path !== dir) return; // 读的时候已经关了窗口或者换了文件夹
  $('#fl-list').innerHTML = fileSel.entries.map((f) => `<div class="file-row ${f.dir ? 'is-dir' : ''}" data-path="${esc(f.path)}">
      <input type="checkbox" ${selectedParent(f.path, fileSel.checked) ? 'checked disabled title="已包含在所选文件夹中"' : fileSel.checked.has(f.path) ? 'checked' : ''}>
      <span class="fname" title="${f.dir ? '点名字打开这个文件夹' : esc(f.name)}">${f.dir ? '📁' : '📄'} ${esc(f.name)}</span>
      <span class="muted fsize">${f.dir ? '' : fmtBytes(f.size)}</span>
      <span class="muted ftime">${fmtTime(f.mtime)}</span></div>`).join('')
    || '<div class="muted pad">这个文件夹是空的</div>';
  renderFileSel();
}

function selectedParent(path, checked) {
  for (let i = path.indexOf('/'); i > 0; i = path.indexOf('/', i + 1)) {
    if (checked.get(path.slice(0, i))?.dir) return true;
  }
  return false;
}

function renderFileSel() {
  const items = [...fileSel.checked.values()];
  const dirs = items.filter((f) => f.dir).length;
  const bytes = items.reduce((n, f) => n + (f.dir ? 0 : f.size), 0);
  $('#fl-ok').disabled = fileSel.busy || !items.length;
  $('#fl-sum').textContent = !items.length ? ''
    : `已选 ${items.length} 项${dirs ? `（含 ${dirs} 个文件夹）` : `（${fmtBytes(bytes)}）`}`;
}

async function startDownload() {
  const selection = fileSel;
  if (selection.busy || !selection.checked.size) return;
  const paths = [...selection.checked.keys()];
  const modal = modalId, project = pid;
  const stillOpen = () => modalId === modal && modalKind === 'files' && fileSel === selection && project === pid;
  selection.busy = true;
  $('#fl-ok').disabled = true;
  $('#fl-list').inert = true;
  $('#fl-err').classList.remove('error');
  $('#fl-err').classList.add('muted');
  $('#fl-err').textContent = '正在列出要备份的文件，关掉窗口也会继续…';
  let r;
  try {
    r = await post(inP('/downloads', project), { peer: selection.peer, paths });
  } catch (e) {
    if (!stillOpen()) { toast(e.message); return; }
    selection.busy = false;
    $('#fl-list').inert = false;
    $('#fl-err').classList.remove('muted');
    $('#fl-err').classList.add('error');
    $('#fl-err').textContent = e.message;
    renderFileSel();
    return;
  }
  if (stillOpen()) closeModal();
  await refresh();
  toast(`${r?.note ? `${r.note}。` : `开始备份 ${paths.length} 项，`}点左上角“传输”看进度`, 4000); // note：有几个正在备份、跳过了
}

// ---------- 传输 ----------
// 左上角的“传输”：所有项目的备份，看进度，结束以后重试、删除、移除。

// 一项备份的状态，和程序里的 stateLocked 一一对应
const DL_STATES = {
  queued: '排队中', running: '备份中', checking: '核对中', waiting: '等待中', nospace: '磁盘快满', retrying: '正在重试', removing: '正在删除',
  done: '已备份', partial: '没全部备份成功', failed: '没备份成功', canceled: '已取消',
};
const dlState = (d) => (d.state === 'partial' && d.failedN ? `${d.failedN} 个没备份成功` : dlWord(d, DL_STATES[d.state] || ''));
// 恢复自己误删的文件（见 gone.js）走的也是传输，说法换一下
const dlWord = (d, text) => (d.restore ? text.replace('备份', '恢复') : text);
const dlActive = (d) => ['queued', 'running', 'checking', 'waiting', 'nospace', 'retrying'].includes(d.state);
const dlEnded = (d) => ['done', 'partial', 'failed', 'canceled'].includes(d.state); // 正在删除的两样都不算：不能取消，也不能移除
const dlBad = (d) => d.state === 'failed' || d.state === 'partial';
const dlPart = (d) => d.state !== 'done' && d.got > 0 && d.got < d.size; // 有没传完、还留着的部分

const trashName = () => (S.os === 'windows' ? '回收站' : '废纸篓');
const showIn = (d) => `在${S.os === 'windows' ? '资源管理器' : '访达'}里显示这个文件${d.dir ? '夹' : ''}`;

function fmtLeft(sec) {
  if (sec < 60) return `${Math.ceil(sec)} 秒`;
  if (sec < 3600) return `${Math.ceil(sec / 60)} 分钟`;
  return `${(sec / 3600).toFixed(1)} 小时`;
}

// renderDownloads 在每次轮询时更新：侧栏顶部“传输”上的数字、备份结束的提示、开着的传输窗口。
function renderDownloads() {
  const list = (S.downloads || []).filter((d) => !d.auto); // 自动备份的不打扰，只在“传输”里看得到
  const active = list.filter(dlActive).length;
  const waiting = list.filter((d) => d.state === 'waiting').length;
  const failed = list.filter(dlBad).length;
  // 正在备份的是蓝色数字，没备份成功的是红色数字
  const badge = $('#btn-downloads .badge');
  badge.hidden = !active && !failed;
  badge.className = `badge ${active ? 'blue' : ''}`;
  badge.textContent = active || failed;
  const now = [[active - waiting, '正在备份'], [waiting, '在等'], [failed, '没备份成功']].filter(([n]) => n).map(([n, what]) => `${n} 项${what}`);
  $('#btn-downloads').title = now.length ? `${now.join('；')}，点开看看` : '看备份的进度和记录';
  announceDownloads(list);
  if (modalKind === 'downloads') renderDownloadList();
  // 自动备份因为磁盘快满停下时提示一次，腾出空间、下次再停时再提示
  const ab = S.project.autoBackup;
  if (!ab.low) autoLowSeen = '';
  $('#auto-bar').hidden = !ab.low || autoLowSeen === pid;
  if (ab.low) $('#auto-text').textContent = lowText(ab);
}

// 提示过的按“编号加结束时间”记：没备份成功提示过一次，点“重试”又结束一次，还要再提示
const dlKey = (d) => `${d.id}:${d.doneAt}`;
let dlSeen = null;
let dlBar = null; // 顶部的提示说的是哪一项：{ key, bad }

function hideDlBar() {
  dlBar = null;
  $('#dl-done-bar').hidden = true;
}

// announceDownloads 在备份结束时在顶部提示一条，成功、失败都说。自己取消的没有结束时间，不提示
function announceDownloads(list) {
  const ended = list.filter((d) => d.doneAt);
  if (dlBar && !ended.some((d) => dlKey(d) === dlBar.key)) hideDlBar(); // 已经重试、移除了，提示跟着收起
  if (dlSeen === null) dlSeen = new Set(ended.map(dlKey)); // 打开网页之前就结束了的不再提示
  const fresh = ended.filter((d) => !dlSeen.has(dlKey(d)));
  if (!fresh.length) return;
  fresh.forEach((d) => dlSeen.add(dlKey(d)));
  if (modalKind === 'downloads') return; // 正看着呢
  const bad = fresh.filter(dlBad);
  if (!bad.length && dlBar?.bad) return; // 没成功的还没看过，不能让后来成功的盖掉
  const first = bad[0] || fresh[0];
  const n = (bad.length ? bad : fresh).length;
  const why = first.err ? `没备份成功：${first.err}` : first.failedN > 0 && first.dir ? `有 ${first.failedN} 个没备份成功` : '没备份成功';
  const rest = bad.length && fresh.length - bad.length;
  dlBar = { key: dlKey(first), bad: !!bad.length };
  $('#dl-done-text').textContent = `「${first.name}」${n > 1 ? `等 ${n} 项` : ''}${dlWord(first, !bad.length ? '备份好了' : n > 1 ? '没备份成功' : why.replace(/。$/, ''))}${rest ? `。另外 ${rest} 项备份好了` : ''}`;
  $('#dl-done-actions').innerHTML = (bad.length ? btn('search', '查看', 'class="primary" data-dl-act="view" title="打开“传输”，看看原因"')
    : btn('open', '打开', `class="primary" data-dl-act="reveal" data-id="${esc(first.id)}" title="${showIn(first)}"`)) + btn('x', '关闭', 'data-dl-act="hide" title="收起这条提示"');
  $('#dl-done-bar').classList.toggle('bad', !!bad.length);
  $('#dl-done-bar').hidden = false;
}

let autoLowSeen = ''; // 关掉过提示的项目
const lowText = (ab) => `磁盘只剩 ${fmtBytes(ab.free)}，自动备份先停下了。至少要留 20 GB，腾出空间后会自动接着备份。`;
$('#auto-actions').onclick = (e) => {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (!act) return;
  autoLowSeen = pid;
  $('#auto-bar').hidden = true;
  if (act === 'settings') openSetup();
};

function openDownloads() {
  hideDlBar(); // 提示说的就在这个窗口里
  dlDrawn = null;
  openModal('downloads', `<h2>传输</h2>
    <div class="row dl-top"><b>备份文件</b>${btn('trash', '清理', `data-dl-act="sweep" title="核对所有项目的媒体备份，选中后移到${trashName()}"`)}
      <span class="spacer"></span><span class="muted">当前项目「${esc(S.project.name)}」的备份</span>${btn('folder', '打开', 'data-dl-act="open-dir" title="打开当前项目的备份文件夹"')}</div>
    <p class="hint">程序运行时，关闭网页也会继续备份。“删除”会将这次备份的文件移到${trashName()}。</p>
    <b>传输记录</b>
    <div class="hint">“移除”只去掉一条记录，“清空”作用于所有项目已结束的记录。已完成的文件保留，未传完的部分会删除。</div>
    <div id="dl-list" class="dl-list"></div>
    <div class="modal-actions"><span class="error" id="dl-err"></span>${btn('clear', '清空', 'data-dl-act="clear" title="移除所有项目已结束的记录和未传完的部分"')}${btn('x', '关闭', 'class="primary" id="dl-close"')}</div>`);
  $('#dl-close').onclick = closeModal;
  $('#modal-box').onclick = dlAction;
  renderDownloadList();
}

// dlInfo 是第二行：多大、从谁那里来的，再是传得怎样了
function dlInfo(d) {
  const from = `${d.restore ? '从同事的备份恢复' : `来自 ${personName(d.peer, d.peerName)}`}${S.projects.length > 1 ? ` · ${projectName(d.project)}` : ''}`;
  if (!d.files) return d.state === 'done' ? `空文件夹 · ${from}` : from;
  const done = d.state === 'done';
  const info = [done || !d.got ? fmtBytes(d.size) : `${fmtBytes(d.got)} / ${fmtBytes(d.size)}`, from];
  if (d.dir) info.push(done ? `${d.files} 个文件` : `${d.done} / ${d.files} 个文件`);
  if (done && d.saved < d.files) info.push(d.saved ? `其中 ${d.files - d.saved} 个本机已经有了` : '本机已经有了，没有重复备份');
  if (d.state === 'running' && d.speed > 0) info.push(`${fmtBytes(Math.round(d.speed))}/秒`, `还要 ${fmtLeft((d.size - d.got) / d.speed)}`);
  return info.join(' · ');
}

// dlNotes 是一项下面的说明：在等什么、为什么没成功、接下来怎么办。
// warn 是不用管、好了会自己接着的，error 要用户看一眼
function dlNotes(d) {
  if (d.state === 'waiting') return [['warn', d.wait && `${d.wait}${d.wait.endsWith('上线') ? '，上线后自动接着备份' : ''}`]];
  if (d.state === 'nospace') return [['warn', '至少要留 20 GB，腾出空间后自动接着备份']];
  if (d.state === 'retrying') return [['warn', d.err]];
  if (d.state === 'checking') return [['muted', '正在核对内容，大文件可能要几分钟']];
  if (d.state === 'removing') return [['muted', `正在核对内容，好了就移到${trashName()}。大文件可能要几分钟`]];
  if (d.state === 'canceled') return [['muted', dlPart(d) && '没传完的部分还留着，点“重试”接着传，点“移除”才删掉']];
  if (!dlBad(d)) return [];
  const failed = d.failed || [];
  const more = d.err ? 0 : (d.failedN || 0) - failed.length; // 整个停下的，原因就是 err 那一条
  return [d.err, ...failed].map((text) => ['error', text]).concat([['muted', failed.length && more > 0 && `另外还有 ${more} 个没备份成功`]]);
}

function dlButtons(d) {
  const act = (icon, text, name, title, cls = '') => btn(icon, text, `class="${cls}" data-dl-act="${name}" data-id="${esc(d.id)}" title="${title}"`);
  const trash = trashName();
  if (d.state === 'removing') return btn('trash', '删除', `class="danger" disabled title="正在移到${trash}"`);
  const out = [];
  if (dlActive(d)) out.push(act('x', '取消', 'cancel', d.auto ? '不备份这个文件了，以后也不再自动备份它。把自动备份关掉再打开，才会重新算上' : '停下来。传好的部分先留着，点“重试”能接着传'));
  if (dlBad(d) || d.state === 'canceled') out.push(act('retry', '重试', 'retry', '没传完的接着传'));
  if (d.done > 0 || d.state === 'done') out.push(act('open', '打开', 'reveal', showIn(d)));
  if (dlEnded(d) && d.saved > 0 && !d.restore) out.push(act('trash', '删除', 'delete', `把这次备份来的文件移到${trash}，还能找回`, 'danger'));
  if (dlEnded(d)) out.push(act('clear', '移除', 'drop', dlPart(d) ? '去掉这条记录，没传完的部分也删掉' : '只去掉这条记录，文件保留'));
  return out.join('');
}

// 传输列表里的一项分成几块。进度每次轮询都变，只换变了的那一块：整个列表重画的话，正按着的按钮被换掉，
// 点了没反应，悬停说明也来不及看
const DL_PARTS = ['dl-head', 'dl-state', 'dl-info', 'dl-btns', 'dl-notes'];
// midCut 是中间省略的文件名：放不下时省掉中间，开头和结尾（版本号、扩展名）都看得到。结尾那段不缩，开头那段按宽度截断
function midCut(name) {
  const chars = [...name];
  const tail = chars.length > 24 ? 12 : 0;
  return `<span class="cut">${esc(chars.slice(0, chars.length - tail).join(''))}</span>${tail ? `<span class="tail">${esc(chars.slice(-tail).join(''))}</span>` : ''}`;
}
const dlRow = (d) => ({
  id: d.id,
  cls: `dl-item ${esc(d.state)}`,
  pct: (d.state === 'done' ? 100 : d.size ? Math.min(100, (d.got / d.size) * 100) : 0).toFixed(1),
  'dl-head': `${d.auto ? '<span class="tag auto" title="程序自动备份的">自动</span>' : '<span class="tag hand" title="你自己点的">手动</span>'}<b class="dl-name" title="${esc(d.location)}"><span>${d.dir ? '📁' : '📄'} </span>${midCut(d.name)}</b>`,
  'dl-state': d.state === 'done' ? '' : dlState(d), // 绿色的满进度条已经说明好了，不再写“已备份”
  word: dlState(d),
  'dl-info': esc(dlInfo(d)),
  'dl-btns': dlButtons(d),
  'dl-notes': dlNotes(d).filter(([, text]) => text).map(([cls, text]) => `<div class="${cls}">${esc(text)}</div>`).join(''),
});
const dlHTML = (r) => `<div class="${r.cls}"><div class="dl-head">${r['dl-head']}</div><span class="dl-state">${r['dl-state']}</span>
  <div class="progress" title="${r.word}"><div style="width:${r.pct}%"></div></div>
  <span class="muted dl-info">${r['dl-info']}</span><span class="row dl-btns">${r['dl-btns']}</span>
  <div class="dl-notes">${r['dl-notes']}</div></div>`;

let dlDrawn = null; // 画出来的是什么样
function renderDownloadList() {
  const box = $('#dl-list');
  if (!box) return;
  const list = S.downloads || [];
  $('[data-dl-act="clear"]').disabled = !list.some(dlEnded);
  const rows = list.map(dlRow);
  const old = dlDrawn;
  dlDrawn = rows;
  if (!old || rows.map((r) => r.id).join() !== old.map((r) => r.id).join()) {
    box.innerHTML = rows.map(dlHTML).join('')
      || '<div class="muted pad">暂无传输记录。选中同事的文件后点“备份”。要备份整个文件夹，请在“成员”里点对方名字旁的“文件”。</div>';
    return;
  }
  rows.forEach((r, i) => {
    const el = box.children[i];
    if (r.cls !== old[i].cls) el.className = r.cls;
    if (r.pct !== old[i].pct) el.querySelector('.progress > div').style.width = `${r.pct}%`;
    if (r.word !== old[i].word) el.querySelector('.progress').title = r.word;
    for (const part of DL_PARTS) if (r[part] !== old[i][part]) el.querySelector(`.${part}`).innerHTML = r[part];
  });
}

async function dlAction(e) {
  const b = e.target.closest('[data-dl-act]');
  if (!b) return;
  const { dlAct: act, id } = b.dataset;
  if (act === 'hide') { hideDlBar(); return; }
  if (act === 'view') { if (S.project) openDownloads(); return; }
  const errEl = $('#dl-err');
  if (errEl) errEl.textContent = '';
  const d = (S.downloads || []).find((x) => x.id === id);
  if (b.classList.contains('busy')) return;
  b.classList.add('busy'); // 有的重试要先问一下对方，等结果的时候不能再点。不用 disabled：键盘的焦点会丢
  try {
    if (act === 'open-dir') await post(inP('/open-backup'));
    else if (act === 'sweep') await openSweep();
    else if (act === 'clear') await clearRecords((S.downloads || []).filter(dlEnded));
    else if (act === 'drop') await dropRecord(d);
    else if (act === 'delete') await deleteDownload(d);
    else await post(`/api/downloads/${encodeURIComponent(id)}/${act}`);
    if (act === 'reveal' && b.closest('#dl-done-bar')) hideDlBar();
  } catch (err) {
    showError(errEl, err);
  }
  await refresh();
  b.classList.remove('busy');
}
$('#dl-done-actions').onclick = dlAction;

// clearRecords 清空所有项目里已经结束的记录，备份好的文件不动
async function clearRecords(list) {
  const n = (state) => list.filter(state).length;
  const lost = n((d) => d.state !== 'done');
  const some = [[n(dlBad), '没备份成功'], [n((d) => d.state === 'canceled'), '已取消']].filter(([k]) => k).map(([k, what]) => `${k} 条${what}`);
  if (!list.length || !await askConfirm('清空所有项目的记录？',
    `共 ${list.length} 条已结束的记录${some.length ? `，其中 ${some.join('、')}` : ''}。备份好的文件都保留。${lost ? '没传完的部分会删掉，清空以后不能再点“重试”。' : ''}`,
    '清空', 'clear', '清掉所有项目里已结束的记录')) return;
  await post('/api/downloads/clear', { ids: list.map((d) => d.id) });
  toast(`已清空 ${list.length} 条记录，已完成的文件保留`);
}

// dropRecord 只去掉一条记录。有没传完的部分时先问一句：移除以后就要从头传了
async function dropRecord(d) {
  if (!d || (dlPart(d) && !await askConfirm(`移除「${d.name}」的记录？`,
    `没传完的部分会删掉，以后要从头备份。${d.done > 0 ? '已经备份好的文件保留。' : ''}`, '移除', 'clear', '去掉这条记录'))) return;
  await post('/api/downloads/clear', { ids: [d.id] });
  toast(d.done > 0 ? '已移除记录，文件保留' : '已移除记录');
}

// movedText 说清楚删除的结果。在访达里改过名、挪走的文件程序找不到，不能说成已经移走了
function movedText({ moved, missing, note }) {
  const out = [];
  if (moved) out.push(`${moved > 1 ? `${moved} 个文件` : ''}已移到${trashName()}`);
  if (missing) out.push(moved ? `另外 ${missing} 个不在原来的位置，没有动` : '文件不在原来的位置了，只移除了记录');
  if (note) out.push(note);
  return out.join('。') || '已移除记录，文件保留';
}

// deleteDownload 把一项备份来的文件移到废纸篓（Windows 是回收站），这条记录也拿掉。
// 程序要先核对这些文件在本机改没改过，大文件可能要几分钟，这期间用户可以去做别的
async function deleteDownload(d) {
  if (!d) return;
  const trash = trashName();
  if (!await askConfirm(`删除「${d.name}」？`,
    `${d.dir ? `这次备份来的 ${d.saved} 个文件` : '这个文件'}会移到${trash}，还能找回，这条记录和未传完的部分也会移除。本机改过或无法核对的文件会保留。\n原主人不在线时，同事就不能再从你这里看了。${d.auto ? '以后也不再自动备份它。' : ''}\n\n${d.location}`,
    '删除', 'trash', `移到${trash}`)) return;
  const now = (S.downloads || []).find((x) => x.id === d.id);
  if (now) now.state = 'removing'; // 不等下一次轮询，马上看得出已经开始了
  if (modalKind === 'downloads') renderDownloadList();
  const r = await post(`/api/downloads/${encodeURIComponent(d.id)}/delete`);
  lastListKey = '';
  toast(movedText(r), r.missing || r.note ? 6000 : 2500);
}

// cancelText 是“移除备份”确认窗口里的话：[特别提醒, 说明]。原主人那里还有、确认不要了、还没回答，后果不一样
function cancelText(v, owner, ownerName) {
  const who = personName(owner, ownerName) || '原主人';
  const online = !!(S.peers || []).find((p) => p.id === owner)?.online;
  const others = (v.holders || []).filter((name) => name !== '本机').join('、'); // 只有在线的
  const it = `这个${noun(v)}`;
  const after = `只将这台电脑上的副本移到${trashName()}，原文件和批注保留。此文件将停止自动备份。`;
  if (!v.backup && !v.old) {
    return ['', `${online ? `${who} 那里还有${it}，以后想要可以再点“备份”。他不在线时，` : `${who} 现在不在线。他上线之前，`}${others ? `只能从 ${others} 那里看` : `大家就看不了${it}了`}。\n${after}`];
  }
  const gone = (S.project.disowned || []).includes(v.fp);
  const why = gone ? `${who} 删除了${it}，并且确认不要了。`
    : v.old ? `这是更早那次导出的，${who} 后来换成了新的。`
      : `${who} 那边现在看不到${it}，他还没确认是不是误删。`;
  if (others) return ['', `${why}${others} 那里也有备份。\n${after}`];
  const last = '现在没看到别人有备份，你这份可能是最后一份。';
  if (gone || v.old) return ['', `${why}${last}删掉以后，就只能看批注和截图了。\n${after}`];
  return [`${why}${last}删掉以后，他要是误删的，就没法从程序里恢复了。`, after];
}

// cancelBackup 是备份过的文件上的“移除备份”：问清楚以后，把本机的这一份移到废纸篓
let canceling = false;
async function cancelBackup() {
  if (!cur || canceling) return;
  const file = cur;
  const project = pid;
  const { v, ownerName } = findVideo(file.owner, file.fp);
  if (!v?.local) return;
  const [warn, body] = cancelText(v, file.owner, ownerName);
  if (!await askConfirm(`移除本机备份「${versionedName(v)}」？`, body, '移除', 'trash', `移到${trashName()}`, { warn, keep: true })) return;
  canceling = true;
  try {
    letGo(project, [file.fp]);
    await post(inP('/backup/remove', project), { owner: file.owner, fp: file.fp });
    toast(`备份已移到${trashName()}`);
  } catch (e) {
    tell(e.message);
  } finally {
    canceling = false;
  }
  lastListKey = '';
  await refresh();
}

async function backupVideo() {
  if (!cur) return;
  try {
    await post(inP('/backup'), { owner: cur.owner, fp: cur.fp });
  } catch (e) {
    tell(e.message);
    return;
  }
  lastListKey = '';
  await refresh();
  toast('开始备份，点左上角“传输”看进度', 4000);
}
$('#btn-downloads').onclick = () => S?.project && openDownloads();
