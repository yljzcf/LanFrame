'use strict';

// ---------- 原主人删掉、同事还有备份的文件 ----------
// 先问原主人是不是误删（S.project.lost）；他确认不用恢复以后，才问存着备份的人要不要清理（S.project.unwanted），见 backup_gone.go。
// 在顶部提示一条，点“查看”打开窗口，勾选以后一起回答。

const goneLater = new Set(); // 点过“稍后”的，刷新网页之前不再提示
const goneKey = (kind, v) => `${pid}:${kind}:${v.fp}`;
// goneNow 是现在要问的：先问自己误删的，再问要清理的
function goneNow() {
  for (const kind of ['lost', 'unwanted']) {
    const list = (S?.project?.[kind] || []).filter((v) => !goneLater.has(goneKey(kind, v)));
    if (list.length) return { kind, list };
  }
  return null;
}
const goneOwner = (v) => personName(v.origin, v.originName);

function goneSays({ kind, list }) {
  const name = `「${versionedName(list[0])}」`;
  const files = list.length > 1 ? `${name}等 ${list.length} 个文件` : name;
  if (kind === 'lost') return `你分享的${files}已经不在了，${list.length > 1 ? '同事' : list[0].holders.join('、')}那里还有备份。是误删的话，可以恢复。`;
  const owners = [...new Set(list.map(goneOwner))];
  return `${owners.length > 1 ? '同事' : owners[0]}删除了${files}，确认不要了。你这里还有备份，要清理吗？`;
}

function renderGone() {
  const now = goneNow();
  $('#gone-bar').hidden = !now;
  if (!now) return;
  const text = goneSays(now);
  if ($('#gone-text').textContent !== text) $('#gone-text').textContent = text;
}
$('#gone-actions').addEventListener('click', (e) => {
  const act = e.target.closest('[data-gone]')?.dataset.gone;
  const now = goneNow();
  if (!act || !now) return;
  if (act === 'view') { openGone(now); return; }
  now.list.forEach((v) => goneLater.add(goneKey(now.kind, v)));
  renderGone();
});

// tellHolders 请存着备份的同事清理现在选中的文件，和窗口里点「通知」是一回事
async function tellHolders() {
  const file = cur, project = pid;
  const { v } = findVideo(file?.owner, file?.fp);
  if (!v?.holders?.length) return;
  const who = v.holders.join('、');
  if (!await askConfirm(`通知同事清理「${versionedName(v)}」？`, `${who}那里还有备份。通知以后，对方可以选择清理或保留，批注都会留着。`, '通知', 'bell', '告诉存着备份的同事，可以清理了',
    { warn: '对方清理以后，这个文件就找不回来了。是误删的话，先不要通知。' })) return;
  try {
    await post(inP('/gone/drop', project), { fps: [file.fp] });
    toast(`已通知${who}`);
  } catch (e) { tell(e.message); }
  lastListKey = '';
  await refresh();
}

// 点了系统通知进来的：换到那个项目，打开清理的窗口。刚打开时列表可能还没取到，等一会儿
let pendingGone = null; // { project, since }
async function tryOpenGone() {
  const g = pendingGone;
  if (!g || g.busy || !S?.projects || covered()) return;
  if (Date.now() - g.since > 20000 || !S.projects.some((p) => p.id === g.project)) { pendingGone = null; return; }
  if (pid !== g.project) {
    g.busy = true;
    await switchProject(g.project, false);
    g.busy = false;
    return;
  }
  const list = S.project?.unwanted || [];
  if (!list.length) return;
  pendingGone = null;
  openGone({ kind: 'unwanted', list });
}

function openGone({ kind, list }) {
  const lost = kind === 'lost';
  const project = pid;
  const row = (v) => `<label class="gone-row"><input type="checkbox" data-fp="${esc(v.fp)}" checked>
    <span class="name" title="${esc(v.name)}">${ico(KIND_ICON[kindOfV(v)], 'kind-ico')}${esc(versionedName(v))}</span>
    <span class="muted">${fmtBytes(v.size)} · ${esc(lost ? `备份在 ${v.holders.join('、')}` : `${goneOwner(v)} 的`)}</span></label>`;
  openModal('gone', `<h2>${lost ? '是误删的吗？' : '要清理这些备份吗？'}</h2>
    <p class="muted">${lost
    ? '在“分享”中找不到这些原文件，同事那里还有备份。点“恢复”可放回“分享”文件夹。不要了就点“通知”，告诉存着备份的同事可以清理，由他们决定清理还是保留，以后不再问你。还没决定请点“关闭”。'
    : `原主人删除了这些文件，并且确认不是误删、不用恢复。点“清理”，你的备份会移到${trashName()}，批注会保留；没有别人存着的话，就只能看批注和截图了。点“保留”，以后不再问。`}</p>
    <div class="gone-list">${list.map(row).join('')}</div>
    <div class="modal-actions"><span class="error" id="gone-err"></span>${btn('x', '关闭', 'data-gone="close" title="先不处理，提示还留着"')}${lost
    ? btn('bell', '通知', 'data-gone="drop" title="不恢复了，告诉存着备份的同事可以清理"') + btn('undo', '恢复', 'class="primary" data-gone="restore" title="把勾选的从同事的备份里拿回来"')
    : btn('save', '保留', 'data-gone="keep" title="勾选的备份继续留着，以后不再问"') + btn('trash', '清理', `class="danger-solid" data-gone="clean" title="把勾选的备份移到${trashName()}"`)}</div>`,
  { dirty: () => false });
  const err = $('#gone-err');
  let busy = false;
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-gone]')?.dataset.gone;
    if (!act || busy) return;
    if (act === 'close') { closeModal(); return; }
    const fps = [...document.querySelectorAll('.gone-row input')].filter((x) => x.checked).map((x) => x.dataset.fp);
    if (!fps.length) { err.textContent = '请先勾选文件'; return; }
    busy = true;
    err.textContent = '';
    try {
      if (act === 'clean') letGo(project, fps);
      const result = await post(inP(`/gone/${act}`, project), { fps });
      const { n } = result;
      if (err.isConnected) closeModal();
      if (act === 'clean') showCleanResult(result, fps.length);
      else toast({
        restore: `开始恢复 ${n} 个文件，点左上角“传输”看进度`, drop: '已通知存着备份的同事',
        keep: '备份会继续留着',
      }[act], 4000);
    } catch (e2) {
      showError(err, e2);
    }
    busy = false;
    lastListKey = '';
    await refresh();
  };
}

// ---------- 清理：原主人那边已经没有的备份 ----------
// 在“传输”里点“清理”打开，所有项目的一起列。只有原主人确认不要了的默认勾上；别的可能是误删，或者他的电脑没连上，
// 写明原因，由用户自己勾，免得一次把最后一份都清掉。

// sweepWhy 说明一个备份为什么列在这里，和还有谁存着
function sweepWhy(v) {
  const why = { disowned: v.kept ? '他确认不要了，你说过要留着' : '他确认不要了', old: `${fmtTime(v.modTime)} 的旧导出，他后来换成了新的`, lost: '他还没确认是不是误删' }[v.why] || '对方离线或文件清单尚未载入，暂时无法确认';
  return `${why}；${v.others.length ? `${v.others.join('、')} 那里也有` : '没看到别人有备份'}`;
}
const sweepRisky = (v) => (v.why === 'lost' || v.why === 'unknown') && !v.others.length; // 可能是最后一份，原主人还可能要

function showCleanResult({ n, changed = 0, missing = 0, note }, selected) {
  if (n === selected && !note) { toast(`${n} 个备份已移到${trashName()}`, 4000); return; }
  const other = Math.max(0, selected - n - changed - missing);
  tell(`已移到${trashName()} ${n} 个，已变动并保留 ${changed} 个，找不到 ${missing} 个，其余未处理 ${other} 个。${note ? '\n' + note : other ? '原件可能已恢复，或项目状态有变化。' : ''}`);
}

async function openSweep() {
  const modal = modalId, project = pid;
  const order = ['disowned', 'old', 'lost', 'unknown'];
  const list = (await api('/api/leftovers')).sort((a, b) => !!a.kept - !!b.kept || order.indexOf(a.why) - order.indexOf(b.why));
  if (modalId !== modal || project !== pid || dialog) return;
  if (!list.length) { toast('暂时没有可清理的媒体备份。'); return; }
  const row = (v, i) => `<label class="gone-row"><input type="checkbox" data-i="${i}" ${v.why === 'disowned' && !v.kept ? 'checked' : ''}>
    <span class="name" title="${esc(v.name)}">${ico(KIND_ICON[kindOfV(v)], 'kind-ico')}${esc(versionedName(v))}<span class="why${sweepRisky(v) ? ' warn' : ''}">${esc(sweepWhy(v))}</span></span>
    <span class="muted">${fmtBytes(v.size)} · ${esc(personName(v.owner, v.ownerName))} 的${S.projects.length > 1 ? ` · ${esc(projectName(v.project))}` : ''}</span></label>`;
  const back = () => { if (S.project) openDownloads(); else closeModal(); };
  openModal('sweep', `<h2>清理备份</h2>
    <p class="muted">这里列出原文件已删除、被替换或暂时无法确认的媒体备份。请逐项核对。勾选后点“清理”，只将本机副本移到${trashName()}，停止自动备份这些文件。批注保留。</p>
    <div class="row sweep-top"><label class="toggle"><input type="checkbox" id="sw-all">全选</label><span class="spacer"></span><span class="muted" id="sw-sum"></span></div>
    <div class="gone-list">${list.map(row).join('')}</div>
    <p class="sweep-warn" id="sw-warn"></p>
    <div class="modal-actions"><span class="error" id="sw-err"></span>${btn('x', '关闭', 'data-sweep="close" title="回到“传输”"')}${btn('trash', '清理', `class="danger-solid" data-sweep="clean" id="sw-ok" title="把勾选的备份移到${trashName()}"`)}</div>`,
  { dirty: () => false, dismiss: back });
  const err = $('#sw-err');
  const boxes = () => [...document.querySelectorAll('.gone-row input')];
  const picked = () => boxes().filter((x) => x.checked).map((x) => list[x.dataset.i]);
  let busy = false;
  const update = () => {
    const now = picked();
    const risky = now.filter(sweepRisky).length;
    $('#sw-sum').textContent = now.length ? `选了 ${now.length} 个，共 ${fmtBytes(now.reduce((n, v) => n + v.size, 0))}` : `共 ${list.length} 个，还没有选`;
    $('#sw-warn').textContent = risky ? `选中的有 ${risky} 个，原主人还没说不要，也没看到别人有备份，可能是最后一份。` : '';
    $('#sw-ok').disabled = busy || !now.length;
    $('#sw-all').checked = now.length === list.length;
    $('#sw-all').indeterminate = now.length > 0 && now.length < list.length;
  };
  $('#modal-box').onchange = (e) => {
    if (e.target.id === 'sw-all') boxes().forEach((x) => { x.checked = e.target.checked; });
    update();
  };
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-sweep]')?.dataset.sweep;
    if (act === 'close') { back(); return; }
    const now = picked();
    if (act !== 'clean' || busy || !now.length) return;
    busy = true;
    err.textContent = '';
    update();
    try {
      for (const id of new Set(now.map((v) => v.project))) letGo(id, now.filter((v) => v.project === id).map((v) => v.fp));
      const result = await post('/api/leftovers/clean', now.map((v) => ({ project: v.project, fp: v.fp })));
      if (err.isConnected) back();
      showCleanResult(result, now.length);
    } catch (e2) {
      showError(err, e2);
    }
    busy = false;
    if (err.isConnected) update();
    lastListKey = '';
    await refresh();
  };
  update();
}
