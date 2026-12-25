'use strict';

// ---------- 分享视频链接 ----------
// 链接用这台电脑的局域网地址，同事点开后由这台电脑的引导页转到他自己电脑上的程序，
// 直接跳到这个视频的这个版本；他还没装程序的话，引导页上能下载。

async function shareVideo() {
  if (!cur) return;
  const addr = (S.addrs || [])[0];
  if (!addr) {
    alert('这台电脑没连上局域网，同事打不开分享链接。');
    return;
  }
  // n 是项目名称：对方在几个项目里都有这个文件时分得清，还没加入时告诉他是哪个项目（验证码不写在链接里）。k 只给引导页用，标题写"分享了一张图片""一段音频"
  const link = `http://${addr}:${S.port}/#${new URLSearchParams({ v: cur.fp, o: cur.owner, n: S.project.name, p: S.project.linkRef, ...(cur.kind === 'video' ? {} : { k: cur.kind }) })}`;
  const what = versionedName(cur);
  await copyShare(`${S.me.name} 分享了${noun()}「${what}」（项目「${S.project.name}」）：\n${link}\n（在同一个局域网里的电脑上打开，用局域网审片程序看；还没装的话，打开链接按提示下载）`,
    '链接已复制，可以直接粘贴到飞书、微信');
}

// copyShare 复制一段要发给同事的文字。浏览器不让写剪贴板时，显示出来让用户自己复制
async function copyShare(text, done, note = '') {
  try {
    await navigator.clipboard.writeText(text);
    toast(done, note ? 5000 : 2500);
  } catch {
    openModal('share', `<h2>复制分享链接</h2><textarea class="share-text" readonly>${esc(text)}</textarea>${note ? `<p class="muted">${note}</p>` : ''}
      <div class="modal-actions">${btn('x', '关闭', 'class="primary" id="sh-ok"')}</div>`);
    $('.share-text').select();
    $('#sh-ok').onclick = closeModal;
  }
}

// shareProject 复制邀请链接：对方点开就填好验证码，确认后加入。验证码写在 # 后面，打开链接时不会发到网络上，
// 但拿到链接的人都能加入，所以提醒一句
async function shareProject(id) {
  const addr = (S.addrs || [])[0];
  if (!addr) {
    alert('这台电脑没连上局域网，同事打不开邀请链接。');
    return;
  }
  let p = S.project;
  if (p?.id !== id) { // 不是正在看的项目，验证码要另外问
    try { p = (await api(`/api/state?p=${id}`)).project; } catch (e) { alert(e.message); return; }
    if (p?.id !== id) return;
  }
  const link = `http://${addr}:${S.port}/#${new URLSearchParams({ c: p.code, n: p.name })}`;
  const note = '链接里带着验证码，拿到的人都能加入，只发给要加入的人';
  await copyShare(`${S.me.name} 邀请你加入项目「${p.name}」：\n${link}\n（在同一个局域网里的电脑上打开，确认后就能加入；还没装局域网审片的话，打开链接按提示下载）`,
    `邀请链接已复制。${note}`, note);
}

let pendingLink = null; // 打开的分享链接要跳到哪个视频
let pendingInvite = null; // 打开的邀请链接：{ code, name }，添加项目的窗口打开时用掉

function parseLink() {
  if (location.hash === '#inbox') { // 托盘菜单里的"N 条新提醒"
    pendingInbox = true;
    history.replaceState(null, '', location.pathname);
    return;
  }
  const p = new URLSearchParams(location.hash.slice(1));
  if (p.get('c')) {
    pendingInvite = { code: p.get('c').slice(0, 80), name: (p.get('n') || '').slice(0, 40) };
    history.replaceState(null, '', location.pathname);
    return;
  }
  if (!p.get('v')) return;
  pendingLink = { fp: p.get('v'), owner: p.get('o') || '', project: p.get('n') || '', ref: p.get('p') || '', since: Date.now() };
  history.replaceState(null, '', location.pathname);
}

// 刚打开程序时同事的电脑可能还没发现，找不到就等几秒再试
async function tryOpenLink() {
  const L = pendingLink;
  if (!L || L.busy || !S?.project || modalKind) return;
  L.busy = true;
  try {
    const { project, ambiguous } = await api(`/api/find?${new URLSearchParams({ v: L.fp, o: L.owner, n: L.project, p: L.ref })}`);
    if (pendingLink !== L) return;
    if (ambiguous) {
      pendingLink = null;
      alert('多个项目中有这个文件。请确认项目后手动打开，或请同事重新分享文件链接。');
      return;
    }
    if (!project) {
      if (Date.now() - L.since < 20000) { toast('正在查找分享的文件…'); return; }
      pendingLink = null;
      const known = S.projects.find((p) => p.name === L.project);
      alert(L.project && !known ? `找不到分享的文件。你可能还没加入项目「${L.project}」：找分享的人要验证码，点标签页旁边的"添加"加入，再打开链接。`
          : '找不到分享的文件：分享者可能不在线，或者你们不在同一个局域网。');
      return;
    }
    pendingLink = null;
    if (!await switchProject(project, false)) return;
    const owners = [{ id: S.me.id, videos: S.mine }, ...S.peers.map((p) => ({ id: p.id, videos: p.videos || [] }))];
    const hit = owners.find((o) => o.id === L.owner && o.videos.some((v) => v.fp === L.fp))
      || owners.find((o) => o.videos.some((v) => v.fp === L.fp));
    if (hit && (!cur || cur.fp !== L.fp || cur.owner !== hit.id)) selectVideo(hit.id, L.fp);
  } catch { /* 下次轮询再试 */ } finally {
    L.busy = false;
  }
}

// openInvite 打开了邀请链接：弹出添加项目的窗口，填好验证码。开着别的窗口时等它关了再说
function openInvite() {
  if (!pendingInvite || !S?.me || S.perms.need || (modalKind && modalKind !== 'add' && modalKind !== 'add-first')) return;
  openAdd();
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

$('#btn-resume').onclick = async () => {
  try {
    await post('/api/toggle', { name: 'running', on: true });
    await refresh();
  } catch (e) {
    alert(e.message);
  }
};
