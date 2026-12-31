'use strict';

// ---------- 分享链接 ----------
// 链接用这台电脑的局域网地址，同事点开后由这台电脑的引导页转到他自己电脑上的程序，
// 直接跳到这个文件的这个版本，或者打开加入项目的窗口；他还没装程序的话，引导页上能下载。

async function shareVideo() {
  if (!cur) return;
  // n 是项目名称：对方在几个项目里都有这个文件时分得清，还没加入时告诉他是哪个项目（加入码不写在链接里）。k 只给引导页用，标题写"分享了一张图片""一段音频"
  const what = versionedName(cur);
  await copyLink({ v: cur.fp, o: cur.owner, n: S.project.name, p: S.project.linkRef, ...(cur.kind === 'video' ? {} : { k: cur.kind }) },
    `${S.me.name} 分享了${noun()}「${what}」（项目「${S.project.name}」）：`,
    '（在同一个局域网里的电脑上打开，用“资产与审片”看；还没装的话，打开链接按提示下载）',
    (at) => `文件链接已复制（地址 ${at}）。仅供项目成员打开，新成员请先发邀请链接。`);
}

// shareProject 复制邀请链接：对方点开就填好加入码，确认后加入。加入码写在 # 后面，打开链接时不会发到网络上，
// 但拿到链接的人都能加入，所以提醒一句
async function shareProject(id) {
  const p = S.project?.id === id ? S.project : activeProjects().find((item) => item.id === id);
  if (!p?.code) { tell('未找到这个项目的加入码，请刷新后重试。'); return; }
  const note = '链接里带着加入码，拿到的人都能加入，只发给要加入的人';
  await copyLink({ c: p.code, n: p.name }, `${S.me.name} 邀请你加入项目「${p.name}」：`,
    '（在同一个局域网里的电脑上打开，确认后就能加入；还没装“资产与审片”的话，打开链接按提示下载）',
    (at) => `邀请链接已复制（地址 ${at}）。${note}`, note);
}

// copyLink 拼好链接，连同前后的说明一起复制。电脑有好几个局域网地址时（多张网卡），程序把同事最可能打得开的排在最前面。
// 万一不对，文字里另外带一个，也告诉用户用的是哪个，好知道往哪查
async function copyLink(params, before, after, done, note = '') {
  const [addr, spare] = S.addrs || [];
  if (!addr) {
    tell('这台电脑没连上局域网，同事打不开你的链接。先连上网络再试。');
    return;
  }
  const link = (ip) => `http://${ip}:${S.port}/#${new URLSearchParams(params)}`;
  const text = `${before}\n${link(addr)}\n${spare ? `打不开的话换这个：${link(spare)}\n` : ''}${after}`;
  try {
    await navigator.clipboard.writeText(text);
    toast(done(addr), note ? 6000 : 4000);
  } catch { // 浏览器不让写剪贴板，显示出来让用户自己复制
    openModal('share', `<h2>复制链接</h2><textarea class="share-text" readonly>${esc(text)}</textarea>
      <p class="muted">按 ${S.os === 'darwin' ? '⌘' : 'Ctrl'}+C 复制。用的是这台电脑的地址 ${esc(addr)}。${note ? `${note}。` : ''}</p>
      <div class="modal-actions">${btn('x', '关闭', 'class="primary" id="sh-ok"')}</div>`);
    $('.share-text').select();
    $('#sh-ok').onclick = closeModal;
  }
}

let pendingLink = null; // 打开的文件链接要跳到哪个文件：{ fp, owner, project, ref, since }
let pendingInvite = null; // 打开的邀请链接：{ code, name, addr, from }，见 openInvite

function parseLink() {
  const inbox = location.hash.match(/^#inbox(?:=(.+))?$/); // 托盘菜单里的"N 条新提醒"、系统通知，见 notify_push.go 的 noteLink
  if (inbox) {
    pendingInbox = inbox[1] || 'list';
    history.replaceState(null, '', location.pathname);
    return;
  }
  const gone = location.hash.match(/^#gone=(\w+)$/); // 系统通知：有备份可以清理了
  if (gone) {
    pendingGone = { project: gone[1], since: Date.now() };
    history.replaceState(null, '', location.pathname);
    return;
  }
  const p = new URLSearchParams(location.hash.slice(1));
  const get = (key, max) => (p.get(key) || '').slice(0, max);
  if (p.get('c')) {
    pendingInvite = { code: get('c', 80), name: get('n', 40), addr: get('h', 40), from: get('u', 20) };
  } else if (p.get('v')) {
    pendingLink = { fp: p.get('v'), owner: get('o', 100), project: get('n', 40), ref: get('p', 100), since: 0 };
  } else {
    return;
  }
  history.replaceState(null, '', location.pathname);
}

// projectOfLink 找链接里说的是哪个项目，没加入就是空的。项目改过名也认得，靠的是 ref；每个项目自己的状态里才有，问过的记着
const linkRefs = new Map(); // 项目 -> 它的 ref
async function projectOfLink(ref) {
  for (const { id } of S.projects) {
    if (linkRefs.has(id)) continue;
    const { project } = await api(`/api/state?brief=1&p=${id}`);
    if (project?.id === id) linkRefs.set(id, project.linkRef);
  }
  return S.projects.find((p) => linkRefs.get(p.id) === ref)?.id || '';
}

// tryOpenLink 打开文件链接里的那个文件。刚打开程序时同事可能还没发现、列表还没取到，自己的文件也可能还没查完，
// 所以先换到那个项目等着，左边看得到进行到哪一步；确实没有了才说，并且说清楚为什么
async function tryOpenLink() {
  const L = pendingLink;
  if (!L || L.busy || !S?.project || covered()) return;
  if (L.at && (cur || pid !== L.at)) { pendingLink = null; return; } // 等的时候他自己去看别的了
  L.busy = true;
  try {
    const { project } = await api(`/api/find?${new URLSearchParams({ v: L.fp, o: L.owner, n: L.project, p: L.ref })}`);
    if (pendingLink !== L) return;
    if (project) {
      pendingLink = null;
      if (!await switchProject(project, false)) return;
      if (cur?.fp === L.fp && cur.owner === L.owner) return;
      if (!await openListedVideo(L.owner, L.fp) && pid === project && !cur) toast('暂时打不开分享的文件，请再点一次链接');
      return;
    }
    const at = await projectOfLink(L.ref);
    if (pendingLink !== L) return;
    if (!at) {
      pendingLink = null;
      tell(`这个文件在项目${L.project ? `「${L.project}」` : ''}里，你还没有加入。请分享的同事发一个邀请链接给你，点开就能加入。`);
      return;
    }
    if (!L.at) {
      if (!await switchProject(at, false)) return;
      if (cur) leaveVideo();
      L.at = at;
      L.since = Date.now();
    }
    const why = linkWhy(L);
    if (!why.wait && Date.now() - L.since > 20000) {
      pendingLink = null;
      tell(why.text);
    } else {
      toast(why.wait || '正在查找分享的文件…', 4000);
    }
  } catch { /* 下次轮询再试 */ } finally {
    L.busy = false;
  }
}

// linkWhy 说明分享的文件为什么还打不开：wait 是还在准备，接着等就行；text 是等不到了，要告诉他的话
function linkWhy({ owner }) {
  if (owner === S.me.id) {
    if (S.shareError) return { text: '这是你自己分享的文件，但共享文件夹现在打不开。先按页面顶部的提示处理，再点一次链接。' };
    if (S.project?.opening || S.project?.scan) return { wait: '正在检查你的文件，查到了就自动打开' };
    return { text: '这个文件已经不在你的共享文件夹里了，可能被替换、移走或删掉了。' };
  }
  const p = S.peers.find((x) => x.id === owner);
  const who = personName(owner, p?.name) || '分享的人';
  if (!p?.online) return { text: `${who} 现在不在线，打不开他分享的文件。等他打开程序，再点一次链接。` };
  if (p.scanning || !p.videos) return { wait: `${who} 的文件还在准备，好了就自动打开` };
  return { text: `这个文件已经不在 ${who} 的电脑上了，可能被替换、移走或删掉了。请他重新分享一次。` };
}

window.addEventListener('hashchange', () => { parseLink(); tryOpenLink(); openInvite(); });

let toastTimer = null;
function toast(msg, ms = 2500) {
  const t = $('#toast');
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, ms);
}

$('#btn-share-retry').onclick = async () => {
  const btn = $('#btn-share-retry');
  btn.disabled = true;
  try {
    await post(inP('/rescan'));
    toast('共享文件夹已恢复');
  } catch (e) {
    toast('还是打不开，请按上面的说明操作后再试');
  } finally {
    btn.disabled = false;
    lastListKey = '';
    await refresh();
  }
};
$('#btn-share-change').onclick = () => openSetup(true);
