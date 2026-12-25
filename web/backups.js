'use strict';

// ---------- 从同事电脑拿文件 ----------
// 同事共享文件夹里的文件都能浏览和备份（只读）。备份由程序在后台做：网页关了也继续，断了从断点继续备份。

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
    openModal('files', `<h2>${esc(peer.name)} 的文件</h2>
      <div class="crumbs" id="fl-crumbs"></div>
      <div class="file-list" id="fl-list"></div>
      <p class="muted">保存到本项目的“备份”文件夹，按原始来源分类。原主人离线时，同事仍能从你这里播放已备份的媒体。</p>
      <div class="modal-actions"><span class="muted" id="fl-sum"></span><span class="error" id="fl-err"></span>${btn('x', '关闭', 'id="fl-close"')}${btn('download', '备份', 'class="primary" id="fl-ok" disabled title="备份勾选的文件和文件夹"')}</div>`);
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
  $('#fl-err').textContent = '正在读取清单并检查已有备份…关闭窗口后仍会继续。';
  try {
    await post(inP('/downloads', project), { peer: selection.peer, paths });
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
  toast(`已提交 ${paths.length} 项，点左上角“备份”查看进度`);
}

const dlStates = {
  queued: '排队中', running: '备份中', waiting: '等对方上线，上线后自动继续备份', paused: '服务已暂停，恢复后继续备份',
  nospace: '磁盘快满了，先停下', retrying: '网络不稳，正在重试', done: '已备份', partial: '部分文件没备份成功', failed: '备份失败', canceled: '已取消',
};
const dlActive = (d) => ['queued', 'running', 'waiting', 'paused', 'nospace', 'retrying'].includes(d.state);

function fmtLeft(sec) {
  if (sec < 60) return `${Math.ceil(sec)} 秒`;
  if (sec < 3600) return `${Math.ceil(sec / 60)} 分钟`;
  return `${(sec / 3600).toFixed(1)} 小时`;
}

let dlSeen = null; // 已经提示过"备份完了"的备份

// renderDownloads 在每次轮询时更新：侧栏顶部"备份"上的数字、备份完的提示、开着的备份列表。
function renderDownloads() {
  const list = (S.downloads || []).filter((d) => !d.auto); // 自动备份的不打扰，只在备份列表里看得到
  const active = list.filter(dlActive).length;
  // 侧栏顶部的"备份"：备份中的是蓝色数字，没备份成功的是红色数字
  const failed = list.filter((d) => d.state === 'failed' || d.state === 'partial').length;
  const badge = $('#btn-downloads .badge');
  badge.hidden = !active && !failed;
  badge.className = `badge ${active ? 'blue' : ''}`;
  badge.textContent = active || failed;
  $('#btn-downloads').title = active ? `备份中 ${active} 项，点开看进度` : failed ? `${failed} 项没备份成功，点开看看` : '从同事那里拿的文件';
  // 刚打开网页时已经下完的不再提示
  if (dlSeen === null) dlSeen = new Set(list.filter((d) => d.doneAt).map((d) => d.id));
  const done = list.filter((d) => d.doneAt && !dlSeen.has(d.id));
  if (done.length) {
    done.forEach((d) => dlSeen.add(d.id));
    const fresh = done.find((d) => d.state !== 'done') || done[0]; // 有没备份成功的先说它
    const ok = fresh.state === 'done';
    const more = done.length > 1 ? `等 ${done.length} 项` : '';
    $('#dl-done-text').textContent = ok ? `已从 ${fresh.peerName} 拿到「${fresh.name}」${more}` : `从 ${fresh.peerName} 拿「${fresh.name}」${dlStates[fresh.state]}`;
    $('#dl-done-actions').innerHTML = (ok ? btn('open', '打开所在文件夹', `class="primary" data-dl-act="reveal" data-id="${esc(fresh.id)}" title="打开所在文件夹"`)
      : btn('search', '查看', `class="primary" data-dl-act="reveal" data-id="${esc(fresh.id)}" title="打开所在文件夹看看"`)) + btn('x', '关闭', 'data-dl-act="hide"');
    $('#dl-done-bar').hidden = false;
  }
  if (modalKind === 'downloads') renderDownloadList();
  // 自动备份因为磁盘快满停下时提示一次，腾出空间、下次再停时再提示
  const ab = S.project.autoBackup;
  if (!ab.low) autoLowSeen = '';
  $('#auto-bar').hidden = !ab.low || autoLowSeen === pid;
  if (ab.low) $('#auto-text').textContent = lowText(ab);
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

// renderAutoHint 是"设置"里自动备份下面的一行：还有多少没备份、磁盘剩多少（窗口开着时跟着变）
function renderAutoHint() {
  const el = $('#su-auto-hint');
  const ab = S.project?.autoBackup;
  if (!el || !ab) return;
  const tasks = (S.downloads || []).filter((d) => d.project === pid && d.auto);
  const active = tasks.filter(dlActive).length;
  const failed = tasks.filter((d) => ['failed', 'partial'].includes(d.state)).length;
  const staged = $('#su-auto').checked !== ab.on || Number($('#su-limit').value) !== ab.limitMB;
  const status = [];
  if (active) status.push(`正在备份或排队 ${active} 项`);
  if (failed) status.push(`${failed} 项失败，可在“备份”中重试`);
  if (ab.todo) status.push(`${ab.on ? '待安排' : '开启后可备份'} ${ab.todo} 项，共 ${fmtBytes(ab.bytes)}`);
  if (S.project.brief) status.push('正在统计待备份文件…');
  else if (!status.length) status.push('当前没有符合条件的新任务');
  const text = staged ? '点“保存”后按新条件计算备份任务。'
    : ab.on && ab.low ? lowText(ab) : status.join('，') + '。' + (ab.free ? `磁盘剩余 ${fmtBytes(ab.free)}，低于 20 GB 时暂停。` : '');
  if (el.textContent !== text) el.textContent = text;
  el.classList.toggle('warn', !!(ab.on && ab.low));
}

function openDownloads() {
  openModal('downloads', `<h2>备份</h2>
    <div class="row"><span class="muted">下方列出所有项目的备份，文件按原始来源分类。</span><span class="spacer"></span>${btn('folder', `打开「${esc(S.project.name)}」备份目录`, 'data-dl-act="open-dir" title="打开这个项目的“备份”文件夹"')}</div>
    <div id="dl-list" class="dl-list"></div>
    <div class="modal-actions"><span class="error" id="dl-err"></span>${btn('clear', '清除所有项目的已结束记录', 'data-dl-act="clear" title="只清除已结束的任务记录，保留已备份的文件"')}${btn('x', '关闭', 'class="primary" id="dl-close"')}</div>`);
  $('#dl-close').onclick = closeModal;
  $('#modal-box').onclick = dlAction;
  renderDownloadList();
}

function renderDownloadList() {
  const list = S.downloads || [];
  $('[data-dl-act="clear"]').disabled = !list.some((d) => !dlActive(d));
  const html = list.map((d) => {
    const pct = d.size ? Math.min(100, (d.got / d.size) * 100) : (d.state === 'done' ? 100 : 0);
    const info = [`${fmtBytes(d.got)} / ${fmtBytes(d.size)}`];
    if (d.dir) info.push(`${d.done} / ${d.files} 个文件`);
    if (d.state === 'running' && d.speed > 0) info.push(`${fmtBytes(Math.round(d.speed))}/秒`, `还要 ${fmtLeft((d.size - d.got) / d.speed)}`);
    const btns = [];
    const id = `data-id="${esc(d.id)}"`;
    if (dlActive(d)) btns.push(btn('x', '取消', `data-dl-act="cancel" ${id} title="${d.auto ? '取消此次备份，重新开启自动备份后会再次尝试' : '取消备份'}"`));
    if (['failed', 'partial', 'canceled'].includes(d.state)) btns.push(btn('retry', '重试', `data-dl-act="retry" ${id}`));
    if (d.state !== 'canceled') btns.push(btn('open', '打开所在文件夹', `data-dl-act="reveal" ${id} title="打开所在文件夹"`));
    if (!dlActive(d)) btns.push(btn('trash', d.saved ? (S.os === 'windows' ? '移到回收站' : '移到废纸篓') : '删除记录', `class="danger" data-dl-act="delete" ${id}`));
    const errs = [d.err, ...(d.failed || [])].filter(Boolean);
    return `<div class="dl-item ${d.state}">
      <div class="row"><b class="dl-name" title="${esc(d.location)}">${d.dir ? '📁' : '📄'} ${esc(d.name)}</b>${d.auto ? '<span class="tag auto" title="自动备份的">自动</span>' : ''}<span class="muted">来自 ${esc(d.peerName)}${S.projects.length > 1 ? ` · ${esc(projectName(d.project))}` : ''}</span><span class="spacer"></span><span class="dl-state">${dlStates[d.state] || d.state}</span></div>
      <div class="progress"><div style="width:${pct.toFixed(1)}%"></div></div>
      <div class="row"><span class="muted">${info.join(' · ')}</span><span class="spacer"></span>${btns.join('')}</div>
      ${errs.map((e) => `<div class="error dl-err">${esc(e)}</div>`).join('')}
    </div>`;
  }).join('') || '<div class="muted pad">暂无备份。从左侧选择同事的文件，点“备份”，也可以在“成员”中点“浏览文件”批量备份。</div>';
  const box = $('#dl-list');
  if (box && box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

async function dlAction(e) {
  const btn = e.target.closest('[data-dl-act]');
  if (!btn) return;
  const act = btn.dataset.dlAct;
  if (act === 'hide') { $('#dl-done-bar').hidden = true; return; }
  if (act === 'delete') { deleteDownload(btn.dataset.id); return; }
  try {
    if (act === 'open-dir') await post(inP('/open-backup'));
    else if (act === 'clear') {
      const ended = (S.downloads || []).filter((d) => !dlActive(d));
      if (!ended.length) return;
      const failed = ended.filter((d) => d.state === 'failed' || d.state === 'partial').length;
      const canceled = ended.filter((d) => d.state === 'canceled').length;
      const ok = await askConfirm('清除所有项目的已结束记录？',
        `共 ${ended.length} 条，含 ${failed} 条失败或部分失败、${canceled} 条已取消。已备份的文件会保留。清除后无法从这些记录重试。`,
        '清除记录', 'clear');
      if (!modalKind && S.project) openDownloads();
      if (!ok) return;
      await post('/api/downloads/clear', { ids: ended.map((d) => d.id) });
    } else await post(`/api/downloads/${encodeURIComponent(btn.dataset.id)}/${act}`);
    if (act === 'reveal' && btn.closest('#dl-done-bar')) $('#dl-done-bar').hidden = true;
    await refresh();
  } catch (err) {
    if ($('#dl-err')) $('#dl-err').textContent = err.message;
    else alert(err.message);
  }
}
$('#dl-done-actions').onclick = dlAction;

// deleteDownload 把一项备份拿到的东西移到废纸篓（Windows 是回收站），这条备份记录也拿掉。
// 确认窗口会盖住备份列表，确认或取消后再把备份列表打开。
async function deleteDownload(id) {
  const d = (S.downloads || []).find((x) => x.id === id);
  if (!d) return;
  const trash = S.os === 'windows' ? '回收站' : '废纸篓';
  const action = d.saved ? `移到${trash}` : '删除记录';
  let body = d.saved
    ? `${d.dir ? `本次备份新增的 ${d.saved} 个文件` : `「${d.name}」`}将移到${trash}，这条记录也会删除。\n\n${d.location}`
    : '只删除这条记录。已存在的文件和旧版备份会保留。';
  if (d.fp && d.saved) body += `\n\n移除后，其他成员将无法再从你这里播放这份备份。`;
  const ok = await askConfirm(d.saved ? '移除本地备份' : '删除备份记录', body, action, 'trash');
  let err = '';
  if (ok) {
    try {
      await post(`/api/downloads/${encodeURIComponent(id)}/delete`);
      lastListKey = '';
      await refresh();
    } catch (e) {
      err = e.message;
    }
  }
  openDownloads();
  if (err) $('#dl-err').textContent = err;
  else if (ok && d.done) toast(`已移到${trash}`);
}

async function backupVideo() {
  if (!cur) return;
  try {
    await post(inP('/backup'), { owner: cur.owner, fp: cur.fp });
  } catch (e) {
    alert(e.message);
    return;
  }
  lastListKey = '';
  await refresh();
  toast(`开始备份，点左上角“备份”查看进度和保存位置`);
}
$('#btn-downloads').onclick = () => S?.project && openDownloads();
