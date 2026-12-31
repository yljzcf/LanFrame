'use strict';

// 切换到资产库（home.html）。同一个标签页里打开，点资产库的 logo 或“内部审片”会回到这里。
// 正在写的批注由 drafts.js 在离开时存下，存不了的浏览器会先问要不要离开。
const VIEW_KEY = 'assets-back'; // 切换前在看哪个文件、哪一帧，只在这个标签页里有效
$('#btn-assets').onclick = () => {
  try { sessionStorage.setItem(VIEW_KEY, JSON.stringify({ project: pid, owner: cur?.owner, fp: cur?.fp, frame })); } catch { /* 存不了就回来自己选 */ }
  location.assign('/');
};

// showBrand：资产库还没开放时，左上角只是程序的名字，不能切换
function showBrand() {
  $('#brand').hidden = !!S.library;
  $('#btn-assets').hidden = !S.library;
}

// 切换回来：不用再选一次项目，接着看刚才的文件。只用一次，之后刷新照常
let backTo = null;
try {
  backTo = JSON.parse(sessionStorage.getItem(VIEW_KEY));
  sessionStorage.removeItem(VIEW_KEY);
} catch { /* 没有写权限，或者内容坏了 */ }
if (backTo) {
  toPick = false;
  backTo.since = Date.now();
}

// resumeView 每次拿到状态后试一次：刚打开时自己的文件可能还没查完、同事的列表还没取到。
// 用户自己点开了别的、从链接进来的，或者等了 20 秒还没有，就算了
async function resumeView() {
  const b = backTo;
  if (!b || b.busy || !S?.project || covered()) return;
  if (!b.fp || cur || pendingLink || pendingInbox || pendingGone || Date.now() - b.since > 20000 || !S.projects.some((p) => p.id === b.project)) {
    backTo = null;
    return;
  }
  b.busy = true;
  try {
    if (!await switchProject(b.project, false) || !await openListedVideo(b.owner, b.fp)) return;
    if (b.frame) pendingSeek = { fp: b.fp, frame: b.frame };
    backTo = null;
  } catch { /* 下次轮询再试 */ } finally {
    b.busy = false;
  }
}
