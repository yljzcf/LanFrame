'use strict';

// 操作记录、存储空间，和右上角自己的名字点开的窗口（用户名、「资产库」文件夹、群通知、管理员恢复文件）。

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

// ---------- 自己 ----------

function meDialog() {
  let hook = null; // 群通知设好了没有，还没读到时是 null
  let saved = S.me.name;
  const d = openDialog({
    title: '我',
    cls: 'me-dialog',
    view(d) {
      const part = (title, hint, body) => `<section data-key="${title}"><h3>${title}</h3>${hint && `<p class="dim">${hint}</p>`}${body}</section>`;
      const off = attr(d.busy, 'disabled');
      return `<div class="body">
        ${part('用户名', '同事看到的名字，内部审片也用它。', `<form class="row" data-form="name"><input name="name" value="${esc(saved)}" maxlength="20" aria-label="用户名" autocomplete="off">${submitBtn(d, 'save', '保存', 'title="保存用户名"')}</form>
          <p class="row"><span class="dim">设备码</span><code>${esc(S.me.code)}</code><span class="dim">代表这台电脑，重名时用来区分${S.me.admin ? '。你是管理员' : ''}</span></p>`)}
        ${part('「资产库」文件夹', '下载的资产和审片项目都在里面。', `<div class="row"><code class="grow">${esc(S.home || '还没选')}</code>${S.ready ? openAllBtn() : ''}</div>`)}
        ${!S.me.admin ? '' : part('开放资产库', '', `<div class="row"><span class="grow ${S.opened ? 'ok' : 'dim'}">${S.opened ? '已对所有人开放' : '还没开放，现在只有你看得到'}</span>${S.opened ? '' : btn('open', '开放', `data-act="launch" title="让所有人都能用资产库"${off}`)}</div>`)}
        ${S.me.admin ? part('群通知', '有人清理资产时，发消息到 Lark 群。在群的“设置 > 机器人”里添加自定义机器人，把它的地址填在这里。地址相当于密码，不会显示出来。',
    `<form class="row" data-form="hook"><input name="url" type="password" placeholder="${hook ? '已经设好，填新的地址会换掉' : '机器人的 Webhook 地址'}" aria-label="群机器人的地址" autocomplete="off">${btn('save', '保存', `title="保存群机器人的地址"${off}`).replace('type="button"', 'type="submit"')}</form>
          <p class="row"><span class="grow ${hook ? 'ok' : 'dim'}">${hook === null ? '正在读取…' : hook ? '已设好' : '还没设'}</span>${hook ? btn('bell', '测试', `data-act="hook-test" title="发一条测试消息到群里"${off}`) + btn('x', '清空', `data-act="hook-clear" title="不再发群通知"${off}`) : ''}</p>`)
      + part('管理员恢复文件', '这台电脑坏了，靠它在新电脑上恢复管理员身份。拿到文件的人就能成为管理员，请存在别人拿不到的地方。', `<div class="row"><span class="grow dim">建议存一份在 U 盘里</span>${btn('download', '导出', `data-act="key-export" title="选一个文件夹，把恢复文件存进去"${off}`)}</div>`) : ''}
        ${errorLine(d)}</div>
      ${S.me.admin ? '' : `<footer><span class="restore dim">换了电脑的管理员 <button type="button" class="link" data-act="key-import" title="选择以前导出的恢复文件"${off}>恢复管理员身份</button><input type="file" accept=".txt,text/plain" hidden></span></footer>`}`;
    },
    forms: {
      async name({ name }) {
        if (await d.run(() => post('/api/setup', { nickname: name }), '已保存用户名')) { saved = S.me.name; d.paint(); }
      },
      async hook({ url }, form) {
        if (!url.trim()) { d.error = '请填写群机器人的地址'; d.paint(); return; }
        if (await d.run(() => post('/api/library/notify', { url }), '已设好群通知')) { form.reset(); hook = true; d.paint(); }
      },
    },
    acts: {
      launch: () => confirmDo({ title: '对所有人开放资产库？', icon: 'open', action: '开放', ok: '已开放，同事在线时会陆续收到',
        body: `<ul class="plain"><li>同事的程序会以资产仓库为首页，点左上角的 logo 进内部审片。</li><li>他们下次打开程序时，审片项目会挪进「资产库」文件夹，剪辑软件里的工程要重新链接一次素材。</li><li>没装程序的人可以打开 moreandmo.local 看和下载。</li></ul><p class="error">开放以后不能收回。还没更新到这一版的同事不受影响，更新后就能看到。</p>`,
        run: () => post('/api/library/launch') }),
      'hook-test': () => d.run(() => post('/api/library/notify', { test: true }), '已发送，请到群里查看'),
      'hook-clear': () => confirmDo({ title: '不再发群通知？', icon: 'x', action: '清空', danger: true, ok: '已清空群通知的地址',
        body: '<p>会清空存着的地址，以后有人清理资产时不再发消息到群里。</p>', run: () => post('/api/library/notify', { url: '' }), then() { hook = false; d.paint(); } }),
      'key-export': exportKey,
      'key-import': (el) => $('input', el.parentElement).click(),
    },
    closed: () => { if (fetched.storage.data) load('storage'); },
  });
  d.el.addEventListener('change', async (e) => {
    const file = e.target.type === 'file' && e.target.files[0];
    if (!file) return;
    e.target.value = '';
    if (file.size > 1 << 16) { d.error = '这不是管理员恢复文件'; d.paint(); return; }
    const secret = await file.text();
    if (await d.run(() => post('/api/library/key/import', { secret }))) {
      d.close();
      openDialog({ title: '已恢复管理员身份', view: () => `<div class="body"><p>请退出程序，再重新打开，之后这台电脑就是管理员。</p></div><footer>${btn('check', '好的', 'data-act="close"', 'primary')}</footer>` });
    }
  });
  if (S.me.admin) api('/api/library/notify').then((r) => { hook = r.on; d.paint(); }, (e) => { d.error = e.message; d.paint(); });
}
acts.me = meDialog;

// exportKey 选一个文件夹，把管理员恢复文件存进去
function exportKey() {
  let d = null;
  const picker = makePicker(() => d?.paint());
  d = openDialog({
    title: '导出管理员恢复文件',
    view: (d) => `<div class="body request-body"><p>拿到这个文件的人就能成为管理员。请存在别人拿不到的地方，不要发到群里，也不要放进共享文件夹。</p>${picker.view()}${errorLine(d)}</div>
      <footer><span class="dim grow">存到选中的文件夹</span>${cancelBtn(d)}${okBtn(d, 'download', '导出', 'data-act="export"', { off: !picker.path })}</footer>`,
    acts: {
      async export() {
        let path = '';
        if (!await d.run(async () => { path = (await post('/api/library/key/export', { dir: picker.path })).path; })) return;
        d.close();
        openDialog({ title: '已导出恢复文件', view: () => `<div class="body request-body"><code>${esc(path)}</code><p class="dim">建议移到 U 盘里，再从这台电脑上删掉。</p></div><footer>${btn('check', '好的', 'data-act="close"', 'primary')}</footer>` });
      },
    },
  });
}
