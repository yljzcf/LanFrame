'use strict';

// 资产库的“说明”、第一次打开时的引导，和“提个bug”。卡片怎么画见 steps.js，审片的主题在 tour.js。

Object.assign(tourHost, {
  names: ['library'],
  covered: () => dialogs.length > 0 || !!$('dialog[open]'),
  menu: () => openHelp(),
});

const REVIEW_STEP = { at: '.topbar .brand', side: 'bottom', icon: 'swap', title: '内部审片在这里', html: '点左上角的 MOREnMO 切换到内部审片，在审片里再点一下就回来。' };

// 收藏大家共用的地址。这个网页自己在 localhost，直接按快捷键收藏到的是 localhost，所以给一个能拖到书签栏的链接
const SITE = 'MOREnMO.local';
const SITE_STEP = { at: '.topbar .tabs a[href="#/"]', side: 'bottom', icon: 'star', title: '收藏这个地址', html: `以后在公司网络里打开 ${SITE}，就能进资产库。按住下面的蓝色地址，拖到浏览器的书签栏。`,
  act: { lead: `<a class="site-link" href="http://${SITE}/" title="按住，拖到书签栏">${SITE}</a>`, icon: 'copy', text: '复制', title: '复制地址，自己添加书签', run: copySite } };
async function copySite() {
  try { await navigator.clipboard.writeText(`http://${SITE}/`); toast('地址已复制'); } catch { toast(`浏览器不让自动复制，请手动输入 ${SITE}`, true); }
}

// siteTip 提示没装程序的人收藏：他就在这个地址上，按快捷键就行。点过「好的」不再出现；手机上不显示
const SITE_KEPT = 'site-kept';
function siteTip() {
  let kept = true;
  try { kept = !!localStorage.getItem(SITE_KEPT); } catch { /* 记不住的话就不提示，免得每次都出现 */ }
  if (!S.readonly || kept || compact.matches) return '';
  return `以后用 <b>${SITE}</b> 打开资产库，按 ${/Mac/.test(globalThis.navigator?.platform) ? '⌘' : 'Ctrl'}+D 收藏。`;
}
acts['site-kept'] = () => { try { localStorage.setItem(SITE_KEPT, '1'); } catch { /* 同上 */ } render(); };

const helpTopics = () => [
  { icon: 'search', title: '找资产', brief: '换图、筛选、排序', steps: [
    { at: '.switcher', side: 'bottom', icon: 'image', title: '换一种图看', html: '氛围图、头部图、全身图，有的资产只有其中一种，换过来才看得到。鼠标停在图片上，显示这张图的分数。' },
    { at: '.side', side: 'right', icon: 'search', title: '在这里筛选', html: '按名字、性别、画风、标签和项目筛选，也可以换一种排序。勾上「只看我的」，只列出和你有关的。' },
    { at: '.cols-slider', side: 'right', icon: 'columns', title: '一行排几列', html: '拖动滑杆，图片变大或变小。这台电脑会记住。' },
  ] },
  { icon: 'upload', title: '上传', brief: '新建资产、改资料', steps: [
    { at: '[data-act=new-asset]', side: 'bottom', icon: 'upload', title: '上传一项新资产', html: '头部正视图和氛围图，有一张就能建。几张拼在一起的图，用窗口左下角的「切图」切开。场景在左边筛选里切换到「场景」以后上传。名字用英文，点骰子可以随机起；和别人重名时，可以请对方让出名字。' },
    { at: '.tabs a[href="#/mine"]', side: 'bottom', icon: 'user', title: '自己的资产', html: '你创建的资产和上传的造型都在这里。要新增造型、补图或者改名，点进去改。' },
  ] },
  { icon: 'download', title: '下载', brief: '存到本机、清理', steps: [
    { at: 'a.card', side: 'right', icon: 'image', title: '点图片，进资产页', html: '上面的「下载」存整项资产，每套造型里的「下载本套」只存这一套。' },
    { at: '.tools a[href="#/storage"]', side: 'bottom', icon: 'backup', title: '看看占了多少空间', html: '下载的都在「资产库」文件夹的「资产保存」里。不要了的，把鼠标移到「已下载」上，点「清理」，只清掉你电脑上的。' },
  ] },
  { icon: 'folder', title: '选用', brief: '给项目挑演员', steps: [
    { at: '.tabs a[href="#/projects"]', side: 'bottom', icon: 'folder', title: '你参加的项目都在这里', html: '在审片里加入的项目会自动出现。点进项目，再点「选用资产」，可以一次选好几个。' },
  ] },
  { icon: 'star', title: '评分', brief: '电脑和手机都能评', steps: [
    { at: '.tabs a[href="#/rate"]', side: 'bottom', icon: 'star', title: '两张里选更喜欢的', html: '把喜欢的那张往右拖，都不喜欢就往左拖。自己创建的不会出现。' },
    { at: '.tabs a[href="#/rate"]', side: 'bottom', icon: 'phone', title: '用手机评', html: '在「赛个脸吧」里点「手机评分」，用手机扫二维码。手机要和电脑连同一个网络。' },
  ] },
  { icon: 'swap', title: '入口', brief: '收藏地址、切换审片', steps: [
    SITE_STEP,
    REVIEW_STEP,
    { at: '[data-act=notes]', side: 'bottom', icon: 'bell', title: '有事会通知你', html: '有人请你让出名字，或者你下载过的资产被删除时，这里会出现数字。' },
  ] },
];

const openHelp = () => showHelp(helpTopics(), '[data-act=help]');
acts.help = openHelp;
acts.bug = () => openDialog({
  title: '提个bug',
  view: (d) => `<form data-form="bug"><div class="body">${bugBody()}</div>
    <footer>${errorLine(d)}<span class="spacer"></span>${cancelBtn(d)}${submitBtn(d, 'send', '发送', 'title="发到 Lark 群"')}</footer></form>`,
  forms: {
    async bug({ text }) {
      const d = dialogs.at(-1);
      let said;
      if (await d.run(async () => { said = await sendBug(text, 'assets'); })) { d.close(); toast(said); }
    },
  },
});

// firstTour 第一次打开资产库时出现：审片在哪、收藏哪个地址、说明在哪。以前打开程序直接就是审片，不说的话会找不到
function firstTour() {
  runTour(['library'], [
    REVIEW_STEP,
    SITE_STEP,
    { at: '[data-act=help]', side: 'bottom', icon: 'help', title: '想知道怎么用，点这里', html: '按主题在界面上指给你看。遇到问题，点旁边的「提个bug」告诉我们。' },
  ]);
}

document.addEventListener('click', async (e) => {
  if (e.target.closest?.('#tour')) { onTourClick(e); return; }
  const pick = e.target.closest?.('#help') && helpPick(e);
  if (!pick) return;
  if (!onGallery()) { // 讲的按钮多半在资产仓库里
    location.hash = '#/';
    await new Promise((ok) => { setTimeout(ok, 80); });
  }
  if (pick === 'again') { markTour(['library'], false); firstTour(); return; }
  const t = helpTopics()[+pick];
  beginTour({ steps: t.steps, topic: t.title });
});
addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || tourHost.covered()) return;
  if (!$('#help').hidden) closeHelp(); else if (tour?.topic) closeTour();
});
