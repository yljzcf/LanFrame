'use strict';

// ---------- 提醒 ----------
// 我分享的文件收到的批注、@ 我的、回复我的。程序从批注记录算出来，已读状态记在本机。
// 侧栏顶部"提醒"上是这个项目的未读数，别的项目的在标签页上；网页开着时新来的弹浏览器通知（网页在前台时只在页面上提示）。

// 每个项目各记各的：key 是上次看到的概况，变了才再取列表；known 是已经见过的提醒，只给之后新来的弹通知，打开网页时已有的不弹
const inboxes = new Map();
const inboxItems = () => inboxes.get(pid)?.items || [];
let pendingFocus = null;    // 从提醒打开视频后，批注加载完要跳到哪一条
let pendingInbox = false;   // 从托盘的"N 条新提醒"打开网页，设置好后打开提醒窗口

const kindText = (it) => (it.kind === 'mention' ? (it.isReply ? '在回复里 @了你' : '@了你')
  : it.kind === 'reply' ? '回复了你' : it.isReply ? `在你的${NOUN[kindOf(it.video.name)]}里回复了` : `批注了你的${NOUN[kindOf(it.video.name)]}`);

// inboxVideoName 是提醒里的视频名称：优先用现在列表里的（带版本号），找不到用批注里记的文件名
function inboxVideoName(it) {
  const lists = [S.mine || [], ...(S.peers || []).map((p) => p.videos || [])];
  for (const l of lists) {
    const v = l.find((x) => x.fp === it.video.fp);
    if (v) return versionedName(v);
  }
  return it.video.name.replace(/\.[^.]+$/, '');
}

// inboxWhere 是提醒里的"哪个文件、什么时间"：图片没有时间
function inboxWhere(it) {
  const t = tc(it.frame, kindOf(it.video.name), it.video.fps > 0 ? it.video.fps : 25);
  return `${inboxVideoName(it)}${t ? ` · ${t}` : ''}`;
}

async function checkInbox() {
  const here = S.projects.find((p) => p.id === pid) || {};
  const badge = $('#btn-inbox .badge');
  badge.hidden = !here.unread;
  badge.textContent = here.unread > 99 ? '99+' : here.unread;
  $('#btn-inbox').title = here.unread ? `${here.unread} 条新提醒：我分享的文件收到的批注、@ 我的、回复我的` : '我分享的文件收到的批注、@ 我的、回复我的';
  await Promise.all(activeProjects().map(loadInbox));
  if (pendingInbox && !modalKind) {
    pendingInbox = false;
    // 从托盘来的：这个项目没有新提醒的话，换到有新提醒的那个
    const to = here.unread ? pid : activeProjects().find((p) => p.unread)?.id || pid;
    if (await switchProject(to)) openInbox();
  }
}

// loadInbox 看一个项目有没有新提醒，有的话取列表、弹通知
async function loadInbox(p) {
  const key = `${p.newest}|${p.unread}|${p.inboxVersion}`;
  const ib = inboxes.get(p.id) || { key: '', items: [], known: null };
  if (key === ib.key) return;
  ib.key = key;
  inboxes.set(p.id, ib);
  let items;
  try { items = (await api(`/api/p/${p.id}/inbox`)).items || []; } catch { if (ib.key === key) ib.key = ''; return; }
  if (inboxes.get(p.id) !== ib || ib.key !== key) return;
  ib.items = items;
  if (ib.known === null) {
    ib.known = new Set(ib.items.map((it) => it.id));
  } else {
    const fresh = ib.items.filter((it) => !ib.known.has(it.id));
    fresh.forEach((it) => ib.known.add(it.id));
    fresh.slice(0, 3).reverse().forEach((it) => announce(it, p)); // 一下子来很多时只弹最新的几条
  }
  if (p.id !== pid) return;
  if (modalKind === 'inbox') renderInboxList();
  renderVideos();
  // 正在看的视频来了新批注：批注和提醒是分开取的，批注先到的话，要等提醒到了再记成看过
  if (annVersion !== null) readCurrentVideo();
}

// announce 告诉用户来了新提醒：网页在后台时弹浏览器通知（点通知跳过去），在前台时页面上提示一下
function announce(it, p) {
  const elsewhere = p.id !== pid;
  const who = elsewhere ? it.authorName : personName(it.author, it.authorName);
  const title = `${elsewhere ? `[${p.name}] ` : ''}${who} ${kindText(it)}`;
  if (!document.hidden && document.hasFocus()) {
    if (elsewhere || !cur || cur.fp !== it.video.fp) toast(`${title}：${it.text}`);
    return;
  }
  if (!('Notification' in window) || Notification.permission !== 'granted') return;
  // tag 用记录 ID：开着几个标签页也只弹一次
  const n = new Notification(title, { body: `${it.text}\n${inboxWhere(it)}`, tag: it.id, icon: '/favicon.png' });
  n.onclick = () => { window.focus(); n.close(); openInboxItem(it, p.id); };
}

function openInbox() {
  openModal('inbox', `<h2>提醒</h2>
    <div class="row"><span class="muted">我分享的文件收到的批注、@ 我的、回复我的</span><span class="spacer"></span><span id="ib-actions" class="row"></span></div>
    <div id="inbox-list" class="inbox-list"></div>
    <div class="hint">只显示最近 100 条。“全部标为已读”会处理本项目的所有提醒。</div>
    <div class="modal-actions"><span class="error" id="ib-err"></span>${btn('x', '关闭', 'id="ib-close"')}</div>`);
  $('#ib-close').onclick = closeModal;
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-ib]')?.dataset.ib;
    const item = e.target.closest('.inbox-item');
    try {
      if (act === 'all') {
        await post(inP('/inbox/read'), { all: true });
        await refresh();
      } else if (act === 'notify') {
        await Notification.requestPermission();
        renderInboxList();
      } else if (item) {
        const it = inboxItems().find((x) => x.id === item.dataset.id);
        if (it) openInboxItem(it);
      }
    } catch (err) {
      $('#ib-err').textContent = err.message;
    }
  };
  renderInboxList();
}

function renderInboxList() {
  const box = $('#inbox-list');
  if (!box) return;
  const unread = S.projects.find((p) => p.id === pid)?.unread || 0;
  const canAsk = 'Notification' in window && Notification.permission === 'default';
  const actions = (canAsk ? btn('bell', '通知', 'data-ib="notify" title="开启桌面通知：网页开着、在后台时，新提醒弹出系统通知"') : '')
    + btn('check-all', '全部标为已读', `data-ib="all" title="全部标为已读" ${unread ? '' : 'disabled'}`);
  if ($('#ib-actions').innerHTML !== actions) $('#ib-actions').innerHTML = actions;
  const html = inboxItems().map((it) => `<div class="inbox-item ${it.read ? '' : 'unread'}" data-id="${esc(it.id)}">
      <div class="ib-head"><b>${esc(personName(it.author, it.authorName))}</b><span>${kindText(it)}</span><span class="muted" title="${fmtTime(it.time)}">${fmtAgo(it.time)}</span></div>
      <div class="ib-text">${esc(it.text)}</div>
      <div class="muted ib-where">${esc(inboxWhere(it))}</div>
    </div>`).join('') || '<div class="muted pad">还没有提醒。同事批注你分享的文件、@ 你、回复你时会出现在这里。</div>';
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

// openInboxItem 打开提醒对应的视频，批注加载完后跳到那一条（applyPendingFocus）
async function openInboxItem(it, project = pid) {
  if (!await switchProject(project, false)) return;
  post(inP('/inbox/read'), { ids: [it.id] }).then(refresh).catch(() => {});
  if (modalKind === 'inbox') closeModal();
  const v = it.video;
  pendingFocus = { fp: v.fp, root: it.root, id: it.ann };
  if (cur && cur.fp === v.fp) {
    applyPendingFocus();
    return;
  }
  // 原主人的列表里有就打开他的；没有的话找任何有这个视频的人（比如存着备份的同事）
  const owners = [{ id: S.me.id, videos: S.mine || [] }, ...(S.peers || []).map((p) => ({ id: p.id, videos: p.videos || [] }))];
  const hit = owners.find((o) => o.id === v.owner && o.videos.some((x) => x.fp === v.fp))
    || owners.find((o) => o.videos.some((x) => x.fp === v.fp));
  if (!selectVideo(hit?.id || v.owner, v.fp, v)) pendingFocus = null;
}

function applyPendingFocus() {
  const p = pendingFocus;
  if (!p || !cur || cur.fp !== p.fp || annVersion === null) return;
  pendingFocus = null;
  const root = anns.items.find((a) => a.id === p.root);
  if (!root) {
    toast('这条批注已经被作者删除了');
    return;
  }
  expanded.add(root.id);
  focusAnn(root.id);
  renderComments();
  const card = $(`.card[data-id="${root.id}"]`);
  const target = (p.id !== p.root && card?.querySelector(`.reply[data-id="${p.id}"]`)) || card;
  if (!target) return;
  target.scrollIntoView({ block: 'center', behavior: 'smooth' });
  target.classList.remove('flash');
  void target.offsetWidth; // 重新触发动画
  target.classList.add('flash');
}

// readCurrentVideo 打开了一个视频、批注也加载出来了，这个视频的提醒就算看过（网页在后台时不算）
function readCurrentVideo() {
  if (!cur || document.hidden || !inboxItems().some((it) => !it.read && it.video.fp === cur.fp)) return;
  const fp = cur.fp;
  inboxItems().forEach((it) => { if (it.video.fp === fp) it.read = true; });
  renderVideos();
  post(inP('/inbox/read'), { fp }).then(refresh).catch(() => {});
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) readCurrentVideo(); });

$('#btn-inbox').onclick = () => S?.project && openInbox();
