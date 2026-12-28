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

function openGone({ kind, list }) {
  const lost = kind === 'lost';
  const project = pid;
  const row = (v) => `<label class="gone-row"><input type="checkbox" data-fp="${esc(v.fp)}" checked>
    <span class="name" title="${esc(v.name)}">${ico(KIND_ICON[kindOfV(v)], 'kind-ico')}${esc(versionedName(v))}</span>
    <span class="muted">${fmtBytes(v.size)} · ${esc(lost ? `备份在 ${v.holders.join('、')}` : `${goneOwner(v)} 的`)}</span></label>`;
  openModal('gone', `<h2>${lost ? '是误删的吗？' : '要清理这些备份吗？'}</h2>
    <p class="muted">${lost
    ? '这些文件你分享过，现在不在你的电脑上了，同事那里还有备份。误删的点“恢复”，会放回“分享”文件夹。不是误删的点“不用”，以后不再问，存着备份的同事会收到提示，可以清理他的那一份。批注都会保留。'
    : `原主人删除了这些文件，并且确认不是误删、不用恢复。点“清理”，你的备份会移到${trashName()}，批注会保留；没有别人存着的话，就只能看批注和截图了。点“保留”，以后不再问。`}</p>
    <div class="gone-list">${list.map(row).join('')}</div>
    <div class="modal-actions"><span class="error" id="gone-err"></span>${btn('x', '关闭', 'data-gone="close" title="先不处理，提示还留着"')}${lost
    ? btn('check', '不用', 'data-gone="drop" title="不是误删，勾选的不用恢复"') + btn('undo', '恢复', 'class="primary" data-gone="restore" title="把勾选的从同事的备份里拿回来"')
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
      const { n } = await post(inP(`/gone/${act}`, project), { fps });
      if (err.isConnected) closeModal();
      toast({
        restore: `开始恢复 ${n} 个文件，点左上角“传输”看进度`, drop: '记下了，会告诉存着备份的同事',
        clean: `${n} 个备份已移到${trashName()}`, keep: '备份会继续留着',
      }[act], 4000);
    } catch (e2) {
      showError(err, e2);
    }
    busy = false;
    lastListKey = '';
    await refresh();
  };
}
