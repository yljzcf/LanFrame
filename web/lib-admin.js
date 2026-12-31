'use strict';

// 操作记录和存储空间。

// fetched 是打开页面时才读的内容：{ data, error, busy }
const fetched = { log: {}, storage: {}, devices: {} };
async function load(name) {
  const box = fetched[name];
  if (box.busy) return;
  box.busy = true;
  render();
  try { box.data = await api(`/api/library/${name}`); box.error = ''; } catch (e) { box.error = e.message; }
  box.busy = false;
  render();
}
acts.reload = (el) => load(el.dataset.name);
const reloadBtn = (name, title) => btn(fetched[name].busy ? 'spinner' : 'retry', fetched[name].busy ? '等待' : '刷新', `data-act="reload" data-name="${name}" title="${title}"${attr(fetched[name].busy, 'disabled')}`);
const waiting = (box, text) => (box.error ? `<p class="error" role="alert">${esc(box.error)}</p>` : `<p class="dim">${text}</p>`);

// 操作记录页有两样：记录，和大家用的电脑（只有管理员看得到，见 app/about.go）
const logTabs = (now) => choice('看记录还是电脑', 'log-tab', now, [['', '记录'], ['devices', '电脑']]);
acts['log-tab'] = (el) => { ui.logTab = el.dataset.value; render(); if (ui.logTab) load('devices'); };
function devicesPage() {
  const box = fetched.devices, arch = { arm64: 'M 系列', amd64: 'Intel' };
  return `<main class="page" data-key="devices"><div class="row"><h1>操作记录</h1>${logTabs('devices')}<span class="grow"></span>${reloadBtn('devices', '重新读取')}</div>
    <p class="dim">大家用的电脑，只有你看得到。更新到 0.9.5 以后才有系统版本。</p>
    ${!box.data ? waiting(box, '正在读取…') : `<div class="scroll"><table><thead><tr><th>用户</th><th>程序版本</th><th>系统</th><th>自己能认图</th><th>状态</th></tr></thead><tbody>${box.data
    .map((x) => `<tr><td title="设备码 ${esc(x.code)}">${esc(who(x.id, x.name))}</td><td>${esc(x.version || '不知道')}</td><td class="pre">${x.os ? `${esc(x.os)}${/^macOS/.test(x.os) && arch[x.arch] ? `，${arch[x.arch]}` : ''}` : '<span class="dim">还没更新</span>'}</td><td>${x.os ? (x.sees ? '能' : '不能') : ''}</td><td>${x.online ? '在线' : '不在线'}</td></tr>`).join('')}</tbody></table></div>`}</main>`;
}
function logPage() {
  if (ui.logTab) return devicesPage();
  const box = fetched.log;
  return `<main class="page" data-key="log"><div class="row"><h1>操作记录</h1>${logTabs('')}<span class="grow"></span>${reloadBtn('log', '重新读取操作记录')}</div><p class="dim">最近 1000 条，从新到旧。</p>
    ${!box.data ? waiting(box, '正在读取…') : `<div class="scroll"><table><thead><tr><th>时间</th><th>操作人</th><th>动作</th><th>对象</th></tr></thead><tbody>${box.data
    .map((r) => `<tr><td>${when(r.time)}</td><td title="设备码 ${esc(r.code)}">${esc(who(r.author, r.name))}</td><td class="pre">${esc(r.what)}</td><td class="pre">${esc(r.target)}</td></tr>`).join('')}</tbody></table></div>`}</main>`;
}

const LOW_SPACE = 20e9; // 剩余不到 20 GB 时，后台自动存的会停下
function storagePage() {
  const box = fetched.storage, u = box.data;
  return `<main class="page narrow" data-key="storage"><div class="row"><h1 class="grow">存储空间</h1>${reloadBtn('storage', '重新统计占了多少')}</div>
    ${!u ? waiting(box, '正在统计…') : `<section class="invite"><div class="storage-total">
        <div><span class="dim">「资产库」文件夹占用</span><strong>${space(u.total)}</strong></div>
        <div><span class="dim">这台电脑还剩</span><strong class="${u.free < LOW_SPACE ? 'error' : ''}">${space(u.free)}</strong></div></div>
        ${u.free < LOW_SPACE ? '<p class="error" role="alert">剩余空间不多了，自动存的会先停下。请清理这台电脑，或者把不用的资产从本机清理掉。</p>' : ''}
        <div class="row"><code class="grow">${esc(u.dir)}</code>${openAllBtn()}</div></section>
      <div class="scroll"><table class="storage-parts"><thead><tr><th>内容</th><th>文件数</th><th>占用</th></tr></thead>
        <tbody>${u.parts.map((p) => `<tr><td>${esc(p.name)}</td><td>${p.count.toLocaleString()}</td><td>${space(p.bytes)}</td></tr>`).join('')}</tbody></table></div>
      <p class="dim note">只算这台电脑上的。几套造型沿用的同一张图只存一份。</p>`}</main>`;
}
const openAllBtn = () => btn('folder', '打开', 'data-act="open-local" data-id="all" title="打开存着资产的文件夹"');
