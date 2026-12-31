'use strict';

// 手机上的评分网页（/rate），由管理员的电脑提供。题目和规则跟电脑上的完全一样，见 rate.js。

const phone = { tab: '', lock: '', lib: null, byId: new Map(), mine: null, error: '' };
let phoneRater = null;

async function call(path, body) {
  let r, text;
  try {
    r = await fetch(path, { method: body === undefined ? 'GET' : 'POST', headers: { 'X-LanFrame': '1', 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(15000) });
    text = await r.text();
  } catch { throw new Error('连不上管理员的电脑，请确认手机连着公司的 Wi-Fi'); }
  if (!r.ok) throw Object.assign(new Error(readable(text)), { status: r.status });
  return JSON.parse(text);
}
const phoneSend = (op, body = {}) => call(`/rate/api/${op}`, body);

function drawPhone() {
  const { tab, lock, lib } = phone;
  const tabs = [['', '评分'], ['all', '全库榜'], ['mine', '我的榜']];
  const link = (a, l) => `/?view=1#/c/${a.code}?look=${l.id}`;
  const count = (a) => lib.looks.filter((l) => l.asset === a.id).length;
  const rows = (cells) => rankRows(lib.looks, phone.byId, rateView, cells);
  let body;
  if (lock) body = `<div class="empty" data-key="lock"><h1>先绑定这台手机</h1><p>${esc(lock)}</p></div>`;
  else if (!tab) body = '<div class="rate" data-own data-key="rater"></div>';
  else if (phone.error) body = `<p class="error">${esc(phone.error)}</p>`;
  else if (!lib || (tab === 'mine' && !phone.mine)) body = '<p class="dim">正在读取…</p>';
  else if (tab === 'all') body = rankPage(rows((l) => l), '还没有上榜的。每张图要有 3 个人各评满 3 场才上榜。', link, count);
  else body = rankPage(rows((l) => phone.mine.looks[l.id]), '还没有。同一张图评满 3 场，才会出现在你自己的榜上。', link, count);
  patch($('#root'), `<header class="phone-top"><span class="brand">MOREnMO</span>
    <nav class="phone-tabs" aria-label="导航">${lock ? '' : tabs.map(([key, text]) => `<button type="button" data-act="phone-tab" data-value="${key}"${key === tab ? ' aria-current="page"' : ''}>${text}</button>`).join('')}<a href="/?view=1">资产</a></nav></header>
    <main class="phone-main${tab || lock ? '' : ' voting'}" data-key="main-${tab}">${body}</main>`);
  const el = $('.rate[data-own]');
  if (el && phoneRater?.el === el) return;
  phoneRater?.r.close();
  phoneRater = el ? { el, r: makeRater({ el, send: phoneSend, src: (thumb) => `/api/library/thumb/${thumb}`, touch: true, say: (text) => toast(text), locked(text) { phone.lock = text; drawPhone(); } }) } : null;
}

async function loadRanks() {
  phone.error = '';
  phone.mine = null;
  drawPhone();
  try {
    const [lib, mine] = await Promise.all([call('/api/library'), phone.tab === 'mine' ? phoneSend('mine') : null]);
    Object.assign(phone, { lib, mine, byId: new Map(lib.assets.map((a) => [a.id, a])) });
  } catch (e) { if (e.status === 401) phone.lock = e.message; else phone.error = e.message; }
  drawPhone();
}
acts['phone-tab'] = (el) => {
  phone.tab = el.dataset.value;
  if (phone.tab) loadRanks(); else drawPhone();
};
Object.assign(acts, rankActs(drawPhone));

// 扫码进来时地址里带着只能用一次的码，换成长期的凭证，再从地址里去掉
async function startPhone() {
  const code = new URLSearchParams(location.hash.slice(1)).get('k');
  if (code) {
    history.replaceState(null, '', '/rate');
    try {
      await phoneSend('bind', { code });
      rateStore.write(RATE_QUEUE, []); // 换了人绑，以前没交的票不能算到他头上
      toast('绑定好了，以后直接打开这个网页就能评');
    } catch (e) { toast(e.message, true); }
  }
  drawPhone();
}
startPhone();
