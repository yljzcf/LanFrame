'use strict';

// ---------- 自动更新 ----------
// 审片网页这一边的：顶部的提示条、弹窗、换上新版本。文字和按钮和资产库共用，见 setup.js。

let seenVersion = null; // 打开网页时程序的版本，变了说明程序已经换成新版本
let updateBarKey = '';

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
  const [text, buttons] = updateNotice(S);
  if (text) setUpdateBar(text, buttons); else $('#update-bar').hidden = true;
  return false;
}

// startUpdating：开始换新版本了。重启期间轮询都会失败，到时间了还没回来要说一声
function startUpdating(to) {
  updatingTo = to || '新版本';
  updatingSince = Date.now();
  setTimeout(renderUpdate, 61000);
}

// showNotes 看更新了什么。叠在别的窗口上面显示，“设置”里改了一半的不会丢
function showNotes() {
  const list = S.update?.notes || [];
  if (!list.length) return;
  showDialog(`<h2>${esc(newsTitle(list[0].version))}</h2>${newsPages(list)}
    <div class="modal-actions">${newsDots(list)}${btn('check', '好的', 'class="primary" data-dialog="yes" data-focus')}</div>`);
}
$('#dialog-box').addEventListener('click', (e) => {
  const ver = e.target.closest('.note-dot')?.dataset.ver;
  if (!ver) return;
  $('#dialog-box h2').textContent = newsTitle(ver);
  document.querySelectorAll('#dialog-box [data-ver]').forEach((el) => el.classList.toggle('on', el.dataset.ver === ver));
});

// urgeUpdate：有同事已经更新、这台还没更新时弹窗提醒，点“稍后”过 4 小时再提醒（时间由程序记）。
// 正在写批注、播放、看引导，或者开着别的窗口时先不打断，忙完再弹。网页没开着时由程序弹系统的提示框
function urgeUpdate() {
  const u = S.update || {};
  if (modalKind === 'urge') {
    if (!u.urge) closeModal(); // 在别的地方点过“稍后”了
    return;
  }
  if (!u.urge || updatingTo || covered() || editor || replyDraft || uploads.size || tour || document.hidden || !$('#video').paused) return;
  const { why, still } = mustText(S);
  openModal('urge', `<h2>有新版本 ${esc(u.latest)}</h2>
    <p>${esc(u.must ? why + still : `${whoText(u.by || [])}已经更新了，你这台还是 ${S.version}。大家用同一个版本，新功能才都能用。`)}</p>
    <p class="muted">${u.blocked ? `新版本已经下载好，但不能自动换上：${esc(u.blocked)}。` : '新版本已经下载好。更新时程序会重启几秒钟，正在看你文件的同事会短暂中断。'}</p>
    <div class="modal-actions">${newsBtn(u, 'data-urge="notes"')}${laterBtn('data-urge="later"')}${updateBtn(u, 'data-urge="apply"')}</div>`, { dismiss: postponeUpdate }); // 按 Esc、点外面也是“稍后”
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
  const html = versionRow(S, fmtTime);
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
