'use strict';

// ---------- 自动更新 ----------
// 程序在后台检查、下载新版本，下载好后在顶部提示，用户点“更新”才换上（程序会重启几秒钟）。

let seenVersion = null; // 打开网页时程序的版本，变了说明程序已经换成新版本
let updateLater = { ver: '', until: 0 }; // 点过“稍后”的版本，4 小时里不再提醒
let updatingTo = '';    // 正在换上的版本：在这里点的，或者在别的标签页、托盘、系统弹窗里点的
let updatingSince = 0;
let applyWaiting = false; // 点了“更新”，程序还没回应：它要看着新版本跑起来，约 3 秒
let updateBarKey = '';
const updateSlow = () => !!updatingTo && Date.now() - updatingSince > 60000;

function setUpdateBar(text, buttons = '') {
  $('#update-bar').hidden = false;
  if (updateBarKey === text + buttons) return; // 每次轮询都重画的话，按钮会闪
  updateBarKey = text + buttons;
  $('#update-text').textContent = text;
  $('#update-actions').innerHTML = buttons;
}

// renderUpdate 显示顶部的更新提示。程序已经换成新版本时刷新网页，返回 true。
function renderUpdate() {
  if (seenVersion === null) seenVersion = S.version;
  if (S.version !== seenVersion) {
    // 旧网页的脚本可能和新程序对不上，刷新一下。正在写批注、回复，窗口里有没保存的内容时不打断；
    // 收起来的草稿存在浏览器里，刷新后还在，只有没存下来的才要等
    if (uploads.size) {
      setUpdateBar('还有文件正在上传。上传完成且没有未保存的内容时，页面会自动刷新。');
      return false;
    }
    const busy = editor || replyDraft || draftMem.size || dialog || modalDirty() || [...document.querySelectorAll('textarea')].some((t) => t.offsetParent && t.value.trim());
    if (!busy) {
      reloadPage();
      return true;
    }
    setUpdateBar(`程序已经更新到 ${S.version}，刷新页面后才能用上。${draftMem.size ? '部分草稿或附图仅在本页，刷新后会丢失。' : '正在写的批注和回复会留成草稿。'}`, btn('retry', '刷新', 'class="primary" data-act="reload" title="刷新页面"'));
    return false;
  }
  const u = S.update || {};
  if (u.applying && !updatingTo) startUpdating(u.latest); // 别的地方点的
  else if (updatingTo && !u.applying && !applyWaiting && !stateFails) updatingTo = ''; // 没换成，或者重新打开的还是原来的版本
  const [text, buttons] = updateNotice(u);
  if (text) setUpdateBar(text, buttons); else $('#update-bar').hidden = true;
  return false;
}

// startUpdating：开始换新版本了。重启期间轮询都会失败，到时间了还没回来要说一声
function startUpdating(to) {
  updatingTo = to || '新版本';
  updatingSince = Date.now();
  setTimeout(renderUpdate, 61000);
}

const laterBtn = (attrs) => btn('clock', '稍后', `${attrs} title="4 小时后再提醒"`);
// 换上新版本的按钮：不能自动换上的，给一个手动下载的
function updateBtn(u, attrs) {
  if (!u.blocked) return btn('update', '更新', `class="primary" ${attrs} title="换上新版本，程序会重启几秒钟"`);
  return u.download ? `<a class="btn primary" href="${esc(u.download)}" download title="下载新版本的安装包，自己装上">${ico('download')}<span>下载</span></a>` : '';
}

// “说明”：更新了什么，按新功能、改进、修复分类。说明跟着更新清单来，有新版本时是更新会跳过的那几版，没有时是这一版和之前的，
// 最多三版，先显示最新的。左下角一个圆点一版，从左到右由旧到新，点了切换。叠在别的窗口上面显示，“设置”里改了一半的不会丢
const notesTitle = (ver) => `${ver} 更新了什么`;
const notesBtn = (u, attrs) => (u.notes?.length ? btn('notes', '说明', `${attrs} title="${u.notes.length > 1 ? `看看最近 ${u.notes.length} 个版本更新了什么` : `看看 ${esc(notesTitle(u.notes[0].version))}`}"`) : '');
function showNotes() {
  const list = S.update?.notes || [];
  if (!list.length) return;
  const on = (i) => (i ? '' : ' on');
  const page = ({ version, groups }, i) => `<section class="note-page${on(i)}" data-ver="${esc(version)}">${groups.map((g) => `<h3>${esc(g.title)}</h3><ul>${g.items.map((t) => `<li>${esc(t)}</li>`).join('')}</ul>`).join('')}</section>`;
  const dot = ({ version }, i) => `<button type="button" class="note-dot${on(i)}" data-ver="${esc(version)}" title="${esc(notesTitle(version))}" aria-label="${esc(notesTitle(version))}"></button>`;
  showDialog(`<h2>${esc(notesTitle(list[0].version))}</h2><div class="note-pages">${list.map(page).join('')}</div>
    <div class="modal-actions">${list.length > 1 ? `<span class="note-dots">${list.map(dot).reverse().join('')}</span>` : ''}${btn('check', '好的', 'class="primary" data-dialog="yes" data-focus')}</div>`);
}
$('#dialog-box').addEventListener('click', (e) => {
  const ver = e.target.closest('.note-dot')?.dataset.ver;
  if (!ver) return;
  $('#dialog-box h2').textContent = notesTitle(ver);
  document.querySelectorAll('#dialog-box [data-ver]').forEach((el) => el.classList.toggle('on', el.dataset.ver === ver));
});

// 最多说三个名字：“小王、小李、小张 等 5 人 ”，还没起名的说不出是谁
const whoText = (names) => (names.length ? `${names.slice(0, 3).join('、')}${names.length > 3 ? ` 等 ${names.length} 人` : ''} ` : '有同事');
// mustText：在线的同事里有人用上了新的互通版本，这台不更新就没法和他们同步
function mustText() {
  const names = [...new Set((S.mismatch || []).filter((m) => m.newer && m.name).map((m) => m.name))];
  const them = names.length > 1 ? '他们' : '他';
  return { why: `${whoText(names)}用的是新版本，更新后才能继续和${them}同步。`, still: `先不更新也能用，只是看不到${them}的新内容。` };
}

// updateNotice 是顶部的更新提示：[文字, 按钮]，不用提示时是空的。
// 不更新就没法继续和同事同步的（must）一直留着，没有“稍后”；它不挡着操作，程序照样能用
function updateNotice(u) {
  if (updateSlow()) return ['更新没有完成。请重新打开程序；打不开的话重新下载安装，项目和批注都会保留。', ''];
  if (updatingTo) return [`正在更新到 ${updatingTo}，程序会重启几秒钟，请稍候…`, ''];
  const later = u.latest === updateLater.ver && Date.now() < updateLater.until;
  if (u.ready && (u.must || !later)) {
    const how = u.blocked ? `新版本 ${u.latest} 已经下载好，但不能自动换上：${u.blocked}。`
      : `新版本 ${u.latest} 已经下载好${u.early ? '（还没发布给同事，只有你收到）' : ''}，更新时程序会重启几秒钟${u.must ? '' : '，正在看你文件的同事会短暂中断'}。`;
    return [(u.must ? mustText().why : '') + how, notesBtn(u, 'data-act="notes"') + updateBtn(u, 'data-act="apply"') + (u.must ? '' : laterBtn('data-act="later"'))];
  }
  // 安装包一下好就被杀毒软件删掉的，要用户自己去放行。别的下载失败会自己再试，写在“设置”里就行
  if (!u.ready && !u.busy && !later && /杀毒软件/.test(u.error || '')) {
    return [`${u.error}。`, btn('search', '检查', 'class="primary" data-act="check" title="重新检查、下载新版本"') + laterBtn('data-act="later"')];
  }
  return ['', ''];
}

// urgeUpdate：有同事已经更新、这台还没更新时弹窗提醒，点“稍后”过 4 小时再提醒（时间由程序记）。
// 正在写批注、播放、看引导，或者开着别的窗口时先不打断，忙完再弹。网页没开着时由程序弹系统的提示框
function urgeUpdate() {
  const u = S.update || {};
  if (modalKind === 'urge') {
    if (!u.urge) closeModal(); // 在别的地方点过“稍后”了
    return;
  }
  if (!u.urge || updatingTo || covered() || editor || replyDraft || uploads.size || tour || document.hidden || !$('#video').paused) return;
  const { why, still } = mustText();
  openModal('urge', `<h2>有新版本 ${esc(u.latest)}</h2>
    <p>${esc(u.must ? why + still : `${whoText(u.by || [])}已经更新了，你这台还是 ${S.version}。大家用同一个版本，新功能才都能用。`)}</p>
    <p class="muted">${u.blocked ? `新版本已经下载好，但不能自动换上：${esc(u.blocked)}。` : '新版本已经下载好。更新时程序会重启几秒钟，正在看你文件的同事会短暂中断。'}</p>
    <div class="modal-actions">${notesBtn(u, 'data-urge="notes"')}${laterBtn('data-urge="later"')}${updateBtn(u, 'data-urge="apply"')}</div>`, { dismiss: postponeUpdate }); // 按 Esc、点外面也是“稍后”
  $('#modal-box').onclick = (e) => {
    const act = e.target.closest('[data-urge]')?.dataset.urge;
    if (act === 'later') postponeUpdate();
    if (act === 'apply') applyUpdate();
    if (act === 'notes') showNotes();
  };
}

// postponeUpdate 是“稍后”：提示条和弹窗都过 4 小时再出现
function postponeUpdate() {
  updateLater = { ver: S.update?.latest || '', until: Date.now() + 4 * 3600e3 };
  if (S.update) S.update.urge = false;
  if (modalKind === 'urge') closeModal();
  renderUpdate();
  post('/api/update/later').catch(() => {});
}

// renderUpdateSettings 更新“设置”里程序版本那一行（窗口开着时每次轮询都会刷新）。
function renderUpdateSettings() {
  const box = $('#su-update');
  if (!box) return;
  const u = S.update || {};
  let status;
  let buttons = '';
  if (!u.supported) {
    status = '开发版，不检查更新';
  } else if (updatingTo) {
    status = `正在更新到 ${updatingTo}…`;
  } else if (u.ready) {
    status = `新版本 ${u.latest} 已经下载好${u.blocked ? `，但不能自动换上：${u.blocked}` : u.must ? '，更新后才能继续和同事同步' : ''}`;
    buttons = updateBtn(u, 'data-act="apply"');
  } else {
    if (u.busy) status = `${u.busy}…`;
    else if (u.error) status = u.error;
    else status = u.checked ? `已是最新（${fmtTime(u.checked)} 检查过）` : '尚未检查更新';
    buttons = btn('search', '检查', `data-act="check" title="检查更新" ${u.busy ? 'disabled' : ''}`);
  }
  const html = `<span>${esc(S.version)}</span><span class="muted">${esc(status)}</span><span class="spacer"></span>${updatingTo ? '' : notesBtn(u, 'data-act="notes"')}${buttons}`;
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

// draftsSafe：更新、刷新会让网页重新打开，先把正在写的收成草稿。浏览器存不下来的，问一句再继续
async function draftsSafe(doing) {
  if (uploads.size) {
    tell(`还有文件正在上传，请等上传完成后再${doing}。如需中断，请先在对应项目的“我的分享”下点“取消”。`);
    return false;
  }
  if (!stashAll()) return false;
  return !draftMem.size || askConfirm('还有没发布的内容', `部分草稿或附图仅在本页，${doing}后会丢失。请先发布、发送或另存内容。`, doing, 'x');
}

// applyUpdate 换上新版本。程序要先看着新版本跑起来才回应，约 3 秒，所以点下去就要显示“正在更新”；
// 没换成时它照常运行，原因直接告诉用户
async function applyUpdate() {
  if (modalKind === 'setup' && modalDirty() && !await askConfirm('设置还没保存', '更新时程序会重启，刚才改的设置不会保留。可以先点“保存”，再更新。', '更新', 'update', '不保存，直接更新')) return;
  if (!await draftsSafe('更新')) return;
  const to = S.update?.latest;
  if (applyWaiting || !to || uploads.size) return;
  applyWaiting = true;
  startUpdating(to);
  if (modalKind === 'setup' || modalKind === 'urge') closeModal();
  renderUpdate();
  try {
    await post('/api/update/apply');
    if (S.update) S.update.applying = true; // 接着就重启，在下一次轮询之前别当成没换成
  } catch (e) {
    updatingTo = '';
    tell(/^没有更新/.test(e.message) ? e.message : `没有更新成功：${e.message}`);
  } finally {
    applyWaiting = false;
    renderUpdate();
  }
}

async function updateAction(e) {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (act === 'apply') applyUpdate();
  else if (act === 'notes') showNotes();
  else if (act === 'reload') {
    if (modalDirty() && !await askConfirm('还有未保存的内容', '刷新会丢失当前窗口中未保存的更改。', '刷新', 'retry')) return;
    if (await draftsSafe('刷新')) reloadPage();
  }
  else if (act === 'later') {
    postponeUpdate();
  } else if (act === 'check') {
    const errEl = $('#su-err');
    try {
      await post('/api/update/check');
      await refresh();
    } catch (err) {
      showError(errEl, err);
    }
  }
}
$('#update-actions').onclick = updateAction;
