'use strict';

// “设置”里资产库和审片共用的：几张卡片、程序版本那一行、更新的提示和说明。两边的网页都载入这一份，样式在 setup.css，改一处两边一起变。
// 从上到下都是：「资产库」文件夹 → 这一边自己的 → 用户和程序版本 → 开机启动、取消、保存。
// here 是这台电脑的情况：{ version, update, mismatch, os, home, addrs, toggles, me }，审片用 /api/state 的，资产库用 /api/here 的。

// 两边的 btn 写法不同，共用的卡片用自己的
const suBtn = (icon, text, attrs = '', cls = '') => `<button type="button" class="btn${cls && ` ${cls}`}" ${attrs}>${ico(icon, 15)}<span>${text}</span></button>`;

// 程序的图标在哪，两个系统的叫法不一样
const trayPlace = () => (S.os === 'windows' ? '右下角的托盘' : '屏幕顶部的菜单栏');

// ---------- 卡片 ----------

const homeCard = (home, attrs) => `<div class="su-line su-home"><span class="su-label">资产库文件夹</span><b class="su-path" title="${esc(home)}">${esc(home)}</b>${suBtn('folder', '打开', `${attrs} title="打开「资产库」文件夹，下载的资产和审片项目都在里面"`)}</div>`;

const userCard = ({ me, addrs }) => `<div class="su-pj su-mine">
      <label class="su-field"><span class="su-label">用户名</span><input type="text" id="su-name" name="name" maxlength="20" autocomplete="off" placeholder="同事看到的名字" value="${esc(me.name)}"></label>
      <span class="su-field" title="代表这台电脑，重名时用来区分"><span class="su-label">设备码</span><b>${esc(me.code)}</b></span>
      <span class="su-field su-ips"><span class="su-label">本机 IP</span><span>${(addrs || []).map((a) => `<code>${esc(a)}</code>`).join(' ') || '<span class="su-label">没有检测到局域网地址</span>'}</span></span>
      <div class="su-ver"><span class="su-label">程序版本</span><div class="su-update" id="su-update" data-own></div></div>
    </div>`;

const startToggles = (t = {}) => `<label class="su-toggle"><input type="checkbox" data-toggle="autostart" ${t.autostart ? 'checked' : ''} ${t.autostartSupported ? '' : 'disabled'}>开机启动</label>
      <label class="su-toggle" title="开机启动时不打开浏览器，图标在${trayPlace()}"><input type="checkbox" data-toggle="silentStart" ${t.silentStart ? 'checked' : ''} ${t.autostart ? '' : 'disabled'}>静默运行</label>`;
// linkToggles 在勾选变了以后叫：没开开机启动时，静默运行不能点
function linkToggles(box) {
  const startup = box.querySelector('[data-toggle=autostart]'), silent = box.querySelector('[data-toggle=silentStart]');
  if (startup && silent) silent.disabled = !startup.checked;
}
const changedToggles = (box) => [...box.querySelectorAll('[data-toggle]')].filter((x) => x.checked !== x.defaultChecked).map((x) => ({ name: x.dataset.toggle, on: x.checked }));

// ---------- 更新 ----------
// 程序在后台检查、下载新版本，下载好后在顶部提示，用户点“更新”才换上（程序会重启几秒钟）。

let updateLater = { ver: '', until: 0 }; // 点过“稍后”的版本，4 小时里不再提醒
let updatingTo = '';    // 正在换上的版本：在这里点的，或者在别的标签页、托盘、系统弹窗里点的
let updatingSince = 0;
let applyWaiting = false; // 点了“更新”，程序还没回应：它要看着新版本跑起来，约 3 秒
const updateSlow = () => !!updatingTo && Date.now() - updatingSince > 60000;

const laterBtn = (attrs) => suBtn('clock', '稍后', `${attrs} title="4 小时后再提醒"`);
// 换上新版本的按钮：不能自动换上的，给一个手动下载的
function updateBtn(u, attrs) {
  if (!u.blocked) return suBtn('update', '更新', `${attrs} title="换上新版本，程序会重启几秒钟"`, 'primary');
  return u.download ? `<a class="btn primary" href="${esc(u.download)}" download title="下载新版本的安装包，自己装上">${ico('download', 15)}<span>下载</span></a>` : '';
}

// “说明”：更新了什么，按新功能、改进、修复分类。说明跟着更新清单来，有新版本时是更新会跳过的那几版，没有时是这一版和之前的，
// 最多三版，先显示最新的。左下角一个圆点一版，从左到右由旧到新，点了切换
const newsTitle = (ver) => `${ver} 更新了什么`;
const newsBtn = (u, attrs) => (u.notes?.length ? suBtn('notes', '说明', `${attrs} title="${u.notes.length > 1 ? `看看最近 ${u.notes.length} 个版本更新了什么` : `看看 ${esc(newsTitle(u.notes[0].version))}`}"`) : '');
const newsPages = (list, at = 0) => `<div class="note-pages">${list.map(({ version, groups }, i) => `<section class="note-page${i === at ? ' on' : ''}" data-ver="${esc(version)}">${groups.map((g) => `<h3>${esc(g.title)}</h3><ul>${g.items.map((t) => `<li>${esc(t)}</li>`).join('')}</ul>`).join('')}</section>`).join('')}</div>`;
const newsDots = (list, at = 0, attrs = '') => (list.length > 1 ? `<span class="note-dots">${list.map(({ version }, i) => `<button type="button" class="note-dot${i === at ? ' on' : ''}" data-ver="${esc(version)}" ${attrs} title="${esc(newsTitle(version))}" aria-label="${esc(newsTitle(version))}"></button>`).reverse().join('')}</span>` : '');

// 最多说三个名字：“小王、小李、小张 等 5 人 ”，还没起名的说不出是谁
const whoText = (names) => (names.length ? `${names.slice(0, 3).join('、')}${names.length > 3 ? ` 等 ${names.length} 人` : ''} ` : '有同事');
// mustText：在线的同事里有人用上了新的互通版本，这台不更新就没法和他们同步
function mustText(here) {
  const names = [...new Set((here.mismatch || []).filter((m) => m.newer && m.name).map((m) => m.name))];
  const them = names.length > 1 ? '他们' : '他';
  return { why: `${whoText(names)}用的是新版本，更新后才能继续和${them}同步。`, still: `先不更新也能用，只是看不到${them}的新内容。` };
}

// updateNotice 是顶部的更新提示：[文字, 按钮]，不用提示时是空的。key 是按钮上写要做什么的属性名。
// 不更新就没法继续和同事同步的（must）一直留着，没有“稍后”；它不挡着操作，程序照样能用
function updateNotice(here, key = 'data-act') {
  const u = here.update || {};
  if (updateSlow()) return ['更新没有完成。请重新打开程序；打不开的话重新下载安装，项目和批注都会保留。', ''];
  if (updatingTo) return [`正在更新到 ${updatingTo}，程序会重启几秒钟，请稍候…`, ''];
  const later = u.latest === updateLater.ver && Date.now() < updateLater.until;
  if (u.ready && (u.must || !later)) {
    const how = u.blocked ? `新版本 ${u.latest} 已经下载好，但不能自动换上：${u.blocked}。`
      : `新版本 ${u.latest} 已经下载好${u.early ? '（还没发布给同事，只有你收到）' : ''}，更新时程序会重启几秒钟${u.must ? '' : '，正在看你文件的同事会短暂中断'}。`;
    return [(u.must ? mustText(here).why : '') + how, newsBtn(u, `${key}="notes"`) + updateBtn(u, `${key}="apply"`) + (u.must ? '' : laterBtn(`${key}="later"`))];
  }
  // 安装包一下好就被杀毒软件删掉的，要用户自己去放行。别的下载失败会自己再试，写在“设置”里就行
  if (!u.ready && !u.busy && !later && /杀毒软件/.test(u.error || '')) {
    return [`${u.error}。`, suBtn('search', '检查', `${key}="check" title="重新检查、下载新版本"`, 'primary') + laterBtn(`${key}="later"`)];
  }
  return ['', ''];
}

// versionRow 是“设置”里程序版本那一行：版本号、检查的结果和按钮。time 把毫秒写成时间
function versionRow(here, time, key = 'data-act') {
  const u = here.update || {};
  let status;
  let buttons = '';
  if (!u.supported) {
    status = '开发版，不检查更新';
  } else if (updatingTo) {
    status = `正在更新到 ${updatingTo}…`;
  } else if (u.ready) {
    status = `新版本 ${u.latest} 已经下载好${u.blocked ? `，但不能自动换上：${u.blocked}` : u.must ? '，更新后才能继续和同事同步' : ''}`;
    buttons = updateBtn(u, `${key}="apply"`);
  } else {
    if (u.busy) status = `${u.busy}…`;
    else if (u.error) status = u.error;
    else status = u.checked ? `已是最新（${time(u.checked)} 检查过）` : '尚未检查更新';
    buttons = suBtn('search', '检查', `${key}="check" title="检查更新" ${u.busy ? 'disabled' : ''}`);
  }
  return `<b>${esc(here.version)}</b><span class="su-status">${esc(status)}</span>${updatingTo ? '' : newsBtn(u, `${key}="notes"`)}${buttons}`;
}
