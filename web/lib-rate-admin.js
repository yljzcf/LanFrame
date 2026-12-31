'use strict';

// 评分管理，只有管理员看得到：总览、每张图、每个人、投票记录、参数。数据见 app/rating_admin.go。

const RA_TABS = [['', '总览'], ['pics', '图片'], ['people', '用户'], ['votes', '投票记录'], ['params', '参数']];
const ra = { stats: null, votes: null, error: '', busy: false, q: '', status: '', sort: 'need', kind: '', who: '', valid: '', shown: 100 };

async function loadRa() {
  if (ra.busy) return;
  ra.busy = true;
  render();
  try {
    const votes = ui.route.parts[1] === 'votes';
    const got = await api(`/api/rating/${votes ? 'votes' : 'stats'}`);
    ra[votes ? 'votes' : 'stats'] = got;
    ra.error = '';
  } catch (e) { ra.error = e.message; }
  ra.busy = false;
  render();
}
acts['ra-load'] = loadRa;
acts['ra-tab'] = (el) => { Object.assign(ra, { q: '', who: '', valid: '', shown: 100 }); location.hash = `#/rating${el.dataset.value && `/${el.dataset.value}`}`; };

const POOL_NAMES = Object.fromEntries(RATE_KINDS);
const poolName = (pool) => { const [kind, style, gender] = pool.split('/'); return `${POOL_NAMES[kind]} · ${style} · ${gender}`; };
const percent = (n) => `${Math.round(100 * n)}%`;
const personName = (id) => (S.person.has(id) ? who(id, '') : id === S.me.id ? S.me.name : '不认识的人');
// picInfo 从图的编号（类型/画风/性别/哈希）找出是哪项资产的哪张图。已经删除的找不到
let picIndex = { of: null };
function picInfo(id) {
  if (picIndex.of !== S) {
    picIndex = { of: S, map: new Map() };
    for (const l of S.looks) for (const slot of Object.values(KIND_SLOT)) for (const file of l.files[slot]) picIndex.map.set(`${slot}/${file.hash}`, { l, a: S.byId.get(l.asset), file });
  }
  const [kind, , , hash] = id.split('/');
  return picIndex.map.get(`${KIND_SLOT[kind]}/${hash}`);
}
const picCell = (id) => { const x = picInfo(id); return x ? `<a class="ra-pic" href="${assetLink(x.a, { look: x.l.id })}">${pic(x.file, '')}<span>${esc(x.a.name)}</span></a>` : '<span class="dim">已删除的图</span>'; };
const table = (heads, rows, none = '还没有') => (rows.length ? `<div class="scroll"><table class="ra-table"><thead><tr>${heads.map((h) => `<th>${h}</th>`).join('')}</tr></thead><tbody>${rows.join('')}</tbody></table></div>` : `<p class="dim">${none}</p>`);
const cells = (list) => `<tr>${list.map((c) => `<td>${c}</td>`).join('')}</tr>`;

function ratingAdminPage(tab = '') {
  const data = tab === 'votes' ? ra.votes : ra.stats;
  const body = !data ? `<p class="${ra.error ? 'error' : 'dim'}">${esc(ra.error || '正在读取…')}</p>` : { '': raOverview, pics: raPics, people: raPeople, votes: raVotes, params: raParams }[tab]?.(data) ?? '';
  return `<main class="page ra" data-key="ra-${tab}"><div class="row rate-head"><h1>评分管理</h1>${choice('评分管理', 'ra-tab', tab, RA_TABS)}<span class="grow"></span>
    ${tab === 'votes' ? `<a class="btn" href="/api/rating/votes?all=1" download title="把全部投票导出成表格">${ico('download', 15)}<span>导出</span></a>` : ''}
    ${btn(ra.busy ? 'spinner' : 'retry', ra.busy ? '等待' : '刷新', `data-act="ra-load" title="重新读取"${attr(ra.busy, 'disabled')}`)}</div>${body}</main>`;
}

const REVIEW_AT = 1000; // 攒够这么多有效票时复核一次
function raOverview(s) {
  const quiet = s.pics.filter((p) => p.quiet).length;
  const big = (label, value, note = '') => `<div><span class="dim">${label}</span><strong>${value}</strong>${note && `<small class="dim">${note}</small>`}</div>`;
  const reasons = Object.entries(s.reasons).sort((x, y) => y[1] - x[1]), fails = Object.entries(s.fails).sort((x, y) => y[1] - x[1]);
  return `<section class="invite"><div class="storage-total">
      ${big('有效票', s.valid.toLocaleString(), s.valid < REVIEW_AT ? `离 1,000 票复核还差 ${REVIEW_AT - s.valid}` : '已满 1,000 票，可以复核一次了')}${big('没计分的', s.invalid.toLocaleString())}
      ${big('参加的人', s.people.length)}${big('上架到正式', s.grow ? `${s.grow.toFixed(1)} 天` : '—', '平均')}${big('一周没人评', quiet, '还没正式的图')}</div></section>
    <h2>各池</h2>${table(['池', '出题', '角色', '图', '评测中', '暂定', '正式', '每张平均', '都不喜欢'], s.pools.map((p) => cells([poolName(p.pool), p.open ? '<span class="ok">已开始</span>' : '<span class="dim">人或角色还不够</span>', p.chars, p.pics, p.testing, p.trial, p.formal, `${p.mean.toFixed(1)} 场`, percent(p.none)])), '还没有能评分的图')}
    <p class="dim">至少 2 个打开过评分页的人，各有 3 个以上能评的角色，这个池才开始出题，开始以后不再停。要有 3 个人评，每人能评的角色有 4 个以上，才会出分数。</p>
    <h2>每天</h2>${table(['日期', '参加的人', '有效票', '没计分的'], s.days.map((d) => cells([d.day, d.people, d.valid, d.invalid])), '还没有人评过')}
    ${reasons.length ? `<h2>没计分的原因</h2>${table(['原因', '次数'], reasons.map(([why, n]) => cells([esc(why), n])))}` : ''}
    ${fails.length ? `<h2>加载失败的图</h2>${table(['图', '次数'], fails.map(([id, n]) => cells([picCell(id), n])))}` : ''}`;
}

const RA_SORTS = [['need', '离正式最近'], ['score', '分数从高到低'], ['low', '分数从低到高'], ['total', '场次最少'], ['born', '最新上架']];
const select2 = (label, key, options) => `<select aria-label="${label}" data-live data-input="ra-set" data-key-of="${key}">${options.map(([v, text]) => `<option value="${esc(v)}"${attr(ra[key] === v, 'selected')}>${esc(text)}</option>`).join('')}</select>`;
const raSearch = (hint) => `<input type="search" id="ra-q" placeholder="${hint}" aria-label="搜索" autocomplete="off" data-live data-input="ra-set" data-key-of="q" value="${esc(ra.q)}">`;
inputs['ra-set'] = (el) => { ra[el.dataset.keyOf] = el.value; ra.shown = 100; render(); };
acts['ra-more'] = () => { ra.shown += 200; render(); };
const raMore = (n) => (n > ra.shown ? `<div class="row ra-more"><span class="dim">还有 ${n - ra.shown} 条</span>${btn('down', '更多', 'data-act="ra-more"', 'quiet')}</div>` : '');

function raPics(s) {
  const words = ra.q.trim().toLowerCase(), stateOf = (p) => p.status || '评测中';
  const list = s.pics.map((p) => ({ p, x: picInfo(p.id) })).filter(({ p, x }) => (!ra.status || (ra.status === 'quiet' ? p.quiet : stateOf(p) === ra.status)) && (!ra.kind || p.pool.startsWith(ra.kind))
    && (!words || (x && [x.a.name, x.l.name, x.l.ownerName].join(' ').toLowerCase().includes(words))));
  const by = { need: (p) => (p.need || 1e6), score: (p) => -p.score, low: (p) => p.score || 99, total: (p) => p.total, born: (p) => -p.born }[ra.sort];
  list.sort((a, b) => by(a.p) - by(b.p));
  return `<div class="rank-tools">${raSearch('搜资产、造型、上传人')}${select2('类型', 'kind', [['', '全部类型'], ...RATE_KINDS])}
      ${select2('状态', 'status', [['', '全部状态'], ['评测中', '评测中'], ['暂定', '暂定'], ['正式', '正式'], ['quiet', '一周没人评']])}${select2('排序', 'sort', RA_SORTS)}</div>
    ${table(['图', '池', '上传人', '状态', '全库分', '场次', '评满的人', '还差', '同池角色', '每个人的分和场次'], list.slice(0, ra.shown).map(({ p, x }) => cells([picCell(p.id), poolName(p.pool), x ? esc(x.l.ownerName) : '', stateOf(p), p.score ? showScore(p.score) : '—', p.total, p.ready, p.need ? `${p.need} 场` : '—',
    p.rivals + 1, p.people.map((b) => `<span class="ra-each">${esc(personName(b.id))} ${b.score ? showScore(b.score) : '—'}<small>${b.n} 场</small></span>`).join('') || '—'])), '没有符合的图')}${raMore(list.length)}`;
}

function raPeople(s) {
  const kinds = [...new Set(s.people.flatMap((p) => Object.keys(p.picked)))].sort();
  const count = (p) => Object.entries(p.picked).filter(([k]) => !ra.who || k === ra.who).reduce((n, [, x]) => n.map((v, i) => v + x[i]), [0, 0, 0]);
  return `<div class="rank-tools">${select2('占比按', 'who', [['', '占比：全部'], ...kinds.map((k) => [k, `占比：${k.replace('/', ' · ')}`])])}</div>
    ${table(['用户', '今天', '累计', '选上图', '选下图', '都不喜欢', '评过的图', '今天还能出', '最后投票', ''], s.people.map((p) => {
    const n = count(p), all = n[0] + n[1] + n[2], share = (v) => (all ? percent(v / all) : '—');
    const left = Object.entries(p.left).filter(([, v]) => v).map(([pool, v]) => `${poolName(pool)} ${v} 对`);
    return cells([`${esc(personName(p.id))}${p.same.map((id) => `<small class="dim ra-same">还有 ${esc(personName(id))} ${btn('x', '分开', `data-act="ra-split" data-id="${id}" title="重新算成两个人"`, 'quiet')}</small>`).join('')}`,
      p.today, p.total, share(n[1]), share(n[2]), share(n[0]), percent(p.coverage), `<span title="${esc(left.join('\n'))}">${Object.values(p.left).reduce((x, y) => x + y, 0)} 对</span>`, when(p.last) || '—',
      btn('user', '合并', `data-act="ra-merge" data-id="${p.id}" title="他还有另一台电脑，把两台算成一个人"`, 'quiet')]);
  }), '还没有人打开过评分页')}`;
}
acts['ra-merge'] = (el) => pickPerson({
  title: `${personName(el.dataset.id)} 和哪台是同一个人？`, note: '两台电脑的票会合在一起算，以后只算一个人。随时可以分开。', action: '合并', current: '',
  done: (id) => act('ra-merge', () => post('/api/rating/merge', { id: el.dataset.id, to: id }).then(loadRa), '已算成一个人'),
});
acts['ra-split'] = (el) => act('ra-merge', () => post('/api/rating/merge', { id: el.dataset.id, to: '' }).then(loadRa), '已分开');

function raVotes(list) {
  const words = ra.q.trim().toLowerCase(), people = [...new Set(list.map((v) => v.person))];
  const name = new Map();
  const nameOf = (id) => { if (!name.has(id)) name.set(id, picInfo(id)?.a.name ?? ''); return name.get(id); };
  const shown = list.filter((v) => (!ra.who || v.person === ra.who) && (!ra.valid || (ra.valid === 'ok') === v.valid) && (!words || `${nameOf(v.a)} ${nameOf(v.b)}`.toLowerCase().includes(words)));
  const mark = (v, side) => `<span class="${v.choice === side ? 'ra-won' : ''}">${picCell(side === 1 ? v.a : v.b)}</span>`;
  return `<div class="rank-tools">${raSearch('搜资产名')}${select2('用户', 'who', [['', '全部用户'], ...people.map((id) => [id, personName(id)])])}${select2('有效', 'valid', [['', '全部'], ['ok', '计分的'], ['bad', '没计分的']])}</div>
    <p class="dim">最近 ${list.length.toLocaleString()} 条，从新到旧。全部的请导出。</p>
    ${table(['收到时间', '用户', '上图', '下图', '选择', '结果'], shown.slice(0, ra.shown).map((v) => cells([when(v.at), esc(personName(v.person)), mark(v, 1), mark(v, 2), v.void ? '—' : ['都不喜欢', '上图', '下图'][v.choice], v.valid ? '计分' : `<span class="warn">${esc(v.reason)}</span>`])), '没有符合的投票')}${raMore(shown.length)}`;
}

const RA_PARAMS = [
  ['之后发的题开始用', [['minView', '每对最少看多久', '毫秒'], ['pairGap', '同一对隔多久再出', '天'], ['perDay', '每人每天评同一张图', '次'], ['failSkip', '图片加载失败几次换题', '次'], ['recent', '避开最近出现过的角色', '对'], ['headShare', '人像题占比', '%'], ['bodyShare', '全身题占比，剩下的是氛围', '%']]],
  ['保存后全部重算', [['decay', '衰减参数', ''], ['floor', '更新系数下限', '%'], ['clamp', '限幅范围', '±'], ['provN', '暂定：人数', '人'], ['provM', '暂定：每人场数', '场'], ['formN', '正式：人数', '人'], ['formM', '正式：每人场数', '场']]],
];
function raParams(s) {
  const names = new Map(RA_PARAMS.flatMap(([, list]) => list.map(([k, name, unit]) => [k, [name, unit]])));
  const changes = s.history.slice(1).map((h, i) => ({ h, diff: Object.keys(s.params).filter((k) => h[k] !== s.history[i][k]).map((k) => `${names.get(k)[0]} ${s.history[i][k]} → ${h[k]}`) })).reverse();
  return `<form data-form="ra-params" class="ra-params">${RA_PARAMS.map(([title, list]) => `<fieldset><h2>${title}</h2><div class="grid">${list
    .map(([k, name, unit]) => field(name, `<span class="with-unit"><input name="${k}" type="number" step="any" value="${s.params[k]}" required><i>${unit}</i></span>`)).join('')}</div></fieldset>`).join('')}
    <div class="row">${btn('save', '保存', 'title="保存参数"', 'primary').replace('type="button"', 'type="submit"')}</div></form>
    <h2>修改记录</h2>${table(['时间', '谁改的', '改了什么'], changes.map(({ h, diff }) => cells([when(h.at), esc(personName(h.by)), esc(diff.join('；'))])), '还没有改过')}`;
}
forms['ra-params'] = (values) => {
  const next = Object.fromEntries(Object.entries(values).map(([k, v]) => [k, Number(v)]));
  const save = () => post('/api/rating/params', next);
  const redo = RA_PARAMS[1][1].some(([k]) => next[k] !== ra.stats.params[k]);
  if (!redo) { act('ra-params', () => save().then(loadRa), '已保存'); return; }
  confirmDo({ title: '用新参数重算全部分数？', icon: 'save', action: '重算', ok: '已重算', run: save, then: loadRa,
    body: '<p>所有投票都会按新参数重新算一遍，大家看到的分数和名次会跟着变。投票记录不变，改回来就恢复原样。</p>' });
};
