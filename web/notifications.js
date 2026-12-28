'use strict';

// ---------- 提醒 ----------
// 我分享的文件收到的批注、@ 我的、回复我的。程序从批注记录算出来，已读状态记在本机。
// 侧栏顶部"提醒"上是这个项目的未读数，别的项目的在标签页上。新来的，有人正用着网页时在页面下方提示一句，
// 不然由程序弹系统通知（见 notify_push.go）；程序弹不了的，由浏览器来弹。

// 每个项目各记各的：key 是上次看到的概况，变了才再取列表；known 是已经见过的提醒，只提示之后新来的，打开网页时已有的不提示
const inboxes = new Map();
const inboxItems = () => inboxes.get(pid)?.items || [];
let pendingFocus = null;    // 从提醒打开视频后，批注加载完要跳到哪一条
let pendingInbox = '';      // 从托盘的"N 条新提醒"、系统通知打开网页：list 是打开提醒窗口，“项目/提醒”是直接跳到那一条
const newAnns = new Set();  // 正在看的文件里刚算成看过的批注和回复，卡片上写着“新”。换文件时清掉
const newTag = (id) => (newAnns.has(id) ? '<span class="tag new">新</span>' : '');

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
  announce((await Promise.all(activeProjects().map(loadInbox))).flat());
  readCurrentVideo();
  if (!pendingInbox || covered()) return;
  const [project, id] = pendingInbox.split('/');
  pendingInbox = '';
  const it = inboxes.get(project)?.items.find((x) => x.id === id);
  if (it) { openInboxItem(it, project); return; }
  // 从托盘来的，或者那一条已经删了、太早了没列出来：打开提醒窗口。这个项目没有新提醒的话，换到有新提醒的那个
  const to = id && activeProjects().some((p) => p.id === project) ? project
    : here.unread ? pid : activeProjects().find((p) => p.unread)?.id || pid;
  if (await switchProject(to)) openInbox();
}

// loadInbox 看一个项目有没有新提醒，有的话取列表，返回新来的
async function loadInbox(p) {
  const key = `${p.newest}|${p.unread}|${p.inboxVersion}`;
  const ib = inboxes.get(p.id) || { key: '', items: [], known: null };
  if (key === ib.key) return [];
  ib.key = key;
  inboxes.set(p.id, ib);
  let items;
  try { items = (await api(`/api/p/${p.id}/inbox`)).items || []; } catch { if (ib.key === key) ib.key = ''; return []; }
  if (inboxes.get(p.id) !== ib || ib.key !== key) return [];
  ib.items = items;
  const fresh = ib.known ? items.filter((it) => !ib.known.has(it.id)) : [];
  ib.known ||= new Set();
  items.forEach((it) => ib.known.add(it.id));
  if (p.id === pid) {
    if (modalKind === 'inbox') renderInboxList();
    renderVideos();
  }
  return fresh.map((it) => ({ it, p }));
}

// announce 说一声来了新提醒。页面下方一次只放得下一句，一起来的几条合成一句
function announce(fresh) {
  if (!fresh.length) return;
  fresh.sort((a, b) => b.it.time - a.it.time);
  const title = ({ it, p }) => {
    const elsewhere = p.id !== pid;
    return `${elsewhere ? `[${p.name}] ` : ''}${elsewhere ? it.authorName : personName(it.author, it.authorName)} ${kindText(it)}`;
  };
  if (S.watched) {
    toast(`${fresh.length > 1 ? `${fresh.length} 条新提醒，最新的是 ` : ''}${title(fresh[0])}：${fresh[0].it.text}`, 5000);
    return;
  }
  if (S.notify === 'ok' || !('Notification' in window) || Notification.permission !== 'granted') return;
  for (const x of fresh.slice(0, 3).reverse()) {
    // tag 用记录 ID：开着几个标签页也只弹一次
    const n = new Notification(title(x), { body: `${x.it.text}\n${inboxWhere(x.it)}`, tag: x.it.id, icon: '/favicon.png' });
    n.onclick = () => { window.focus(); n.close(); openInboxItem(x.it, x.p.id); };
  }
}

// notifyHint 说明现在弹不了通知的原因和怎么开：[说明, 按钮]，能弹的时候是空的
function notifyHint() {
  if (S.notify === 'ok') return ['', ''];
  if (S.notify === 'denied') {
    return ['系统没有允许“局域网审片”发通知，网页关着时看不到新提醒。', btn('settings', '设置', 'data-ib="settings" title="打开系统设置里的通知，允许“局域网审片”"')];
  }
  if (S.notify === 'unknown') return ['系统会问要不要让“局域网审片”发通知，请点“允许”。点了以后，网页关着也能看到新提醒。', ''];
  const web = 'Notification' in window ? Notification.permission : 'granted';
  if (web === 'default') return ['开启通知后，网页在后台时，新提醒会弹出来。', btn('bell', '通知', 'data-ib="notify" title="让浏览器弹出新提醒"')];
  return [web === 'denied' ? '浏览器关掉了这个网页的通知。点地址栏左边的图标，把“通知”改成允许。' : '', ''];
}

function openInbox() {
  openModal('inbox', `<h2>提醒</h2>
    <div class="row"><span class="muted">我分享的文件收到的批注、@ 我的、回复我的</span><span class="spacer"></span><span id="ib-actions" class="row"></span></div>
    <div id="ib-notify" class="row" hidden></div>
    <div id="inbox-list" class="inbox-list"></div>
    <div class="hint">只显示最近 100 条。点“已读”，这个项目的提醒全部标为已读，没列出来的也算。</div>
    <div class="modal-actions"><span class="error" id="ib-err"></span>${btn('x', '关闭', 'id="ib-close"')}</div>`);
  $('#ib-close').onclick = closeModal;
  const errEl = $('#ib-err');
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
      } else if (act === 'settings') {
        await post('/api/perms/open', { id: 'notify' });
      } else if (item) {
        const it = inboxItems().find((x) => x.id === item.dataset.id);
        if (it) openInboxItem(it);
      }
    } catch (err) {
      showError(errEl, err);
    }
  };
  renderInboxList();
}

function renderInboxList() {
  const box = $('#inbox-list');
  if (!box) return;
  const unread = S.projects.find((p) => p.id === pid)?.unread || 0;
  const put = (el, html) => { if (el.dataset.html !== html) { el.innerHTML = html; el.dataset.html = html; } };
  put($('#ib-actions'), btn('check-all', '已读', `data-ib="all" title="把这个项目的提醒全部标为已读" ${unread ? '' : 'disabled'}`));
  const [why, button] = notifyHint();
  $('#ib-notify').hidden = !why;
  put($('#ib-notify'), why && `<span>${why}</span><span class="spacer"></span>${button}`);
  const html = inboxItems().map((it) => `<div class="inbox-item ${it.read ? '' : 'unread'}" data-id="${esc(it.id)}">
      <div class="ib-head"><b>${esc(personName(it.author, it.authorName))}</b><span>${kindText(it)}</span><span class="muted" title="${fmtTime(it.time)}">${fmtAgo(it.time)}</span></div>
      <div class="ib-text">${esc(it.text)}</div>
      <div class="muted ib-where">${esc(inboxWhere(it))}</div>
    </div>`).join('') || '<div class="muted pad">还没有提醒。同事批注你分享的文件、@ 你、回复你时会出现在这里。</div>';
  put(box, html);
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
  const pending = pendingFocus;
  if (!await openListedVideo(v.owner, v.fp, v) && pendingFocus === pending) pendingFocus = null;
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

// readCurrentVideo 打开了一个视频、批注也加载出来了，这个视频的提醒就算看过，那几条批注上写着“新”。
// 人不在时来的先留着，每次轮询再看一眼，等他回来才算
function readCurrentVideo() {
  if (!cur || annVersion === null || !present()) return;
  const { fp } = cur;
  const unread = inboxItems().filter((it) => !it.read && it.video.fp === fp);
  if (!unread.length) return;
  unread.forEach((it) => { it.read = true; newAnns.add(it.ann); });
  renderVideos();
  renderComments();
  post(inP('/inbox/read'), { fp }).then(refresh).catch(() => {});
}

$('#btn-inbox').onclick = () => S?.project && openInbox();
