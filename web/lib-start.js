'use strict';

// 第一次使用：系统权限、用户名、「资产库」文件夹放在哪。和“重新指定位置”。

// 系统会逐项询问能不能连局域网、读文件夹。没问过之前程序只在本机开着，找不到同事；
// 填了用户名就不会再问了，所以一定要在填用户名之前做完
const PERM_NAMES = {
  folder: ['文件夹', '读取放在桌面等位置的「资产库」文件夹'],
  firewall: ['传入连接', '让同事能连到这台电脑'],
  network: ['本地网络', '找到同事，同步资料和图片'],
};
const start = { perms: null, asking: false, busy: false, error: '', picker: null }; // asking 是正在问权限

async function checkPerms() {
  try { start.perms = (await api('/api/state?brief=1')).perms; } catch { start.perms = null; }
  render();
}
acts['ask-perms'] = async () => {
  start.busy = start.asking = true;
  render();
  try {
    start.perms = await post('/api/perms/ask');
    while (start.perms.asking || start.perms.need) {
      if (!start.perms.asking && start.perms.saveFailed) throw new Error('设置没能保存，请检查磁盘空间，再试一次');
      await new Promise((ok) => { setTimeout(ok, 1000); });
      start.perms = await post('/api/perms/check');
    }
    start.error = '';
  } catch (e) { start.error = e.message; }
  start.busy = start.asking = false;
  render();
};

const startError = () => (start.error ? `<p class="error" role="alert">${esc(start.error)}</p>` : '');

// startPage 在还不能用的时候给出该填的，都好了返回空的
function startPage() {
  if (S.readonly) return '';
  if (!S.me.name) {
    if (!start.perms) {
      if (!start.asked) { start.asked = true; checkPerms(); }
      return '<main class="login" data-key="wait"><p>正在打开…</p></main>';
    }
    if (start.perms.need || start.asking) {
      return `<main class="login" data-key="perms"><h1>欢迎使用 MOREnMO</h1>
        <p>${start.asking ? '请查看系统弹窗，按需要选择是否允许。弹窗可能在浏览器后面。' : '点「开始」后，系统会逐项询问能不能使用下面这些，不允许的话对应的功能用不了：'}</p>
        <ul class="perms">${start.perms.items.map((p) => `<li><b>${PERM_NAMES[p.id]?.[0] ?? esc(p.id)}</b><span>${PERM_NAMES[p.id]?.[1] ?? ''}</span></li>`).join('')}</ul>${startError()}
        ${okBtn(start, 'start', '开始', 'data-act="ask-perms"')}</main>`;
    }
    return `<main class="login" data-key="name"><h1>欢迎使用 MOREnMO</h1><p>先填一个用户名，同事会看到它。上传和修改都署这个名字。</p>
      <form class="join" data-form="name">${field('用户名', '<input name="name" maxlength="20" autocomplete="nickname" autofocus>')}${submitBtn(start, 'check', '确定', '')}</form>${startError()}</main>`;
  }
  return S.needHome ? homePage() : '';
}
forms.name = async ({ name }) => startRun(() => post('/api/setup', { nickname: name }));

async function startRun(fn) {
  if (start.busy) return;
  start.busy = true;
  start.error = '';
  render();
  try { await fn(); await refresh(); } catch (e) { start.error = e.message; }
  start.busy = false;
  render();
}

function homePage() {
  const { picker } = start;
  return `<main class="login" data-key="home"><h1>「资产库」文件夹放在哪？</h1>
    <p>会在选好的位置建一个「资产库」文件夹，你下载的资产和审片项目都放在里面。</p>
    ${picker ? `<div class="home-pick">${picker.view()}</div>` : '<p class="place"><b>桌面</b></p>'}${startError()}
    <div class="row">${okBtn(start, 'check', '确定', `data-act="home-ok" title="${picker ? '放在选中的文件夹里' : '放在桌面'}"`, { off: picker && !picker.path })}
      ${picker ? '' : btn('swap', '更换', 'data-act="home-change" title="换个位置放「资产库」文件夹"')}</div></main>`;
}
acts['home-change'] = () => { start.picker = makePicker(render); render(); };
acts['home-ok'] = () => startRun(() => post('/api/library/home', { dir: start.picker?.path ?? '' }));

// moveHome 在「资产库」文件夹被挪走、找不到时重新指给程序
acts['move-home'] = () => {
  let d = null;
  const picker = makePicker(() => d?.paint());
  d = openDialog({
    title: '重新指定「资产库」文件夹',
    view: (d) => `<div class="body request-body"><p>原来在 <code>${esc(S.home)}</code>。请选现在的「资产库」文件夹，里面有“资产保存”和“内部审片”。</p>${picker.view()}${errorLine(d)}</div>
      <footer><span class="dim grow">用选中的文件夹</span>${cancelBtn(d)}${okBtn(d, 'check', '确定', 'data-act="ok"', { off: !picker.path })}</footer>`,
    acts: { async ok() { if (await d.run(() => post('/api/library/home', { dir: picker.path }), '找到了，已经接着用')) d.close(); } },
  });
};
