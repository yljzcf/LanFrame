'use strict';

// ---------- 项目和标签页 ----------
// 一个验证码是一个项目，各有自己的文件夹、批注、成员和提醒。所有项目都在后台同步，标签页只切换看哪个。

const views = new Map(); // 项目 -> 离开时在看什么，切回来接着看：{ owner, fp, frame }
let tabsKey = '';

const activeProjects = () => S?.projects || [];
const projectName = (id) => (S.projects || []).find((p) => p.id === id)?.name || '';

function renderTabs() {
  const list = activeProjects();
  const key = JSON.stringify([pid, list.map((p) => [p.id, p.name, p.unread, p.error])]);
  if (key === tabsKey) return;
  tabsKey = key;
  $('#tabs').innerHTML = list.map((p) => `<div class="tab ${p.id === pid ? 'active' : ''}" data-pid="${p.id}"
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
  el.innerHTML = btn('users', '邀请成员', 'role="menuitem" data-menu="share" title="复制项目邀请链接，含验证码，只发给要加入的人"')
    + btn('rename', '重新命名', 'role="menuitem" data-menu="rename" title="更改项目显示名称，所有成员可见"')
    + btn('x', '退出项目', 'role="menuitem" class="danger" data-menu="remove"');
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
  if (act === 'share') shareProject(id);
  if (act === 'rename') renameProject(id);
  if (act === 'remove') removeProject(id);
});
document.addEventListener('pointerdown', (e) => { if (!e.target.closest('#tab-menu, [data-tab-act=menu]')) closeTabMenu(); });
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeTabMenu(); });
$('#tabs').addEventListener('scroll', closeTabMenu);

$('#tab-menu').addEventListener('keydown', (e) => {
  const items = [...e.currentTarget.querySelectorAll('button')];
  if (e.key === 'Escape') $('#tabs .open')?.focus();
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  e.preventDefault();
  e.stopPropagation();
  items[(items.indexOf(e.target) + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length].focus();
});

function renameProject(id) {
  const current = projectName(id);
  openModal('rename-project', `<h2>重新命名项目</h2>
    <label class="field" for="project-name">项目名称</label>
    <input id="project-name" type="text" maxlength="40" value="${esc(current)}" autocomplete="off">
    <p class="muted">所有项目成员都会看到新名称。共享文件夹名称和验证码保持不变。</p>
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
    } catch (e) { err.textContent = e.message; save.disabled = cancel.disabled = false; }
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !e.isComposing) save.click(); });
  input.select();
}

// 标签太多时横向滚动，普通鼠标的滚轮也能滚
$('#tabs').addEventListener('wheel', (e) => {
  if (e.deltaX || e.shiftKey) return;
  e.preventDefault();
  $('#tabs').scrollLeft += e.deltaY;
}, { passive: false });
$('#btn-add').onclick = () => S && openAdd();

// enterProject 把网页换到另一个项目，正在看的文件先收起来。内容等下一次 refresh 拿到
function enterProject(id) {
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
  renderTabs();
  await refresh();
  const v = views.get(id);
  if (resume && pid === id && v && !cur && await openListedVideo(v.owner, v.fp) && v.frame) pendingSeek = { fp: v.fp, frame: v.frame };
  return pid === id;
}

// leaveVideo 收起正在看的文件，回到什么都没选的样子
function leaveVideo() {
  stashReply();
  closeEditor();
  cur = null;
  focused = null;
  frame = 0;
  anns = { items: [], deleted: [] };
  annVersion = null;
  videoOffline = false;
  pendingSeek = null;
  clearMedia();
  $('#player').hidden = true;
  $('#empty-hint').hidden = false;
  renderComments();
}

let pendingSeek = null; // 切回标签页时，视频加载出来后跳回离开时的那一帧
video.addEventListener('loadedmetadata', () => {
  const p = pendingSeek;
  pendingSeek = null;
  if (p && cur?.fp === p.fp && cur.kind !== 'image') seekFrame(p.frame);
});

// openAdd 是"添加项目"：输入验证码，先查一下是谁的项目，再选文件夹。新建和加入是同一个入口，有没有在线的人在用这个码就看得出来。
// 一个项目都没有时（包括第一次打开程序）它就是欢迎页，不能关掉。
function openAdd() {
  const invite = pendingInvite && { ...pendingInvite, since: Date.now() }; // 从邀请链接来的
  pendingInvite = null;
  const first = !activeProjects().length;
  openModal(first ? 'add-first' : 'add', `
    <h2>${S.me.name ? '添加项目' : '欢迎使用局域网审片'}</h2>
    ${S.me.name ? '' : `<p class="muted">视频留在各自电脑上，同事通过局域网直接看原片、写批注。</p>
    <div class="field"><label>用户名 <span class="hint">（同事看到的名字）</span></label><input type="text" id="ad-nick" maxlength="20"></div>`}
    <div class="field"><label>项目验证码 <span class="hint">（验证码相同就是同一个项目）</span></label>
      <div class="add-peer"><input type="text" id="ad-code" maxlength="80" autocomplete="off" spellcheck="false" placeholder="至少 6 位，字母、数字、汉字都行">${btn('search', '查找', 'class="primary" id="ad-find" title="看看有没有人在用这个验证码"')}</div>
      <p class="muted" id="ad-help">${invite ? '邀请链接已填好验证码。确认项目名称，选择本机共享文件夹，再点“加入”。' : '加入项目请向同事索取验证码。新建项目请自定不易猜到的验证码，创建后不能更改。'}</p></div>
    <div id="ad-found"></div>
    <div id="ad-rest" hidden>
      <div class="field"><label>共享文件夹 <span class="hint">（自动建"分享""备份""批注"三个子文件夹）</span></label>
        <p class="muted">同项目成员可浏览和备份共享目录里的文件。请为每个项目使用独立文件夹。</p>
        ${pickerHTML('ad-picker')}
        <label class="toggle ad-new" title="取消勾选就直接用选中的文件夹"><input type="checkbox" id="ad-new" checked><span>在这里新建文件夹</span></label>
        <div class="muted ad-dir" id="ad-dir"></div>
        <div id="ad-existing" hidden>
          <p>这里已有这个项目的文件夹。使用后，同项目成员可以浏览和备份其中的文件，包括你退出后放进去的文件。根目录的其他文件会移入“分享”。</p>
          <p class="su-dir" id="ad-existing-dir"></p>
          <div class="row">${btn('folder', '另选位置', 'id="ad-other"')}${btn('start', '使用原目录并共享', 'id="ad-reuse"')}</div>
        </div></div>
    </div>
    <div class="modal-actions"><span class="error" id="ad-err"></span>${first ? '' : btn('x', '取消', 'id="ad-cancel"')}${btn('start', '开始', 'class="primary" id="ad-ok" disabled')}</div>`);
  const err = $('#ad-err');
  const modal = modalId;
  let previous = '';
  let found = null; // 查到的结果；改了验证码就作废
  let busy = false;
  let picker = null;
  const nameNow = () => (found?.members?.length || found?.previousDir ? found.name : $('#ad-name')?.value.trim() || '');
  const sync = () => {
    if (modal !== modalId) return;
    previous = '';
    $('#ad-existing').hidden = true;
    const joining = !!(found?.members?.length || found?.previousDir);
    const ready = found && !found.have && !busy && (found.previousDir || picker?.path);
    $('#ad-rest').hidden = !found || !!found.have || !!found.previousDir;
    $('#ad-ok').disabled = !ready;
    setBtn($('#ad-ok'), joining ? 'start' : 'plus', joining ? '加入' : found ? '新建' : '开始');
    if (!picker?.path) $('#ad-dir').textContent = '';
    if (picker?.path) {
      const sep = picker.path.includes('\\') ? '\\' : '/';
      $('#ad-dir').textContent = `共享文件夹：${picker.path}${$('#ad-new').checked ? `${picker.path.endsWith(sep) ? '' : sep}${nameNow() || '项目名称'}` : ''}`;
    }
  };
  const find = async () => {
    const code = $('#ad-code').value;
    if (busy || !code.trim()) return;
    busy = true;
    err.textContent = '';
    const invited = invite?.code === code;
    $('#ad-found').innerHTML = `<p class="muted">${invited ? `正在找项目「${esc(invite.name)}」里在线的人…` : '正在查找…'}</p>`;
    sync();
    let again = false;
    try {
      const r = await post('/api/projects/find', { code });
      if (modal !== modalId || !err.isConnected || $('#ad-code')?.value !== code) return;
      if (invited && r.have) {
        closeModal();
        toast(`你已经在项目「${r.name}」里了`);
        switchProject(r.id);
        return;
      }
      // 刚打开程序时还没发现同事，过一会儿再找，别急着说没有
      again = invited && !r.previousDir && !r.have && !r.members?.length && !r.paused && Date.now() - invite.since < 20000;
      if (again) return;
      found = r;
      const box = $('#ad-found');
      if (r.have) {
        box.innerHTML = `<p class="ad-hit">你已经在项目「${esc(r.name)}」里了。</p>`;
      } else if (r.previousDir) {
        box.innerHTML = `<p class="ad-hit">重新加入「${esc(r.name)}」后，将继续分享并同步原文件夹。成员可浏览和备份其中的文件。</p><p class="su-dir">${esc(r.previousDir)}</p>`;
      } else if (r.members?.length) {
        box.innerHTML = `<p class="ad-hit">找到项目「<b>${esc(r.name || '还不知道名称')}</b>」，${esc(r.members.join('、'))} 在线。是你要加入的项目，就选好文件夹点"加入"。</p>`;
      } else if (invited) {
        found = null;
        box.innerHTML = r.paused
          ? `<p class="ad-miss">服务已暂停。请先恢复服务，再查找邀请的项目。</p>${btn('start', '恢复服务', 'id="ad-resume"')}`
          : `<p class="ad-miss">暂时找不到「${esc(invite.name)}」的在线成员。请确认对方已打开程序，你们连接的是同一局域网。</p>`;
        setBtn($('#ad-find'), 'retry', '重新查找');
        if (r.paused) $('#ad-resume').onclick = async () => {
          try { await post('/api/toggle', { name: 'running', on: true }); await find(); }
          catch (e) { err.textContent = e.message; }
        };
        return;
      } else {
        box.innerHTML = `<p class="ad-miss">${r.paused ? '服务已暂停，没法查找谁在用这个验证码。' : '现在没有在线的人用这个验证码。'}要加入同事的项目的话，检查一下验证码有没有输错、他的程序有没有打开，再点"查找"。</p>
          <div class="field"><label>要新建的话，给项目起个名称</label><input type="text" id="ad-name" maxlength="40" placeholder="例如 LAX43"></div>`;
        $('#ad-name').addEventListener('input', sync);
        $('#ad-name').focus();
      }
      // 默认放在上一个项目的文件夹旁边
      if (!r.have && !r.previousDir && !picker) {
        picker = mountPicker('ad-picker', parentDir(activeProjects().at(-1)?.shareDir), err);
        picker.onpick = sync;
      }
    } catch (e) {
      if (modal !== modalId) return;
      $('#ad-found').innerHTML = '';
      err.textContent = e.message;
    } finally {
      busy = false;
      if ($('#ad-ok')) sync();
      if (again) setTimeout(() => { if (err.isConnected && !found && $('#ad-code')?.value === code) find(); }, 2000);
    }
  };
  $('#ad-find').onclick = find;
  $('#ad-code').addEventListener('keydown', (e) => { if (e.key === 'Enter') find(); });
  $('#ad-code').addEventListener('input', () => { found = null; $('#ad-found').innerHTML = ''; sync(); });
  $('#ad-new').onchange = sync;
  $('#ad-cancel')?.addEventListener('click', closeModal);
  $('#ad-other').onclick = sync;
  $('#ad-reuse').onclick = () => { if (previous) submit(previous); };
  $('#ad-ok').onclick = () => submit('');
  const submit = async (reuse) => {
    if (busy || !found || (!found.previousDir && !picker?.path)) return;
    const nick = $('#ad-nick');
    if (nick && !nick.value.trim()) { err.textContent = '先填一个用户名'; nick.focus(); return; }
    if (!nameNow()) { err.textContent = '给项目起个名称'; $('#ad-name')?.focus(); return; }
    const newFolder = !reuse && !found.previousDir && $('#ad-new').checked;
    if (!reuse && !found.previousDir && !newFolder && !checkFolder(picker)) return;
    const body = { code: $('#ad-code').value, name: nameNow(), dir: reuse || found.previousDir || picker.path,
      newFolder, join: !!(found.previousDir || found.members?.length) };
    busy = true;
    err.textContent = '';
    sync();
    try {
      if (nick) await post('/api/setup', { nickname: nick.value });
      if (modal !== modalId) return;
      const r = await post('/api/projects', body);
      if (modal !== modalId) { await refresh(); return; }
      closeModal();
      if (!await switchProject(r.id)) await refresh();
      if (r.note) alert(r.note);
      toast(`已添加项目「${S.project?.name || ''}」`);
      if (S.project?.id === r.id) startTour(body.join);
    } catch (e) {
      busy = false;
      if (modal !== modalId) return;
      sync();
      if (e.status === 412) {
        if (body.code !== $('#ad-code').value || body.name !== nameNow() || body.dir !== picker?.path || !$('#ad-new').checked) return;
        previous = e.message;
        $('#ad-existing-dir').textContent = previous;
        $('#ad-existing').hidden = false;
        $('#ad-ok').disabled = true;
        $('#ad-other').focus();
        return;
      }
      if (e.status === 409) await find();
      err.textContent = e.message;
    }
  };
  sync();
  (S.me.name ? $('#ad-code') : $('#ad-nick')).focus();
  if (invite) {
    $('#ad-code').value = invite.code;
    find();
  }
}

// 退出项目只清理本机记录，保留共享文件夹。
async function removeProject(id) {
  const p = S.projects.find((x) => x.id === id);
  if (!p) return;
  const typing = hasProjectDrafts(id);
  const ok = await askConfirm('退出项目', `要退出「${p.name}」吗？\n\n退出后，看不到这个项目里同事分享的内容和批注，也不再分享你的。未完成的备份会取消，成员列表和已读记录会清除。${typing ? '本项目还未发布的批注和回复草稿会丢失。' : ''}\n\n你电脑上的文件夹不删，里面的视频、批注、备份都留着：\n${p.shareDir}\n\n以后用同一个验证码、选同一个文件夹，能加回来。`, '退出', 'x');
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
    alert(e.message);
  }
}
