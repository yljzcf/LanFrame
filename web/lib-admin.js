'use strict';

// 操作记录和存储空间。

// fetched 是打开页面时才读的内容：{ data, error, busy }
const fetched = { log: {}, storage: {} };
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

function logPage() {
  const box = fetched.log;
  return `<main class="page" data-key="log"><div class="row"><h1 class="grow">操作记录</h1>${reloadBtn('log', '重新读取操作记录')}</div><p class="dim">最近 1000 条，从新到旧。</p>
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
