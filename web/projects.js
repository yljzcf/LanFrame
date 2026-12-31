'use strict';

// ---------- 项目和标签页 ----------
// 一个加入码是一个项目，各有自己的文件夹、批注、成员和提醒。所有项目都在后台同步，标签页只切换看哪个。

const views = new Map(); // 项目 -> 离开时在看什么，切回来接着看：{ owner, fp, frame }
let tabsKey = '';

const activeProjects = () => S?.projects || [];
const projectName = (id) => (S.projects || []).find((p) => p.id === id)?.name || '';

function renderTabs() {
  const list = activeProjects();
  const key = JSON.stringify([pid, list.map((p) => [p.id, p.name, p.unread, p.error])]);
  if (key === tabsKey) return;
  tabsKey = key;
  $('#tabs').innerHTML = list.map((p) => `<div class="tab ${p.id === pid ? 'active' : ''}" data-pid="${esc(p.id)}"
      title="${esc(p.name)}${p.error ? '（共享文件夹打不开）' : ''}${p.unread ? `，${p.unread} 条新提醒` : ''}"><span class="tab-name" tabindex="0" role="tab" aria-selected="${p.id === pid}">${esc(p.name)}</span>${p.error ? '<span class="tab-warn">!</span>' : ''}${p.unread ? `<span class="badge">${p.unread > 99 ? '99+' : p.unread}</span>` : ''}<span class="tab-acts"><button data-tab-act="menu" title="项目菜单" aria-label="${esc(p.name)}的项目菜单" aria-haspopup="menu" aria-expanded="false">${ico('more')}</button></span></div>`).join('');
  closeTabMenu();
  $('#tabs .tab.active')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

const onTab = (e) => {
  const t = e.target.closest('[data-pid]');
  if (!t) return;
  const act = e.target.closest('[data-tab-act]');
  if (!act) switchProject(t.dataset.pid);
  else openTabMenu(t.dataset.pid, act);
};
$('#tabs').addEventListener('click', onTab);
$('#tabs').addEventListener('keydown', (e) => {
  if (e.key !== 'Enter' && e.key !== ' ') return;
  e.stopPropagation(); // 空格不要同时播放视频
  if (e.target.closest('[data-tab-act]')) return; // 按钮自己会响应
  e.preventDefault();
  onTab(e);
});
// 标签页上三个点的菜单
let tabMenuFor = '';
function openTabMenu(id, at) {
  const same = tabMenuFor === id;
  closeTabMenu();
  if (same) return; // 再点一次收起
  tabMenuFor = id;
  const el = $('#tab-menu');
  el.innerHTML = btn('image', '资产', 'role="menuitem" data-menu="assets" title="到资产库看这个项目选用的资产，也能选用、移出"')
    + btn('users', '邀请', 'role="menuitem" data-menu="share" title="复制邀请链接（含加入码），只发给要加入的人"')
    + btn('rename', '改名', 'role="menuitem" data-menu="rename" title="改项目名称，所有成员都会看到"')
    + btn('x', '退出', 'role="menuitem" class="danger" data-menu="remove" title="退出这个项目，电脑上的文件夹保留"');
  el.hidden = false;
  const r = at.getBoundingClientRect();
  el.style.left = `${Math.max(8, Math.min(r.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${r.bottom + 6}px`;
  at.classList.add('open');
  at.setAttribute('aria-expanded', 'true');
  el.querySelector('button').focus();
}
function closeTabMenu() {
  if (!tabMenuFor) return;
  tabMenuFor = '';
  $('#tab-menu').hidden = true;
  $('#tabs .open')?.setAttribute('aria-expanded', 'false');
  $('#tabs .open')?.classList.remove('open');
}
$('#tab-menu').addEventListener('click', (e) => {
  const act = e.target.closest('[data-menu]')?.dataset.menu;
  const id = tabMenuFor;
  closeTabMenu();
  if (act === 'assets') toAssets(id);
  if (act === 'share') shareProject(id);
  if (act === 'rename') renameProject(id);
  if (act === 'remove') removeProject(id);
});
document.addEventListener('pointerdown', (e) => { if (!e.target.closest('#tab-menu, [data-tab-act=menu]')) closeTabMenu(); });
$('#tabs').addEventListener('scroll', closeTabMenu);

$('#tab-menu').addEventListener('keydown', (e) => {
  const items = [...e.currentTarget.querySelectorAll('button')];
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  e.preventDefault();
  e.stopPropagation();
  items[(items.indexOf(e.target) + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length].focus();
});

function renameProject(id) {
  const current = projectName(id);
  openModal('rename-project', `<h2>项目改名</h2>
    <label class="field" for="project-name">项目名称</label>
    <input id="project-name" type="text" maxlength="40" value="${esc(current)}" autocomplete="off">
    <p class="muted">所有成员都会看到新名称。共享文件夹的名字和加入码不变。</p>
    <div class="modal-actions"><span class="error" id="rename-error"></span>${btn('x', '取消', 'id="rename-cancel"')}${btn('save', '保存', 'class="primary" id="rename-save"')}</div>`);
  const input = $('#project-name');
  const save = $('#rename-save');
  const cancel = $('#rename-cancel');
  const err = $('#rename-error');
  cancel.onclick = closeModal;
  save.onclick = async () => {
    const name = input.value.trim();
    if (!name) { err.textContent = '请输入项目名称'; input.focus(); return; }
    if (name === current) { closeModal(); return; }
    save.disabled = cancel.disabled = true;
    try {
      await post(inP('/info', id), { name });
      if (save.isConnected) closeModal();
      await refresh();
      toast(`项目已改名为「${name}」`);
    } catch (e) { showError(err, e); save.disabled = cancel.disabled = false; }
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !composing(e)) save.click(); });
  input.select();
}

// 标签太多时横向滚动，普通鼠标的滚轮也能滚
$('#tabs').addEventListener('wheel', (e) => {
  if (e.deltaX || e.shiftKey) return;
  e.preventDefault();
  $('#tabs').scrollLeft += e.deltaY;
}, { passive: false });

let enteredAt = Date.now(); // 什么时候打开、换到这个项目的：头几秒同事和文件都还在找，不能说“没有”

// enterProject 把网页换到另一个项目，正在看的文件先收起来。内容等下一次 refresh 拿到
function enterProject(id) {
  if (id !== pid) enteredAt = Date.now();
  appliedState = stateSeq; // 切走再切回同一标签时，忽略此前发出的轮询
  if (cur) leaveVideo();
  resetSearch();
  pid = id;
  try { localStorage.setItem('project', id); } catch { /* 下次从第一个项目开始 */ }
  lastListKey = '';
  namesKey = '';
}

// switchProject 切换标签页。resume 为真时接着看上次离开时看的文件。用户不想丢下没发布的批注时返回 false
async function switchProject(id, resume = true) {
  if (id === pid && S?.project?.id === id) return true;
  if (!canLeaveEditor()) return false;
  if (cur) views.set(pid, { owner: cur.owner, fp: cur.fp, frame });
  enterProject(id);
  setState({ ...S, project: null });
  renderVideos(); // 新项目载入前不能点击旧项目的文件
  renderProjectBars();
  renderTabs();
  await refresh();
  const v = views.get(id);
  if (resume && pid === id && v && !cur && await openListedVideo(v.owner, v.fp) && v.frame) pendingSeek = { fp: v.fp, frame: v.frame };
  return pid === id;
}

// leaveVideo 收起正在看的文件，回到什么都没选的样子
function leaveVideo() {
  stashReply(true);
  stashEditor(true);
  if (editor) closeEditor(); // 正在提交的收不成草稿，结果照样会回来
  cur = null;
  focused = null;
  frame = 0;
  anns = { items: [], deleted: [] };
  annVersion = null;
  videoOffline = false;
  pendingSeek = null;
  showMsg('');
  clearMedia();
  $('#player').hidden = true;
  $('#empty-hint').hidden = false;
  renderComments();
}

// 退出项目只清理本机记录，保留共享文件夹。
async function removeProject(id) {
  const p = S.projects.find((x) => x.id === id);
  if (!p) return;
  const typing = hasProjectDrafts(id);
  const ok = await askConfirm(`退出项目「${p.name}」？`, `退出后，看不到这个项目里同事分享的内容和批注，也不再分享你的。未完成的备份会取消，成员列表和已读记录会清除。${typing ? '这个项目里还没发布的批注和回复草稿也会丢掉。' : ''}\n\n你电脑上的文件夹不删，里面的视频、批注、备份都留着：\n${p.shareDir}\n\n以后用同一个加入码、选同一个文件夹，能加回来。`, '退出', 'x');
  if (!ok) return;
  try {
    await post(`/api/projects/${id}/remove`);
    forgetProjectDrafts(id);
    views.delete(id);
    collapsedGroups.delete(id);
    try { localStorage.removeItem('collapsed:' + id); } catch { /* 隐私模式 */ }
    inboxes.delete(id);
    await refresh();
    toast(`已退出「${p.name}」`);
  } catch (e) {
    tell(e.message);
  }
}
