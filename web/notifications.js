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

// 和系统通知共用服务端生成的说明。
const kindText = (it) => it.label || '发来了新提醒';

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
  let it = inboxes.get(project)?.items.find((x) => x.id === id);
  if (!it && id && activeProjects().some((p) => p.id === project)) {
    const start = modalId, here = pid;
    try {
      const result = await api(inP(`/inbox?id=${encodeURIComponent(id)}`, project));
      it = result.items?.find((x) => x.id === id);
    } catch { /* 取不到时仍可打开列表 */ }
    if (start !== modalId || here !== pid || covered() || pendingInbox) return;
  }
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
  let page;
  try { page = await api(inP('/inbox', p.id)); } catch { if (ib.key === key) ib.key = ''; return []; }
  if (inboxes.get(p.id) !== ib || ib.key !== key) return [];
  const items = page.items || [];
  ib.items = items;
  ib.total = page.total ?? items.length;
  const previous = ib.version;
  ib.version = page.version ?? p.inboxVersion;
  ib.unread = page.unread ?? p.unread;
  const fresh = ib.known && previous !== ib.version ? items.filter((it) => !it.read && !ib.known.has(it.id)) : [];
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
    return ['系统通知未开启。关闭网页后，请重新打开“提醒”查看新消息。', btn('settings', '设置', 'data-ib="settings" title="打开系统设置里的通知，允许“局域网审片”"')];
  }
  if (S.notify === 'unknown') return ['系统可能会询问是否接收通知。想在程序运行、网页关闭时收到提醒，请点“允许”。', ''];
  const web = 'Notification' in window ? Notification.permission : 'granted';
  if (web === 'default') return ['开启通知后，网页在后台时，新提醒会弹出来。', btn('bell', '通知', 'data-ib="notify" title="让浏览器弹出新提醒"')];
  return [web === 'denied' ? '浏览器关掉了这个网页的通知。点地址栏左边的图标，把“通知”改成允许。' : '', ''];
}

function notificationGuide() {
  if (S.notify === 'ok') return '程序运行期间，关掉网页也能收到系统通知。点通知可打开对应的批注或提醒列表。';
  if (window.Notification?.permission === 'granted') return '请保持网页打开，切到后台也能收到浏览器通知。';
  return '随时可点“提醒”查看本项目的批注、回复和提及。' + notifyHint()[0];
}

async function moreInbox() {
  const ib = inboxes.get(pid);
  if (!ib || ib.loading || ib.items.length >= ib.total) return;
  const start = modalId, key = ib.key, project = pid;
  ib.loading = true;
  try {
    const page = await api(inP(`/inbox?offset=${ib.items.length}`));
    if (pid !== project || start !== modalId || ib.key !== key || inboxes.get(pid) !== ib) return;
    if (ib.version !== page.version || ib.total !== page.total || ib.unread !== page.unread) { ib.key = ''; await refresh(); return; }
    const first = ib.items.length;
    for (const it of page.items || []) {
      ib.items.push(it);
      ib.known.add(it.id);
    }
    renderInboxList();
    $('#inbox-list').children?.[first]?.focus();
  } finally { ib.loading = false; }
}

function openInbox() {
  openModal('inbox', `<h2>提醒</h2>
    <div class="row"><span class="muted">我分享的文件收到的批注、@ 我的、回复我的</span><span class="spacer"></span><span id="ib-actions" class="row"></span></div>
    <div id="ib-notify" class="row" hidden></div>
    <div id="inbox-list" class="inbox-list"></div>
    <div class="modal-actions"><span class="row" id="ib-pages"></span><span class="error" id="ib-err"></span>${btn('x', '关闭', 'id="ib-close"')}</div>`);
  $('#ib-close').onclick = closeModal;
  const errEl = $('#ib-err');
  $('#modal-box').onclick = async (e) => {
    const act = e.target.closest('[data-ib]')?.dataset.ib;
    const item = e.target.closest('.inbox-item');
    try {
      if (act === 'all') {
        await post(inP('/inbox/read'), { all: true });
        await refresh();
      } else if (act === 'more') {
        await moreInbox();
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
  put($('#ib-actions'), unread ? `<span class="hint">将本项目全部 ${unread} 条未读提醒标为已读，含未列出的提醒</span>${btn('check-all', '已读', 'data-ib="all" title="本项目全部标为已读"')}` : '<span class="hint">已全部读完</span>');
  const count = inboxItems().length, total = inboxes.get(pid)?.total || count;
  put($('#ib-pages'), count < total ? `<span class="hint">未读优先，已显示 ${count} / ${total} 条</span>${btn('more', '更多', 'data-ib="more" title="加载下一页提醒"')}` : '');
  const [why, button] = notifyHint();
  $('#ib-notify').hidden = !why;
  put($('#ib-notify'), why && `<span>${why}</span><span class="spacer"></span>${button}`);
  const html = inboxItems().map((it) => `<button type="button" class="inbox-item ${it.read ? '' : 'unread'}" data-id="${esc(it.id)}">
      <span class="ib-head"><b>${esc(personName(it.author, it.authorName))}</b><span>${esc(kindText(it))}</span><span class="muted" title="${fmtTime(it.time)}">${fmtAgo(it.time)}</span></span>
      <span class="ib-text">${esc(it.text)}</span>
      <span class="muted ib-where">${esc(inboxWhere(it))}</span>
    </button>`).join('') || '<div class="muted pad">还没有提醒。同事批注你分享的文件、@ 你、回复你时会出现在这里。</div>';
  put(box, html);
}

// openInboxItem 打开提醒对应的视频，批注加载完后跳到那一条（applyPendingFocus）
async function openInboxItem(it, project = pid) {
  if (!await switchProject(project, false)) return;
  // 先定位，实际显示后再记已读。通知可能来自尚未加载的分页。
  const ib = inboxes.get(project);
  if (ib && !ib.items.some((x) => x.id === it.id)) ib.focus = it;
  if (modalKind === 'inbox') closeModal();
  const v = it.video;
  pendingFocus = { fp: v.fp, root: it.root, id: it.ann };
  if (cur && cur.fp === v.fp) {
    applyPendingFocus();
    readCurrentVideo();
    return;
  }
  // 原主人的列表里有就打开他的；没有的话找任何有这个视频的人（比如存着备份的同事）
  const pending = pendingFocus;
  if (!await openListedVideo(v.owner, v.fp, v) && pendingFocus === pending) pendingFocus = null;
}

function applyPendingFocus() {
  const p = pendingFocus;
  if (!p || !cur || cur.fp !== p.fp || annVersion === null || renderLate || (S.annVersion != null && S.annVersion !== annVersion)) return;
  pendingFocus = null;
  const root = anns.items.find((a) => a.id === p.root);
  if (!root && !anns.items.some((a) => a.id === p.id)) {
    toast('这条批注已经被作者删除了');
    return;
  }
  expanded.add(p.root);
  if (root) focusAnn(root.id);
  renderComments();
  const card = $(root ? `.card[data-id="${p.root}"]` : `.card[data-orphan="${p.root}"]`);
  const target = (p.id !== p.root && card?.querySelector(`.reply[data-id="${p.id}"]`)) || card;
  if (!target) return;
  target.scrollIntoView({ block: 'center', behavior: 'smooth' });
  target.classList.remove('flash');
  void target.offsetWidth; // 重新触发动画
  target.classList.add('flash');
}

// 只提交当前页面已呈现的批注 ID。新到的提醒、还未刷新的修改和被窗口遮住的内容留到下次检查。
async function readCurrentVideo() {
  const ib = inboxes.get(pid);
  if (!cur || !ib || ib.reading || !present() || covered() || tour || !$('#help').hidden || renderLate || annVersion === null) return;
  if ((S.annVersion != null && S.annVersion !== annVersion) || (ib.version != null && ib.version !== annVersion)) return;
  const file = cur, project = pid;
  const list = ib.focus ? [...ib.items, ib.focus] : ib.items;
  const candidates = list.filter((it) => !it.read && it.video.fp === file.fp);
  if (!candidates.length) return;
  const shown = new Set(anns.items.map((a) => a.id));
  const unread = candidates.filter((it) => shown.has(it.ann));
  if (!unread.length) return;
  ib.reading = true;
  try {
    await post(inP('/inbox/read', project), { ids: unread.map((it) => it.id) });
    for (const it of unread) it.read = true;
    if (ib.focus?.read) ib.focus = null;
    if (pid === project && cur === file) {
      unread.forEach((it) => newAnns.add(it.ann));
      renderVideos();
      renderComments();
    }
    ib.readFailed = false;
    refresh();
  } catch {
    if (!ib.readFailed && pid === project) toast('已读状态没能保存，会自动重试。');
    ib.readFailed = true;
  } finally { ib.reading = false; }
}

$('#btn-inbox').onclick = () => S?.project && openInbox();
