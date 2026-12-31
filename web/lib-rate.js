'use strict';

// 电脑上的评分页：评分、全库榜、我的榜，和绑定手机。选图见 rate.js。

const rateSend = (op, body) => post(`/api/rating/${op}`, body);
const RATE_TABS = [['', '评分'], ['all', '全库榜'], ['mine', '我的榜']];
let rater = null;
const myRates = { data: null, error: '', busy: false };

async function loadMyRates() {
  if (myRates.busy) return;
  myRates.busy = true;
  try { Object.assign(myRates, { data: await rateSend('mine'), error: '' }); } catch (e) { myRates.error = e.message; }
  myRates.busy = false;
  render();
}

function ratePage(tab = '') {
  const link = (a, l) => assetLink(a, { look: l.id });
  const count = (a) => S.looksOf(a.id).length;
  const body = tab === 'all' ? rankPage(rankRows(S.looks, S.byId, rateView, (l) => l), '还没有上榜的。每张图要有 3 个人各评满 3 场才上榜。', link, count)
    : tab === 'mine' ? (myRates.data ? rankPage(rankRows(S.looks, S.byId, rateView, (l) => myRates.data.looks[l.id]), '还没有。同一张图评满 3 场，才会出现在你自己的榜上。', link, count)
      : `<p class="${myRates.error ? 'error' : 'dim'}">${esc(myRates.error || '正在读取…')}</p>`)
      : '<div class="rate" data-own data-key="rater"></div>';
  return `<main class="page rate-page${tab ? '' : ' voting'}" data-key="rate-${tab}"><div class="row rate-head"><h1>评分</h1>
    ${choice('评分', 'rate-tab', tab, RATE_TABS)}<span class="grow"></span>${btn('phone', '手机评分', 'data-act="rate-phone" title="用手机扫码绑定，以后在手机上评"')}</div>${body}</main>`;
}
acts['rate-tab'] = (el) => { location.hash = `#/rate${el.dataset.value && `/${el.dataset.value}`}`; };
Object.assign(acts, rankActs(() => render()));

// mountRater 每次画完页面后叫：评分区出现时接上，离开时收掉
function mountRater() {
  const el = $('.rate[data-own]');
  if (el && rater?.el === el) return;
  rater?.r.close();
  rater = el ? { el, r: makeRater({ el, send: rateSend, src: (thumb) => thumbUrl({ thumb }), touch: matchMedia('(pointer: coarse)').matches, say: (text) => toast(text) }) } : null;
}

// ---------- 绑定手机 ----------

function phoneDialog() {
  let invite = null, phones = null, dead = 0;
  const d = openDialog({
    title: '手机评分',
    cls: 'phone-dialog',
    view: (d) => `<div class="body">
      ${invite ? `<img class="qr" src="${invite.qr}" alt="手机扫这个二维码"><p>手机连上同一个 Wi-Fi，用相机扫一下，以后在手机上打开就能评。</p><p class="dim">10 分钟内有效，只能用一次，不要发给别人：扫了的手机会算成你在评。</p>`
    : d.error ? '' : '<p class="dim">正在准备二维码…</p>'}
      ${phones?.length ? `<h3>绑定过的手机</h3><ul class="phones">${phones.map((p) => `<li data-key="${p.id}"><span class="grow">${esc(p.name)}<small class="dim">${when(p.at)} 绑定</small></span>${btn('x', '解除', `data-act="phone-off" data-id="${p.id}"${attr(d.busy, 'disabled')}`, 'quiet')}</li>`).join('')}</ul>` : ''}
      ${errorLine(d)}</div>${invite || d.error ? `<footer>${btn('retry', '更换', `data-act="phone-new" title="换一个新的二维码"${attr(d.busy, 'disabled')}`)}</footer>` : ''}`,
    acts: {
      'phone-new': () => fresh(),
      async 'phone-off'(el) { await d.run(() => rateSend('unbind', { id: el.dataset.id }), '已解除，那台手机不能再评了'); list(); },
    },
    closed() { clearInterval(dead); },
  });
  const list = async () => { try { phones = await rateSend('phones'); } catch { /* 二维码那里会说原因 */ } d.paint(); };
  const fresh = async () => { invite = null; d.error = ''; d.paint(); try { invite = await rateSend('phone'); } catch (e) { d.error = e.message; } d.paint(); };
  dead = setInterval(() => { if (invite && Date.now() > invite.until) fresh(); else list(); }, 5000); // 扫好以后列表里马上看得到
  fresh();
  list();
}
acts['rate-phone'] = phoneDialog;
