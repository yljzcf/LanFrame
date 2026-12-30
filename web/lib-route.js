'use strict';

// 资产库的第一个脚本。资产库自己的地址都是 #/ 开头。

// 托盘、系统通知和以前发出去的分享、邀请链接打开的都是根地址，后面带着审片的 #，转到审片去处理
const forReview = (hash) => /^#inbox(=|$)/.test(hash) || /^#(?!\/)[^/]*=/.test(hash);
const leaving = forReview(location.hash);
if (leaving) location.replace('/review' + location.hash);

// resolveRoute 把地址拆成几段。旧书签仍可使用，带资产编号的新增造型链接在该资产详情内打开。
function resolveRoute(hash) {
  const [path, qs] = hash.slice(1).split('?');
  const parts = (path || '/').split('/').filter(Boolean);
  const query = new URLSearchParams(qs);
  const [page] = parts;
  const asset = query.get('c');
  if ((page === 'new-look' || page === 'new') && asset) {
    return { parts: ['c', asset], query: new URLSearchParams(), replace: `#/c/${encodeURIComponent(asset)}`, addLook: true };
  }
  if (['looks', 'new-look', 'archive'].includes(page)) {
    return { parts: [], query, replace: qs ? `#/?${qs}` : '#/', addLook: false };
  }
  return { parts, query, replace: '', addLook: false };
}

// 去审片前记下在看哪一页，点审片的 logo 回来时接着看。只用一次，只在这个标签页里有效
const LAST_PAGE = 'assets-page';
function rememberPage() {
  try { sessionStorage.setItem(LAST_PAGE, location.hash); } catch { /* 存不了就从首页开始 */ }
}
function lastPage() {
  try {
    const hash = sessionStorage.getItem(LAST_PAGE);
    sessionStorage.removeItem(LAST_PAGE);
    return hash?.startsWith('#/') ? hash : '';
  } catch { return ''; }
}
