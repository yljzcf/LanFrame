'use strict';

// 资产库这边的“设置”和程序更新。卡片、更新的文字和按钮跟审片共用，见 setup.js；管理员多几张自己的卡片。

// ---------- 这台电脑的情况 ----------

let here = null;      // GET /api/here 的结果：版本和更新、地址、启动选项。只用浏览器来看的没有
let hereAt = 0;
let seenVersion = ''; // 打开网页时程序的版本，变了说明程序已经换成新版本
let setup = null;     // 开着的“设置”窗口

// askHere 平时 10 秒问一次，开着“设置”、正在检查或者换版本时每次轮询都问
async function askHere(now) {
  if (!S || S.readonly) return;
  if (!now && !setup && !updatingTo && !here?.update.busy && Date.now() - hereAt < 10000) return;
  hereAt = Date.now();
  let next;
  try { next = await api('/api/here'); } catch { return; } // 连不上时 refresh 会说
  const same = JSON.stringify(next) === JSON.stringify(here);
  here = next;
  seenVersion ||= here.version;
  if (here.version !== seenVersion && !dialogs.length && !batch.stop) { location.reload(); return; } // 旧网页的脚本可能和新程序对不上
  if (here.update.applying && !updatingTo) startUpdating(here.update.latest); // 别的地方点的
  else if (updatingTo && !here.update.applying && !applyWaiting) updatingTo = ''; // 没换成
  else if (same) return;
  render();
}

function startUpdating(to) {
  updatingTo = to || '新版本';
  updatingSince = Date.now();
  setTimeout(render, 61000);
}

// updateBanner 是页面顶部的更新提示：[文字, 按钮]，不用提示时是空的
function updateBanner() {
  if (!here) return ['', ''];
  if (here.version !== seenVersion) return [`程序已经更新到 ${here.version}，刷新页面后才能用上。`, suBtn('retry', '刷新', 'data-up="reload" title="刷新页面"', 'primary')];
  return updateNotice(here, 'data-up');
}

const updates = {
  reload: () => location.reload(),
  notes: newsDialog,
  apply: applyUpdate,
  async check() { await post('/api/update/check'); await askHere(true); },
  async later() {
    updateLater = { ver: here.update.latest || '', until: Date.now() + 4 * 3600e3 };
    render();
    await post('/api/update/later');
  },
};
document.addEventListener('click', async (e) => {
  const el = e.target.closest?.('[data-up]');
  if (!el || el.disabled) return;
  try { await updates[el.dataset.up](); } catch (err) { toast(err.message, true); }
});

function newsDialog() {
  const list = here?.update.notes ?? [];
  if (!list.length) return;
  let at = 0;
  openDialog({
    title: () => newsTitle(list[at].version),
    cls: 'no-x',
    view: () => `<div class="body">${newsPages(list, at)}</div><footer>${newsDots(list, at, 'data-act="turn"')}${btn('check', '好的', 'data-act="close" data-focus', 'primary')}</footer>`,
    acts: { turn(el, e) { at = Math.max(0, list.findIndex((n) => n.version === el.dataset.ver)); dialogOf(e.target).paint(); } },
  });
}

// applyUpdate 换上新版本。程序要先看着新版本跑起来才回应，约 3 秒，所以点下去就要显示“正在更新”；没换成时它照常运行
async function applyUpdate() {
  const to = here?.update.latest;
  if (applyWaiting || !to) return;
  if (batch.stop) { toast('还在批量上传，等传完再更新', true); return; }
  if (setup?.unsaved()) {
    confirmDo({ title: '设置还没保存', icon: 'update', action: '更新', body: '<p>更新时程序会重启，刚才改的设置不会保留。可以先点“保存”，再更新。</p>', run: () => {}, then() { setup?.close(); applyUpdate(); } });
    return;
  }
  setup?.close();
  applyWaiting = true;
  startUpdating(to);
  render();
  try {
    await post('/api/update/apply');
    here.update.applying = true; // 接着就重启，在下一次轮询之前别当成没换成
  } catch (e) {
    updatingTo = '';
    toast(/^没有更新/.test(e.message) ? e.message : `没有更新成功：${e.message}`, true);
  }
  applyWaiting = false;
  render();
}

// ---------- 设置 ----------

const line = (label, body, hint = '') => `<div class="su-line" data-key="${label}"><span class="su-label">${label}</span>${body}${hint && `<p class="su-hint">${hint}</p>`}</div>`;

// adminCards 只有管理员有。hook 是群通知设好了没有，还没读到时是 null
function adminCards(hook, off) {
  return line('开放资产库', `<span class="su-text ${S.opened ? 'su-ok' : ''}">${S.opened ? '已对所有人开放' : '还没开放，现在只有你看得到'}</span>${S.opened ? '' : suBtn('open', '开放', `data-act="launch" title="让所有人都能用资产库"${off}`)}`)
    + line('群通知', `<input type="password" name="hook" placeholder="${hook ? '已设好，填新的地址会换掉' : '机器人的 Webhook 地址'}" aria-label="群机器人的地址" autocomplete="off">${hook
      ? suBtn('bell', '测试', `data-act="hook-test" title="发一条测试消息到群里"${off}`) + suBtn('x', '清空', `data-act="hook-clear" title="不再发群通知"${off}`) : ''}`,
    '同事从资产库里删除资产时，发消息到 Lark 群。在群的“设置 > 机器人”里添加自定义机器人，把它的地址填在这里。')
    + line('管理员恢复文件', `<span class="su-text">这台电脑坏了，靠它在新电脑上恢复管理员身份</span>${suBtn('download', '导出', `data-act="key-export" title="选一个文件夹，把恢复文件存进去"${off}`)}`);
}

async function setupDialog() {
  if (setup) return;
  if (!here) await askHere(true);
  if (!here || setup) { if (!here) toast(OFFLINE, true); return; }
  let hook = null;
  const d = setup = openDialog({
    title: '设置',
    cls: 'setup-dialog no-x',
    dirty: () => d.unsaved(),
    view(d) {
      const off = attr(d.busy, 'disabled');
      return `<form data-form="setup"><div class="body"><div class="su-list">
          ${S.home ? homeCard(S.home, 'data-act="open-local" data-id="home"') : ''}
          ${userCard(here)}
          ${S.me.admin ? adminCards(hook, off) : `<p class="su-hint">换了电脑的管理员：<button type="button" class="link" data-act="key-import" title="选择以前导出的恢复文件"${off}>恢复管理员身份</button><input type="file" accept=".txt,text/plain" hidden></p>`}
        </div></div>
        <footer class="su-foot">${errorLine(d)}${startToggles(here.toggles)}<span class="spacer"></span>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '')}</footer></form>`;
    },
    painted(d) { // 程序版本那一行跟着轮询变，单独画，不碰正在填的
      patch($('.su-update', d.el), versionRow(here, (ms) => when(ms).slice(5), 'data-up'));
      linkToggles(d.el);
    },
    forms: {
      async setup(_, form) {
        const nickname = form.elements.name.value.trim(), url = form.elements.hook?.value.trim(), toggles = changedToggles(form);
        if (!nickname) { d.error = '请输入用户名'; d.paint(); return; }
        if (nickname === S.me.name && !url && !toggles.length) { d.close(); return; }
        if (await d.run(async () => {
          if (nickname !== S.me.name) await post('/api/setup', { nickname });
          if (url) await post('/api/library/notify', { url });
          for (const t of toggles) await post('/api/toggle', t);
          await askHere(true);
        }, '已保存')) d.close();
      },
    },
    acts: {
      launch: () => confirmDo({ title: '对所有人开放资产库？', icon: 'open', action: '开放', ok: '已开放，同事在线时会陆续收到',
        body: `<ul class="plain"><li>同事的程序会以资产仓库为首页，点左上角的 logo 进内部审片。</li><li>他们下次打开程序时，审片项目会挪进「资产库」文件夹，剪辑软件里的工程要重新链接一次素材。</li><li>没装程序的人可以打开 moreandmo.local 看和下载。</li></ul><p class="error">开放以后不能收回。还没更新到这一版的同事不受影响，更新后就能看到。</p>`,
        run: () => post('/api/library/launch') }),
      'hook-test': () => d.run(() => post('/api/library/notify', { test: true }), '已发送，请到群里查看'),
      'hook-clear': () => confirmDo({ title: '不再发群通知？', icon: 'x', action: '清空', danger: true, ok: '已清空群通知的地址',
        body: '<p>会清空存着的地址，以后同事删除资产时不再发消息到群里。</p>', run: () => post('/api/library/notify', { url: '' }), then() { hook = false; d.paint(); } }),
      'key-export': exportKey,
      'key-import': (el) => $('input[type=file]', el.parentElement).click(),
    },
    closed: () => { setup = null; if (fetched.storage.data) load('storage'); },
  });
  d.unsaved = () => $('[name=name]', d.el).value.trim() !== S.me.name || !!$('[name=hook]', d.el)?.value.trim() || changedToggles(d.el).length > 0;
  d.el.addEventListener('change', async (e) => {
    linkToggles(d.el);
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
acts.setup = setupDialog;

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
