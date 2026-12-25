'use strict';

// ---------- 自动更新 ----------
// 程序在后台检查、下载新版本，下载好后在顶部提示，用户点"更新"才换上（程序会重启几秒钟）。

let seenVersion = null; // 打开网页时程序的版本，变了说明程序已经换成新版本
let updateLater = '';   // 点过"稍后"的版本，本页隐藏提示，4 小时后可再次弹窗
let updatingTo = '';    // 点了"更新"、正在等的版本
let updatingSince = 0;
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
    // 旧网页的脚本可能和新程序对不上，刷新一下。正在写批注或回复时不打断
    const typing = editor || replyDraft || replyDrafts.size || [...document.querySelectorAll('textarea')].some((t) => t.offsetParent && t.value.trim());
    if (!typing) {
      location.reload();
      return true;
    }
    setUpdateBar(`程序已经更新到 ${S.version}。请先处理未发布的批注和回复，再刷新页面。`, btn('retry', '刷新', 'class="primary" data-act="reload" title="刷新页面"'));
    return false;
  }
  const u = S.update || {};
  if (updatingTo) {
    setUpdateBar(Date.now() - updatingSince > 60000
      ? `更新到 ${updatingTo} 好像没有完成。请退出程序后重新打开；还是不行的话，到配置文件夹的 log.txt 里看原因。`
      : `正在更新到 ${updatingTo}，程序会重启几秒钟，请稍候…`);
  } else if (u.ready && u.latest !== updateLater) {
    const later = btn('clock', '稍后', 'data-act="later" title="本页隐藏此版本的提示条，4 小时内不再弹窗"');
    if (u.blocked) {
      setUpdateBar(`新版本 ${u.latest} 已经下载好，但不能自动换上：${u.blocked}。`,
        (u.download ? `<a class="btn" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>` : '') + later);
    } else {
      setUpdateBar(`新版本 ${u.latest} 已经下载好。更新时程序会重启几秒钟，正在看你视频的同事会短暂中断。`,
        btn('update', '更新', 'class="primary" data-act="apply" title="立即更新，程序会重启几秒钟"') + later);
    }
  } else {
    $('#update-bar').hidden = true;
  }
  return false;
}

// urgeUpdate：有同事已经更新、这台还没更新时弹窗提醒，点"稍后"过 4 小时再提醒（时间由程序记）。
// 正在写批注、播放、看引导，或者开着别的窗口时先不打断，忙完再弹。网页没开着时由程序弹系统的提示框
function urgeUpdate() {
  const u = S.update || {};
  if (modalKind === 'urge') {
    if (!u.urge) closeModal(); // 在别的地方点过"稍后"了
    return;
  }
  if (!u.urge || updatingTo || modalKind || editor || replyDraft || tour || document.hidden || !$('#video').paused) return;
  const by = u.by || [];
  const who = by.slice(0, 3).map((n) => `「${esc(n)}」`).join('') + (by.length > 3 ? `等 ${by.length} 人` : '');
  openModal('urge', `<h2>有新版本 ${esc(u.latest)}</h2>
    <p>${who}已经更新了，你这台还是 ${esc(S.version)}。大家用同一个版本，新功能才都能用。</p>
    <p class="muted">${u.blocked ? `新版本已经下载好，但不能自动换上：${esc(u.blocked)}。` : '新版本已经下载好。更新时程序会重启几秒钟，正在看你视频的同事会短暂中断。'}</p>
    <div class="modal-actions">${btn('clock', '4 小时后提醒', 'data-urge="later" title="4 小时后再提醒"')}${u.blocked
    ? (u.download ? `<a class="btn primary" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>` : '')
    : btn('update', '更新', 'class="primary" data-urge="apply" title="立即更新，程序会重启几秒钟"')}</div>`);
  $('#modal-box').onclick = (e) => {
    const act = e.target.closest('[data-urge]')?.dataset.urge;
    if (act === 'later') postponeUpdate();
    if (act === 'apply') applyUpdate();
  };
}

// postponeUpdate 是"稍后"：提示条这次打开网页期间不再出现，弹窗过 4 小时再弹
function postponeUpdate() {
  updateLater = S.update?.latest || '';
  $('#update-bar').hidden = true;
  if (S.update) S.update.urge = false;
  if (modalKind === 'urge') closeModal();
  post('/api/update/later').catch(() => {});
}

// renderUpdateSettings 更新"设置"里程序版本那一行（窗口开着时每次轮询都会刷新）。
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
    status = `新版本 ${u.latest} 已经下载好${u.blocked ? `，但不能自动换上：${u.blocked}` : ''}`;
    if (!u.blocked) buttons = btn('update', '更新', 'class="primary" data-act="apply" title="立即更新，程序会重启几秒钟"');
    else if (u.download) buttons = `<a class="btn" href="${esc(u.download)}" download title="手动下载新版本">${ico('download')}<span>下载</span></a>`;
  } else {
    if (u.busy) status = `${u.busy}…`;
    else if (u.error) status = u.error;
    else status = u.checked ? `已是最新（${fmtTime(u.checked)} 检查过）` : '尚未检查更新';
    buttons = btn('search', '检查', `data-act="check" title="检查更新" ${u.busy ? 'disabled' : ''}`);
  }
  const html = `<span>${esc(S.version)}</span><span class="muted">${esc(status)}</span><span class="spacer"></span>${buttons}`;
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
}

async function applyUpdate() {
  if ((editor || replyDraft || replyDrafts.size) && !confirm('还有未发布的批注或回复，刷新后会丢失。仍要更新程序吗？')) return;
  const to = S.update?.latest;
  try {
    await post('/api/update/apply');
  } catch (e) {
    alert(`更新失败：${e.message}`);
    return;
  }
  updatingTo = to;
  updatingSince = Date.now();
  if (modalKind === 'setup' || modalKind === 'urge') closeModal();
  renderUpdate();
  // 程序重启期间轮询都会失败，到时间了也要提示"好像没有完成"
  setTimeout(renderUpdate, 61000);
}

async function updateAction(e) {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (act === 'apply') applyUpdate();
  else if (act === 'reload') { if (confirm('刷新后未发布的批注或回复将丢失。仍要刷新吗？')) location.reload(); }
  else if (act === 'later') {
    postponeUpdate();
  } else if (act === 'check') {
    try {
      await post('/api/update/check');
      await refresh();
    } catch (err) {
      $('#su-err').textContent = err.message;
    }
  }
}
$('#update-actions').onclick = updateAction;
