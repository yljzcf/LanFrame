'use strict';

// 邀请的短链接 MOREnMO.local/j#加入码 ：加入码只在浏览器里，转到这台电脑上的程序，没装的到引导页。见 app/links.go。
// 转过去的写法和以前的长链接一样。加入码是人起的，可能有 = & 这些字符，所以整段当作加入码
function joinTarget(to, hash) {
  let code = hash.slice(1);
  try { code = decodeURIComponent(code); } catch { /* 码里本来就有 % */ }
  return code ? `${to}#${new URLSearchParams({ c: code, u: '' })}` : to;
}
if (typeof document !== 'undefined') location.replace(joinTarget(document.body.dataset.to, location.hash));
