'use strict';

// 资产库网页的测试：按 home.html 里的顺序把脚本载入一个只有几样假浏览器接口的环境，测不碰网页的规则。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const web = (file) => fs.readFileSync(path.join(__dirname, file), 'utf8');
const names = [...web('home.html').matchAll(/<script src="\/static\/([^"]+)"><\/script>/g)].map(([, name]) => name);
const scripts = names.map((filename) => new vm.Script(web(filename), { filename }));

function load(hash = '#/') {
  const went = [];
  const element = () => ({ addEventListener() {}, querySelector: () => null, querySelectorAll: () => [], classList: { add() {}, remove() {} }, style: {}, innerHTML: '' });
  const observer = class { observe() {} };
  const browser = vm.createContext({
    document: { ...element(), createElement: element, body: element(), hidden: false, hasFocus: () => true }, addEventListener() {}, matchMedia: () => ({ matches: false, addEventListener() {} }),
    location: { hash, replace: (url) => went.push(url) }, history: { replaceState() {} }, sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    ResizeObserver: observer, IntersectionObserver: observer, setInterval() {}, setTimeout() {}, clearTimeout() {}, scrollTo() {},
    URL, URLSearchParams, AbortSignal, AbortController, fetch: () => new Promise(() => {}),
  });
  scripts.forEach((s) => s.runInContext(browser));
  const run = (code, args = {}) => {
    Object.assign(browser, args);
    return vm.runInContext(code, browser);
  };
  // 脚本里造出来的数组、对象和这边的不是同一个种类，换成普通的再比
  const json = (code, args) => JSON.parse(JSON.stringify(run(code, args) ?? null));
  return { run, json, went };
}

const file = (hash) => ({ hash, thumb: `t-${hash}`, name: `${hash}.png`, size: 1000, mime: 'image/png', w: 3, h: 4 });
const slots = (files) => ({ headFront: [], headTurn: [], bodyFront: [], bodyTurn: [], mood: [], ...Object.fromEntries(Object.entries(files).map(([k, v]) => [k, v.map(file)])) });
const asset = (id, more = {}) => ({ id, code: `${id}`.toUpperCase().padEnd(4, 'X'), name: id, gender: '女', style: '写实', age: 0, voice: '', tags: [], voices: [], owner: 'me', ownerName: '小林', created: 1, updated: 1, canEdit: true, mine: true,
  projects: [], holders: [], safe: true, saves: 0, local: 'saved', auto: true, job: null, size: 1000, ...more });
const look = (id, of, files, more = {}) => ({ id, asset: of, name: id, tags: [], files: slots(files), owner: 'me', ownerName: '小林', created: 1, updated: 1, canEdit: true, mine: true, local: 'saved', rated: true, head: null, mood: null, scores: {}, ...more });
const library = (assets, looks, more = {}) => ({ me: { id: 'me', name: '小林', code: 'AAAA-0001', admin: false }, ready: true, needHome: false, error: '', home: '/库', trash: '废纸篓', os: 'darwin', low: false, adminOnline: true,
  assets, looks, projects: [], people: [{ id: 'me', name: '小林', code: 'AAAA-0001', online: true }], ...more });
// 列出来的造型
const listed = (page, lib, filters = {}, mode = 'headFront') => page.json('catalog(lib, { ...blankFilters, ...filters }, mode).looks.map((l) => l.id)', { lib, filters, mode });
const pictures = (page, lib, mode = 'headFront') => page.json('galleryImages(catalog(lib, blankFilters, mode), mode).pictures.map(({ l, file }) => `${l.id}:${file.hash}`)', { lib, mode });

test('审片的旧链接转到审片，资产库自己的地址留下', () => {
  for (const hash of ['#inbox', '#inbox=abc', '#c=加入码&n=项目', '#v=指纹&o=人&p=项目']) assert.deepEqual(load(hash).went, [`/review${hash}`], hash);
  for (const hash of ['', '#/', '#/?project=abc', '#/c/a-1?look=l-1&image=x', '#/mine']) assert.deepEqual(load(hash).went, [], hash);
});

test('旧书签仍能打开对应的页面', () => {
  const page = load();
  const route = (hash) => page.json('(({ parts, replace, addLook }) => ({ parts, replace, addLook }))(resolveRoute(hash))', { hash });
  assert.deepEqual(route('#/c/a-1?look=l-1'), { parts: ['c', 'a-1'], replace: '', addLook: false });
  assert.deepEqual(route('#/new-look?c=a-1'), { parts: ['c', 'a-1'], replace: '#/c/a-1', addLook: true });
  assert.deepEqual(route('#/looks?project=p'), { parts: [], replace: '#/?project=p', addLook: false });
});

test('筛选：性别、画风、标签、项目、只看我的和搜索', () => {
  const page = load();
  const lib = library([
    asset('林晚', { tags: ['女主'], projects: ['p1'] }),
    asset('沈墨', { gender: '男', style: '非写实', owner: 'b', ownerName: '阿哲' }),
  ], [
    look('便装', '林晚', { headFront: ['1'] }), look('礼服', '林晚', { mood: ['2'] }, { tags: ['晚宴'] }),
    look('长衫', '沈墨', { headFront: ['3'] }, { owner: 'b', ownerName: '阿哲' }), look('我补的', '沈墨', { headFront: ['4'] }),
  ], { projects: [{ ref: 'p1', name: '雾港', pid: 'x', people: [] }] });
  assert.deepEqual(listed(page, lib), ['便装', '长衫', '我补的']);
  assert.deepEqual(listed(page, lib, {}, 'mood'), ['礼服']);
  assert.deepEqual(listed(page, lib, { gender: '男' }), ['长衫', '我补的']);
  assert.deepEqual(listed(page, lib, { style: '写实' }), ['便装']);
  assert.deepEqual(listed(page, lib, { tag: '女主' }), ['便装']);
  assert.deepEqual(listed(page, lib, { tag: '晚宴' }, 'mood'), ['礼服']);
  assert.deepEqual(listed(page, lib, { project: 'p1' }), ['便装']);
  assert.deepEqual(listed(page, lib, { project: 'none' }), ['长衫', '我补的']);
  assert.deepEqual(listed(page, lib, { mine: true }), ['便装', '我补的'], '别人的资产只列我上传的造型');
  assert.deepEqual(listed(page, lib, { q: '雾港' }), ['便装'], '能搜项目名');
  assert.deepEqual(listed(page, lib, { q: '阿哲 长衫' }), ['长衫'], '几个词要都对上');
  assert.deepEqual(listed(page, lib, { q: '写实' }), ['便装'], '搜“写实”不带出“非写实”');
});

test('排序：最新、最近更新、名称、评分、下载', () => {
  const page = load();
  const lib = library([asset('角色 10', { saves: 3 }), asset('角色 2', { saves: 1 })], [
    look('a', '角色 10', { headFront: ['1'] }, { created: 1, updated: 9, score: 2, ratings: 1 }),
    look('b', '角色 2', { headFront: ['2'] }, { created: 2, updated: 5, score: 4.5, ratings: 2 }),
    look('c', '角色 10', { headFront: ['3'] }, { created: 3, updated: 4 }),
  ]);
  for (const [sort, want] of [['new', 'cba'], ['updated', 'abc'], ['name', 'bac'], ['saves', 'acb']]) assert.equal(listed(page, lib, { sort }).join(''), want, sort);
});

test('沿用的头部只在最早那套下显示一次，别的资产用了同样的图照样显示', () => {
  const page = load();
  const lib = library([asset('甲'), asset('乙')], [
    look('晚宴', '甲', { headFront: ['脸'] }, { created: 5 }), look('造型 1', '甲', { headFront: ['脸'] }, { created: 2 }),
    look('借用', '乙', { headFront: ['脸'], mood: ['景', '景', '景 2'] }, { created: 3 }),
  ]);
  assert.deepEqual(pictures(page, lib), ['借用:脸', '造型 1:脸']);
  assert.deepEqual(pictures(page, lib, 'mood'), ['借用:景', '借用:景 2'], '同一套里重复的图也只显示一次');
  assert.deepEqual(page.json('existingHeads(lib.looks.filter((l) => l.asset === "甲")).map((l) => l.id)', { lib }), ['造型 1']);
});

test('我的资产：我创建的列全部造型，别人的只列我上传的，两张主图都有才不建议补', () => {
  const page = load();
  const lib = library([asset('我的'), asset('同事的', { owner: 'b', updated: 9 }), asset('无关的', { owner: 'b' })], [
    look('全', '我的', { headFront: ['1'], mood: ['2'] }), look('缺', '我的', { mood: ['3'] }, { owner: 'b' }),
    look('他的', '同事的', { mood: ['4'] }, { owner: 'b' }), look('我补的', '同事的', { headFront: ['5'] }),
    look('他的 2', '无关的', { mood: ['6'] }, { owner: 'b' }),
  ]);
  assert.deepEqual(page.json('myAssets(lib).map((x) => [x.a.id, x.owner, x.looks.map((l) => l.id), x.suggest.map((s) => [s.look.id, s.slots])])', { lib }), [
    ['同事的', false, ['我补的'], [['我补的', ['mood']]]],
    ['我的', true, ['全', '缺'], [['缺', ['headFront']]]],
  ]);
});

test('我下载的：不是自己的、存在本机的；管理员的电脑自动存着全部，不列', () => {
  const page = load();
  const far = { owner: 'b', mine: false, auto: false };
  const lib = library([asset('自己的'), asset('旧的', { ...far, local: 'part' }), asset('留着', { ...far, updated: 9 }), asset('没存', { ...far, local: '' })], []);
  assert.deepEqual(page.json('savedAssets(lib).map((a) => a.id)', { lib }), ['留着', '旧的']);
  lib.me.admin = true;
  assert.deepEqual(page.json('savedAssets(lib).map((a) => a.id)', { lib }), []);
});

test('主按钮跟着本机的情况变', () => {
  const page = load();
  const state = (more) => page.run('keepState(a)', { a: asset('甲', { local: '', auto: false, ...more }) });
  assert.equal(state({}), 'none');
  assert.equal(state({ auto: true }), 'soon');
  assert.equal(state({ job: { got: 1, total: 2 } }), 'busy');
  assert.equal(state({ job: { got: 1, total: 2, error: '不在线' } }), 'error');
  assert.equal(state({ local: 'saved' }), 'saved');
  assert.equal(state({ local: 'part' }), 'part');
  assert.equal(state({ local: 'old' }), 'old');
  assert.equal(state({ local: 'old', auto: true }), 'soon');
  assert.equal(state({ local: 'leaving' }), 'leaving');
  const drop = (more, admin) => page.run('canDropLocal(a, admin)', { a: asset('甲', more), admin });
  assert.equal(drop({}, false), true);
  assert.equal(drop({}, true), false, '管理员的电脑是最后的备份');
  assert.equal(drop({ local: 'part' }, false), true);
  assert.equal(drop({ local: '' }, false), false);
});

test('头部正视图和氛围图至少留一张', () => {
  const page = load();
  const rule = (files, slot) => page.run('clearRule(files, slot)', { files: slots(files), slot });
  assert.equal(rule({ headFront: ['1'] }, 'headFront'), 'blocked');
  assert.equal(rule({ headFront: ['1'], mood: ['2'] }, 'headFront'), 'confirm');
  assert.equal(rule({ headFront: ['1'], mood: ['2'] }, 'mood'), 'confirm');
  assert.equal(rule({ mood: ['1', '2'] }, 'mood'), 'free');
  assert.equal(rule({ mood: ['1'], bodyTurn: ['2'] }, 'bodyTurn'), 'free');
});

test('按文件名猜图位', () => {
  const page = load();
  const guess = (name) => page.run('guessSlot(name)', { name });
  for (const [name, want] of [['林晚_头部三视图.png', 'headTurn'], ['头部正视图.jpg', 'headFront'], ['全身三视图.png', 'bodyTurn'], ['林晚_头部多视图.png', 'headTurn'], ['全身多视图.jpg', 'bodyTurn'], ['full_body.webp', 'bodyTurn'], ['氛围图2.png', 'mood'], ['头部场景.png', 'mood'], ['IMG_01.png', null]]) assert.equal(guess(name), want, name);
});

// plan 按 “资产/造型/文件” 的写法造一批文件
const plan = (page, paths) => page.run('planBatch(list)', { list: paths.map((p) => ({ path: p.split('/'), file: { name: p.split('/').at(-1), size: 10 } })) });
const shape = ({ items }) => JSON.parse(JSON.stringify(items.map((x) => [x.name, x.looks.map((l) => [l.name, Object.fromEntries(l.pics.map((p) => [p.file.name, p.slot]))]), x.voices.length])));

test('批量上传：子文件夹是资产，再下一层是造型，图片按文件名归位', () => {
  const page = load();
  const got = plan(page, ['林晚/头部正视图.png', '林晚/头像.png', '林晚/全身.png', '林晚/声线.mp3', '林晚/红裙/IMG_2.png', '林晚/红裙/IMG_1.png', '林晚/红裙/氛围.png', '沈墨/a.JPG']);
  assert.deepEqual(shape(got), [
    ['林晚', [
      ['日常', { '头部正视图.png': 'headFront', '全身.png': 'bodyTurn', '头像.png': 'mood' }],
      ['红裙', { 'IMG_1.png': 'headFront', 'IMG_2.png': 'mood', '氛围.png': 'mood' }],
    ], 1],
    ['沈墨', [['日常', { 'a.JPG': 'headFront' }]], 0],
  ]);
});

test('批量上传：认得出头部时，认不出的不抢头部正视图', () => {
  const page = load();
  assert.deepEqual(shape(plan(page, ['甲/1.png', '甲/脸.png'])), [['甲', [['日常', { '脸.png': 'headFront', '1.png': 'mood' }]], 0]]);
});

test('批量上传：隐藏文件、其他类型和放错地方的跳过，数得出来', () => {
  const page = load();
  const got = plan(page, ['甲/头.png', '甲/.DS_Store', '.git/x.png', '甲/Thumbs.db', '甲/说明.txt', '散的.png', '甲/一/二/深.png']);
  assert.deepEqual(JSON.parse(JSON.stringify(got.skipped)), { hidden: 3, other: 1, loose: 1, deep: 1 });
  assert.equal(got.items.length, 1);
});

test('批量上传：有问题的标出来，重名的、缺主图的传不了', () => {
  const page = load();
  const check = (paths, edit = '') => {
    const { items } = plan(page, paths);
    return page.json(`(() => { const x = items[0]; ${edit}; return checkItem(x, x.name === '老资产', new Map([['重名', 2]])); })()`, { items });
  };
  assert.deepEqual(check(['甲/头.png']), { block: [], warn: [] });
  assert.deepEqual(check(['老资产/头.png']), { block: ['资产名已被使用'], warn: [] });
  assert.deepEqual(check(['重名/头.png']), { block: ['这批里有重名的'], warn: [] });
  assert.deepEqual(check(['甲/全身.png']).block, ['缺头部正视图和氛围图']);
  assert.deepEqual(check(['甲/头.png', '甲/红裙/全身.png']).block, ['造型「红裙」缺头部正视图和氛围图']);
  assert.deepEqual(check(['甲/头.png', '甲/红裙/全身.png'], "x.looks[1].pics[0].slot = 'skip'").block, [], '整套都不传就不算问题');
  assert.deepEqual(check(['甲/声线.wav']).block, ['没有图片']);
  assert.deepEqual(check([`${'长'.repeat(61)}/头.png`]).block, ['资产名最多 60 个字，现在 61 个']);
  assert.deepEqual(check(['甲/头.png'], "x.name = ' '").block, ['没有资产名']);
  assert.deepEqual(check(['甲/头.png', ...Array.from({ length: 11 }, (_, i) => `甲/${i}.mp3`)]).block, ['有 11 段音频，最多 10 段']);
});

test('随机起名：对应性别的英文名，不和库里的重复，别人在等的也避开', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('a', { name: 'Clara' }), asset('b', { name: 'nora-1' }), asset('c', { name: 'Ada' })], []) });
  const [f, m] = page.json('[FEMALE_NAMES, MALE_NAMES]');
  assert.ok(f.length >= 500 && m.length >= 500, `${f.length} ${m.length}`);
  assert.equal(new Set([...f, ...m]).size, f.length + m.length, '男女的名字不能重复');
  assert.ok([...f, ...m].every((n) => /^[A-Z][a-z]+$/.test(n)));
  const rolled = (gender, except = []) => page.json('Array.from({ length: 4000 }, () => rollName(gender, except))', { gender, except });
  const women = rolled('女', ['Emma']);
  assert.ok(women.every((n) => f.includes(n) && !['Clara', 'Nora', 'Emma'].includes(n)));
  assert.ok(!women.includes('Ada'));
  assert.ok(rolled('男').every((n) => m.includes(n)));
  for (const gender of ['', '非人']) { const any = rolled(gender); assert.ok(any.some((n) => f.includes(n)) && any.some((n) => m.includes(n))); }
  assert.equal(page.run('rollName("女", FEMALE_NAMES)'), '', '用完了');
});

test('重名：能请别人让出来，自己的直接改，已经有 -1 的只能换', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('a', { name: 'Clara', owner: 'b', ownerName: '阿哲' }), asset('m', { name: 'Mia' }), asset('n', { name: 'Nora', owner: 'b' }), asset('n1', { name: 'Nora-1', owner: 'c' })], [look('l', 'a', { headFront: ['h'] })]) });
  const use = (name, self = '') => page.json('(() => { const u = nameUse(name, self); return u && [u.a.id, u.mine, u.ask]; })()', { name, self });
  assert.deepEqual(use(' clara '), ['a', false, true]);
  assert.equal(use('clara', 'a'), null, '不和自己比');
  assert.equal(use('Zoe'), null);
  assert.deepEqual(use('Mia'), ['m', true, false]);
  assert.deepEqual(use('Nora'), ['n', false, false]);
  assert.deepEqual(use('nora-1'), ['n1', false, false]);
  const [ask, asked, sent, changed] = page.json(`(() => {
    const f = nameField({ paint() {} }), input = { value: '' }, out = [];
    f.typed('clara'); out.push(f.note());
    f.ask(input); out.push([input.value, f.problem(), f.note()]); out.push(f.body());
    f.typed('clara-12'); out.push(f.body());
    return out;
  })()`);
  assert.match(ask, /阿哲 的资产已经用了这个名字[\s\S]*data-act="ask-name"/);
  assert.match(ask, /href="#\/c\/AXXX" target="_blank"/);
  assert.equal(asked[0], 'clara-1');
  assert.equal(asked[1], false);
  assert.match(asked[2], /创建后会通知阿哲/);
  assert.deepEqual(sent, { name: 'clara', ask: true });
  assert.deepEqual(changed, { name: 'clara-12' }, '又改成别的，就不请了');
  assert.match(page.run("(() => { const f = nameField({ paint() {} }); f.typed('Nora'); return f.note(); })()"), /请换一个名字/);
  assert.match(page.run("(() => { const f = nameField({ paint() {} }); f.typed('Mia'); return f.note(); })()"), /data-act="rename-other" data-id="m"/);
});

test('通知：能处理的有按钮，看过的不再算新的', () => {
  const page = load();
  const notes = [{ id: '1', kind: 'ask', at: 1, name: 'Clara', asset: 'a', other: 'b', by: '<i>', new: true }, { id: '2', kind: 'given', at: 1, name: 'Mia', asset: 'a', other: 'b', by: '阿哲', new: false }];
  page.run('setState(lib)', { lib: library([asset('a', { name: 'Clara' }), asset('b', { name: 'Clara-1', owner: 'x' })], [], { notes }) });
  assert.match(page.run('notesBtn()'), /<b aria-label="1 条新的">1<\/b>/);
  const row = page.run('noteRow(S.notes[0])');
  assert.match(row, /&lt;i&gt; 想给自己的资产用「Clara」这个名字，能不能给你的那项换一个/);
  assert.match(row, /data-act="give-name" data-id="a"[\s\S]*data-act="keep-name" data-id="b"/);
  assert.doesNotMatch(page.run('noteRow(S.notes[1])'), /data-act/);
});

test('资产页的链接用四位编码，不分大小写，长编号也认', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { code: '7K3F' })], []) });
  for (const key of ['7K3F', '7k3f', '甲']) assert.equal(page.run('findAsset(S, key)?.id', { key }), '甲', key);
  assert.equal(page.run('findAsset(S, "ZZZZ")'), undefined);
  assert.equal(page.run('findAsset(S)'), undefined);
  assert.equal(page.run('assetLink(S.assets[0])'), '#/c/7K3F');
  assert.equal(page.run('assetLink(S.assets[0], { look: "l", image: "x" })'), '#/c/7K3F?look=l&amp;image=x');
});

test('评分最高：按每张图自己的分数排，没上榜的在最后；悬停只给参加评分的盖一层', () => {
  const page = load();
  const cell = (score, status = '正式') => ({ score, status });
  const lib = library([asset('甲'), asset('乙'), asset('丙', { gender: '非人' })], [
    look('a', '甲', { mood: ['m1', 'm2'] }, { created: 3, scores: { 'mood/m1': cell(4), 'mood/m2': cell(8, '暂定') } }),
    look('b', '乙', { mood: ['m3', 'm4'] }, { created: 2, scores: { 'mood/m3': cell(6) } }), look('c', '丙', { mood: ['m5'] }, { created: 1, rated: false })]);
  assert.deepEqual(page.json("galleryImages(catalog(lib, { ...blankFilters, sort: 'score' }, 'mood'), 'mood', 'score').pictures.map((p) => p.file.hash)", { lib }), ['m2', 'm3', 'm1', 'm4', 'm5']);
  page.run('setState(lib)', { lib });
  const mark = (id, hash) => page.run('scoreMark(S.lookById.get(id), "mood", { hash })', { id, hash });
  assert.match(mark('a', 'm1'), /<b>4\.00<\/b><\/div>/);
  assert.match(mark('a', 'm2'), /<b>8\.00<\/b><i class="trial"/);
  assert.match(mark('b', 'm4'), /评测中/);
  assert.equal(mark('c', 'm5'), '');
  assert.equal(page.run('lookScores(S.lookById.get("c"))'), '');
  assert.match(page.run('lookScores(S.lookById.get("a"))'), /氛围<i>评测中/);
  assert.doesNotMatch(page.run('lookScores(S.lookById.get("a"))'), /人像/);
});

test('资产页：造型从旧到新排，每套一张卡片，优先头部正视图，没有就用分数最高的氛围图', () => {
  const page = load('#/c/甲?look=c');
  const cell = (score) => ({ score, status: '正式' });
  page.run('setState(lib)', { lib: library([asset('甲')], [
    look('c', '甲', { headFront: ['h3'] }, { created: 3, name: '新的' }),
    look('a', '甲', { headFront: ['h1'], mood: ['m1', 'm2', 'm3'] }, { created: 1, name: '日常', scores: { 'mood/m1': cell(4), 'mood/m3': cell(7) } }),
    look('b', '甲', { mood: ['n1', 'n2', 'n3'] }, { created: 2, name: '晚宴', scores: { 'mood/n2': cell(6), 'mood/n3': cell(5) } })]) });
  assert.deepEqual(page.json("['a','b','c'].map((id) => lookPhoto(S.lookById.get(id))).map((p) => [p.slot, p.file.hash])"), [['headFront', 'h1'], ['mood', 'n2'], ['headFront', 'h3']]);
  const html = page.run('assetPage("甲")');
  assert.deepEqual([...html.matchAll(/class="look-card"[^>]*data-id="(\w)" aria-pressed="(\w+)"/g)].map((m) => m.slice(1)), [['a', 'false'], ['b', 'false'], ['c', 'true']], '新增的在最后');
  assert.equal((html.match(/<article /g) ?? []).length, 1);
  assert.match(html, /<article id="c"/);
  page.run("ui.route = resolveRoute('#/c/甲')");
  assert.match(page.run('assetPage("甲")'), /<article id="a"/, '没指定时看第一套');
});

test('列数滑杆：氛围图、头部图默认 5 列，2 到 9；全身图默认 3 列，2 到 5，各记各的', () => {
  const page = load();
  const list = () => page.run("gallery({ pictures: [] }, 'mood')");
  assert.match(list(), /<ul class="cards set" style="--cols:5">/);
  page.run("inputs.cols({ value: '7' })");
  assert.match(list(), /<ul class="cards set" style="--cols:7">/);
  assert.match(page.run('colsSlider()'), /type="range" min="2" max="9"/);
  const body = () => page.run("gallery({ pictures: [] }, 'bodyTurn')");
  assert.match(body(), /--cols:3"/);
  page.run("ui.mode = 'bodyTurn'");
  assert.match(page.run('colsSlider()'), /type="range" min="2" max="5"/);
  page.run("inputs.cols({ value: '4' })");
  assert.match(body(), /--cols:4"/);
  assert.match(list(), /--cols:7"/, '另外两种不跟着变');
  assert.match(page.run("gallery({ pictures: [] }, 'headFront')"), /--cols:7"/);
  page.run('localStorage = { getItem: (k) => ({ "library-cols": "8", "library-cols-body": "9" })[k] ?? null }');
  assert.deepEqual(page.json('savedCols()'), { body: 3, rest: 8, scene: 4 }, '超出范围的用默认的');
});

test('资产仓库先看氛围图，切换按钮写“氛围图”“头部图”“全身图”', () => {
  const page = load();
  assert.equal(page.run('ui.mode'), 'mood');
  assert.deepEqual([...page.run('modeSwitch()').matchAll(/aria-pressed="(\w+)"[^>]*data-mode="(\w+)"[^]*?<\/svg>([^<]+)</g)].map((m) => m.slice(1)), [['true', 'mood', '氛围图'], ['false', 'headFront', '头部图'], ['false', 'bodyTurn', '全身图']]);
});

test('两张图上下排：一样宽、保持比例、放得下', () => {
  const page = load();
  for (const [w, h, a, b] of [[390, 640, 0.75, 0.75], [1400, 600, 0.75, 0.75], [342, 660, 1.78, 0.6], [900, 500, 1.5, 1.78], [342, 700, 3, 3]]) {
    const [x, y] = page.json('fitPair(w, h, 12, a, b)', { w, h, a, b });
    assert.ok(x.w <= w && y.w <= w && x.h + y.h + 12 <= h, JSON.stringify([x, y]));
    assert.equal(x.w, y.w, '一样宽');
    assert.ok(Math.abs(x.w / x.h / a - 1) < 0.03 && Math.abs(y.w / y.h / b - 1) < 0.03, '比例不变');
    assert.ok(x.h + y.h + 12 > h - 4 || Math.max(x.w, y.w) > w - 2, '尽量放大');
  }
});

test('滑动像手里的扑克牌：越往外越倾斜、越往下沉，左右对称', () => {
  const page = load();
  const at = (x) => { const m = /translate\((-?[\d.]+)px, (-?[\d.]+)px\) rotate\((-?[\d.]+)rad\)/.exec(page.run('cardPose(x, 450)', { x })); return m.slice(1).map(Number); };
  assert.deepEqual(at(0), [0, 0, 0]);
  const [near, far] = [at(60), at(120)];
  assert.ok(far[1] > near[1] * 3 && near[1] > 0, '往下沉得越来越快');
  assert.ok(far[2] > near[2] && far[2] < 0.35, '倾斜');
  assert.deepEqual(at(-120), [-far[0], far[1], -far[2]]);
});

test('拖动松手：刚到三分之一不算，超过才算，最多算 120 像素', () => {
  const page = load();
  for (const [dx, width, want] of [[75, 225, null], [76, 225, 1], [-76, 225, 0], [120, 700, null], [130, 700, 1], [0, 300, null]]) assert.equal(page.run('judge(dx, width)', { dx, width }), want, `${dx} ${width}`);
});

test('榜单：各池分开；沿用同一个头部只占一行；氛围榜一套造型一行', () => {
  const page = load();
  const c = (rank) => ({ score: 9 - rank, status: '正式', rank, of: 3 });
  const lib = library([asset('甲'), asset('乙'), asset('男', { gender: '男' })], [
    look('a1', '甲', { headFront: ['h1'], mood: ['m1'] }, { created: 1, head: c(2), mood: c(1) }), look('a2', '甲', { headFront: ['h1'], mood: ['m2'] }, { created: 2, head: c(2), mood: c(3) }),
    look('b', '乙', { headFront: ['h2'] }, { created: 3, head: c(1) }), look('x', '男', { headFront: ['h3'] }, { head: c(1) }), look('gone', '甲', { headFront: ['h4'] }, { head: c(3), rated: false })]);
  page.run('setState(lib)', { lib });
  const rows = (kind) => page.json("rankRows(S.looks, S.byId, { kind, style: '写实', gender: '女' }, (l) => l).map((x) => [x.l.id, x.c.rank])", { kind });
  assert.deepEqual(rows('head'), [['b', 1], ['a1', 2]]);
  assert.deepEqual(rows('mood'), [['a1', 1], ['a2', 3]]);
});

test('随机顺序：同一次打开顺序不变，资料多了也不乱跳，换一次打开就不同', () => {
  const page = load();
  const make = (n) => library(Array.from({ length: n }, (_, i) => asset(`a${i}`)), Array.from({ length: n }, (_, i) => look(`l${i}`, `a${i}`, { headFront: [`h${i}`] }, { created: i })));
  const order = (n, seed) => page.json("galleryImages(catalog(lib, { ...blankFilters, sort: 'random' }, 'headFront'), 'headFront', 'random', seed).pictures.map((p) => p.file.hash)", { lib: make(n), seed });
  const first = order(40, 1);
  assert.deepEqual(order(40, 1), first);
  assert.deepEqual(order(60, 1).filter((h) => first.includes(h)), first, '新来的插进去，原来的先后不变');
  assert.notDeepEqual(order(40, 2), first);
  const tops = new Set(Array.from({ length: 200 }, (_, seed) => order(8, seed * 7919)[0]));
  assert.equal(tops.size, 8, '每张都有机会排在最前');
});

test('批量上传：单张的图位已经有图时两张对换', () => {
  const page = load();
  const [x] = plan(page, ['甲/头.png', '甲/全身.png', '甲/氛围.png']).items;
  const move = (name, slot) => page.json('(() => { const l = x.looks[0]; moveSlot(l, l.pics.find((p) => p.file.name === name).key, slot); return Object.fromEntries(l.pics.map((p) => [p.file.name, p.slot])); })()', { x, name, slot });
  assert.deepEqual(move('全身.png', 'headFront'), { '头.png': 'bodyTurn', '全身.png': 'headFront', '氛围.png': 'mood' });
  assert.deepEqual(move('头.png', 'mood'), { '头.png': 'mood', '全身.png': 'headFront', '氛围.png': 'mood' });
});

test('重名的人带上设备码，自己写明是我', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], [], { people: [{ id: 'me', name: '小林', code: 'AAAA-0001' }, { id: 'b', name: '小林', code: 'BBBB-0002' }, { id: 'c', name: '阿哲', code: 'CCCC-0003' }] }) });
  assert.equal(page.run("who('me', '')"), '小林（我）');
  assert.equal(page.run("who('b', '旧名字')"), '小林（BBBB）');
  assert.equal(page.run("who('c', '旧名字')"), '阿哲');
  assert.equal(page.run("who('没见过', '旧名字')"), '旧名字');
});

test('用户填的内容都转义，不会变成网页', () => {
  const page = load();
  const bad = '<img src=x onerror=alert(1)>"\'';
  const lib = library([asset('a-1', { name: bad, tags: [bad], gender: bad, style: bad, ownerName: bad, projects: ['p1'], voices: [{ ...file('v'), name: bad }], holders: [{ id: 'c', name: bad, current: true, online: true }], job: { got: 0, total: 1, error: bad } })],
    [look('l-1', 'a-1', { headFront: ['1'], mood: ['2'] }, { name: bad, tags: [bad], ownerName: bad, score: 4, ratings: 1 })],
    { projects: [{ ref: 'p1', name: bad, pid: 'x', people: [bad] }], people: [{ id: 'me', name: bad, code: bad, online: true }], home: bad, error: bad });
  lib.me = { id: 'me', name: bad, code: bad, admin: true };
  page.run('setState(lib)', { lib });
  for (const hash of ['#/', '#/?project=p1', '#/c/a-1?look=l-1', '#/projects', '#/projects/p1', '#/mine']) {
    const html = page.run('ui.route = resolveRoute(hash); workspace()', { hash });
    assert.ok(html.includes('&lt;img src=x'), hash);
    assert.doesNotMatch(html, /<img src=x/, hash);
  }
  const rows = page.run("Object.assign(batch, planBatch([{ path: [bad, bad, 'x'], file: { name: `${bad}.png`, size: 1 } }])); checkBatch(); batchPage() + batchRow(batch.items[0])", { bad, URL: { createObjectURL: () => 'blob:x' } });
  assert.ok(rows.includes('&lt;img src=x'));
  assert.doesNotMatch(rows, /<img src=x/);
});

test('页面没有内联脚本和内联事件，用到的图标都在', () => {
  const html = web('home.html');
  assert.doesNotMatch(html, /<script(?! src="\/static\/)/);
  const code = names.map(web).join('\n');
  assert.doesNotMatch(html + code, /\son(click|change|input|error|load|submit)\s*=\s*["']/);
  const icons = new Set([...html.matchAll(/symbol id="i-([a-z-]+)"/g)].map(([, name]) => name));
  for (const [, name] of code.matchAll(/\b(?:ico|btn)\('([a-z-]+)'/g)) assert.ok(icons.has(name), name);
});

test('批量上传：拖一个文件夹进来当作选中的，一次拖几个时每个是一项资产', async () => {
  const page = load();
  const leaf = (name) => ({ isFile: true, name, file: (ok) => ok({ name, size: 1 }) });
  const folder = (name, list) => ({ name, createReader() {
    const left = [...list];
    return { readEntries: (ok) => ok(left.splice(0, 2)) }; // 浏览器一次只给一部分
  } });
  const drop = async (...entries) => {
    await page.run('dropFolders(null, data)', { data: { items: entries.map((e) => ({ webkitGetAsEntry: () => e })) } });
    return page.json('batch.items.map((x) => [x.name, x.looks.map((l) => [l.name, l.pics.length])])');
  };
  const lin = folder('林晚', [leaf('头.png'), leaf('a.png'), leaf('b.png'), folder('红裙', [leaf('c.png')])]);
  assert.deepEqual(await drop(folder('全部', [lin, folder('沈墨', [leaf('d.png')])])), [['林晚', [['日常', 3], ['红裙', 1]]], ['沈墨', [['日常', 1]]]]);
  assert.deepEqual(await drop(folder('林晚', [leaf('头.png')]), folder('沈墨', [leaf('d.png')])), [['林晚', [['日常', 1]]], ['沈墨', [['日常', 1]]]]);
  assert.deepEqual(await drop(leaf('头.png')), []);
  assert.match(page.run('batch.error'), /没有找到资产/);
});

// 用户点名要写清楚的几个按钮，不受两个字的限制
const LONGER = ['提个bug', '继续裁切', '并到上面', '选用资产', '手机评分', '分配创建人', '分配项目', '已下载', '下载其余', '下载本套'];
test('按钮都是图标加两个字，用户点名写清楚的除外', () => {
  const code = names.map(web).join('\n');
  const texts = [...code.matchAll(/\bbtn\([^,()]+, '([^']+)'/g), ...code.matchAll(/\b(?:okBtn|submitBtn)\(\w+, [^,]+, '([^']+)'/g)].map(([, text]) => text);
  assert.ok(texts.length > 40);
  for (const text of texts) if (!LONGER.includes(text)) assert.equal([...text].length, 2, text);
});

test('造型的先后不随程序返回的顺序变，同分的卡片刷新后不换位置', () => {
  const page = load();
  const looks = ['b', 'a', 'c'].map((id, i) => look(id, '甲', { headFront: [id] }, { created: i === 2 ? 5 : 1 }));
  const order = (list) => page.json("setState(lib); [catalog(S, { ...blankFilters, sort: 'score' }, 'headFront').looks.map((l) => l.id), S.looksOf('甲').map((l) => l.id)]", { lib: library([asset('甲')], list) });
  assert.deepEqual(order([...looks]), [['c', 'a', 'b'], ['b', 'a', 'c']]);
  assert.deepEqual(order([...looks].reverse()), [['c', 'a', 'b'], ['b', 'a', 'c']]);
});

test('只有氛围图的资产，在看头部正视图时说明还有几项', () => {
  const page = load();
  const lib = library([asset('a1'), asset('a2'), asset('a3', { projects: ['r1'] })], [
    look('l1', 'a1', { headFront: ['h1'] }), look('l2', 'a2', { headFront: ['h2'], mood: ['m2'] }), look('l3', 'a3', { mood: ['m3'] })]);
  const only = (mode, filters = {}) => page.json('onlyOther(lib, { ...blankFilters, ...filters }, mode)', { lib, mode, filters });
  assert.equal(only('headFront'), 1);
  assert.equal(only('mood'), 1);
  assert.equal(only('headFront', { project: 'r1' }), 1);
  assert.equal(only('mood', { project: 'r1' }), 0);
});

test('下载按钮：存好写“已下载”，移上去变成“清理”，只清理本机的；造型也一样；管理员的电脑不能清理', () => {
  const page = load();
  const set = (more, looks, admin) => { const lib = library([asset('甲', { auto: false, ...more })], looks.map((local, i) => look(`l${i}`, '甲', { mood: [`m${i}`] }, { local })), { projects: [{ ref: 'r1', pid: '', name: '星<河>', people: [] }] }); lib.me.admin = admin; page.run('setState(lib)', { lib }); };
  const html = (more, admin = false, looks = ['saved']) => { set(more, looks, admin); return page.run("downloadBtn(S.byId.get('甲'))"); };
  assert.match(html({ local: '' }), /primary.*下载/s);
  assert.match(html({ local: '', job: { got: 45, total: 100 } }), /下载中 45%.*取消下载/s);
  assert.match(html({ local: '', job: { got: 0, total: 9, error: '断网' } }), /等待下载.*取消下载/s);
  assert.match(html({ local: 'saved' }), /class="btn swap".*data-act="drop-local".*title="清理本机保存的该资产.*已下载.*清理/s);
  assert.match(html({ local: 'part' }, false, ['saved', '', '']), /^<button[^>]*data-act="download"[^>]*还没有的 2 套[^>]*>.*下载其余<\/span><\/button>$/s);
  assert.match(html({ local: 'old' }), /更新/);
  for (const local of ['', 'part', 'old', 'saved']) assert.equal(html({ local }).match(/<button/g).length, 1, '同一时间只有一个按钮');
  assert.match(html({ local: 'saved', auto: true }, true), /disabled.*已下载/s); // 管理员那份是最后的备份
  assert.doesNotMatch(html({ local: 'saved', auto: true }, true), /drop-local/);
  assert.match(html({ local: '', auto: true, job: { got: 1, total: 2 } }), /disabled.*下载中 50%/s);
  const one = (local, more = {}, admin = false) => { set({ local: 'part', ...more }, [local, 'saved'], admin); return page.run("lookLocalBtn(S.byId.get('甲'), S.lookById.get('l0'))"); };
  assert.match(one('saved'), /data-act="drop-local" data-id="l0" title="清理本机保存的该造型.*已下载.*清理/s);
  assert.match(one(''), /data-act="download" data-id="l0" title="只把这套造型存到本机".*下载本套/s);
  assert.match(one('leaving'), /等待清理.*继续保留/s);
  assert.equal(one('', { job: { got: 1, total: 2 } }), '');
  assert.equal(one('saved', {}, true), '');
});

test('删除：创建人和管理员才有；项目正在用的资产，创建人不能删', () => {
  const page = load();
  const html = (more, admin = false) => { const lib = library([asset('甲', more)], [look('l1', '甲', { mood: ['m'] }, { canEdit: more.canEdit ?? true })], { projects: [{ ref: 'r1', pid: '', name: '星<河>', people: [] }] }); lib.me.admin = admin; page.run('setState(lib)', { lib }); return page.run("deleteBtn(S.byId.get('甲')) + lookCard(S.byId.get('甲'), S.lookById.get('l1'), '')"); };
  assert.match(html({}), /data-act="purge" data-id="甲"[^]*data-act="purge" data-id="甲" data-look="l1"/);
  assert.doesNotMatch(html({ canEdit: false }), /purge/);
  assert.match(html({ projects: ['r1'] }), /disabled title="项目「星&lt;河&gt;」正在用[^]*data-look="l1"/);
  assert.match(html({ projects: ['r1'] }, true), /data-act="purge" data-id="甲" title/);
});

test('存着的人写明完整还是部分；资产库里删除以后提醒下载过的人，选清理还是保留', () => {
  const page = load();
  const people = [{ id: 'a', name: '甲人', current: true, part: false, online: true }, { id: 'b', name: '乙人', current: true, part: true, online: false }, { id: 'c', name: '丙人', current: false, part: false, online: false }];
  page.run('setState(lib)', { lib: library([asset('甲', { holders: people })], [], { notes: [{ id: 'gone/x', kind: 'gone', at: 1, name: '资产「<b>」', asset: 'x', other: 'x', by: '小<林>', new: true }, { id: 'gone/l', kind: 'gone', at: 1, name: '造型「甲 / 红裙」', asset: '甲', other: 'l', by: '小林', new: true }] }) });
  assert.match(page.run("holdersPanel(S.byId.get('甲'))"), /甲人[^]*完整[^]*乙人[^]*部分[^]*丙人[^]*未更新[^]*只有一份完整的/);
  assert.match(page.run('banners()'), /你下载过的 2 项已经从资产库里删除[^]*data-act="notes"/);
  const note = page.run('noteRow(S.notes[0])');
  assert.match(note, /小&lt;林&gt; 从资产库里删除了资产「&lt;b&gt;」[^]*data-act="gone" data-clean="1" data-id="x"[^]*清理[^]*data-act="gone" data-id="x"[^]*保留/);
});

test('项目页一项资产一张卡，只写名称和造型数；没有头部正视图的用氛围图', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { name: '林<晚>', ownerName: '小林', projects: ['r1'] }), asset('乙', { projects: ['r1'] }), asset('丙')], [look('l1', '甲', { headFront: ['h1'], mood: ['m1'] }), look('l2', '甲', { headFront: ['h1'] }), look('l3', '乙', { mood: ['m2'] })], { projects: [{ ref: 'r1', pid: 'p1', name: '星河', people: [] }] }) });
  const html = page.run('projectPage(S.projects[0])');
  assert.equal(html.match(/<li /g).length, 2);
  assert.match(html, /2 项资产/);
  assert.match(html, /t-h1[\s\S]*林&lt;晚&gt;<\/b><small>2 套造型/);
  assert.doesNotMatch(html, /小林|上传人/);
  assert.match(html, /t-m2/);
  assert.doesNotMatch(html, /data-act="mode"/);
});

test('当前项目只列正在进行的，没人在做的留在筛选里', () => {
  const page = load();
  const projects = [{ ref: 'r1', pid: 'p1', active: true, name: '星河', people: [] }, { ref: 'r2', pid: '', active: true, name: '别人的', people: [] }, { ref: 'r3', pid: '', active: false, name: '做完的', people: [] }];
  const lib = library([asset('甲', { projects: ['r1', 'r3'] })], [], { projects });
  lib.me.admin = true;
  page.run('setState(lib)', { lib });
  const html = page.run('projectsPage()');
  assert.match(html, /星河/);
  assert.match(html, /别人的/);
  assert.doesNotMatch(html, /做完的/);
  assert.match(page.run('filtersPanel([])'), /当前项目[\s\S]*星河[\s\S]*别人的[\s\S]*其他项目[\s\S]*做完的/);
});

test('新建资产时项目从下拉里选，能选几个，可以不选', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], [], { projects: [{ ref: 'r1', pid: 'p1', active: true, name: '星河', people: [] }, { ref: 'r2', pid: 'p2', active: true, name: '牛<仔>裤', people: [] }] }) });
  assert.match(page.run('projectPicker([])'), /<span>选填<\/span>/);
  assert.match(page.run("projectPicker(['p1', 'p2'])"), /<span>星河、牛&lt;仔&gt;裤<\/span>/);
  page.run('setState(lib)', { lib: library([], []) });
  assert.match(page.run('projectPicker([])'), /暂无项目/);
});

test('只用浏览器来看的：能看能下载，没有任何能改的按钮', () => {
  const page = load();
  const lib = library([asset('甲', { name: '林晚', owner: '', ownerName: '小林', auto: false, local: '', projects: ['r1'] })], [look('l1', '甲', { headFront: ['h1'] }, { owner: '', canEdit: false })],
    { readonly: true, projects: [{ ref: 'r1', pid: '', active: true, name: '星河', people: [] }], people: [] });
  Object.assign(lib.me, { id: '', name: '', code: '' });
  Object.assign(lib.assets[0], { canEdit: false, mine: false });
  page.run('setState(lib)', { lib });
  assert.equal(page.run('startPage()'), ''); // 不问用户名
  const all = ['', 'c/甲', 'projects', 'mine', 'batch', 'logs', 'storage', 'rate', 'rating'].map((at) => page.run('ui.route = resolveRoute("#/" + at); workspace()', { at }));
  const acts = new Set(all.flatMap((html) => [...html.matchAll(/data-act="([^"]+)"/g)].map((m) => m[1])));
  for (const act of acts) assert.ok(['mode', 'filter-scene', 'filter-gender', 'filter-style', 'filter-tag', 'all-tags', 'clear-filters', 'leave-project', 'see-image', 'tap-slot', 'scores'].includes(act), act);
  assert.match(all[1], /href="\/api\/library\/download\/甲" download/);
  assert.match(all[1], /href="#\/\?project=r1"/);
  assert.match(all[1], /小林/);
  assert.doesNotMatch(all.join(''), /（我）|存着的人<|只看我的/);
  for (const html of all.slice(2)) assert.match(html, /没有这个页面/);
  assert.match(all[0], /href="\/install"/);
});

test('旧项目：选项目时单独一组，不在当前项目里，筛选里也单独一组', () => {
  const page = load();
  const projects = [{ ref: 'r1', pid: 'p1', active: true, name: '星河', people: [] }, { ref: 'old-1', pid: '', old: true, active: false, name: '旧<剧>', people: [] }];
  const lib = library([asset('甲', { projects: ['old-1'] })], [look('l1', '甲', { mood: ['m1'] })], { projects });
  lib.me.admin = true;
  page.run('setState(lib)', { lib });
  assert.match(page.run("projectPicker(['old-1'])"), /<span>旧&lt;剧&gt;<\/span>[\s\S]*当前项目[\s\S]*value="p1"[\s\S]*旧项目[\s\S]*value="old-1" checked/);
  assert.doesNotMatch(page.run('projectSelect([], false)'), /旧&lt;剧/); // 改不了这项资产的人，不能动它的旧项目
  assert.doesNotMatch(page.run('projectsPage()'), /旧&lt;剧/);
  assert.match(page.run('filtersPanel([])'), /label="旧项目"><option value="old-1"/);
  assert.match(page.run('ui.route = resolveRoute("#/batch"); ui.batchTab = "old"; oldPage()'), /旧&lt;剧&gt;[\s\S]*1 项资产/);
  assert.match(page.run('assetPage("甲")'), /href="#\/\?project=old-1"/);
  assert.deepEqual(page.json('projectsOf(S.byId.get("甲"))'), ['old-1']);
});

test('图位每格的宽按图片比例分，没有图的按常见比例占位', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲')], [look('l1', '甲', { headFront: ['h1'] })]) });
  page.run('S.lookById.get("l1").files.headFront[0].w = 900; S.lookById.get("l1").files.headFront[0].h = 1200; S.lookById.get("l1").files.mood = [{ hash: "m", thumb: "t", w: 1920, h: 1080 }]');
  const html = page.run('lookImages(S.byId.get("甲"), S.lookById.get("l1"), "")');
  assert.deepEqual([...html.matchAll(/--r:([\d.]+)/g)].map((m) => Number(m[1])), [0.75, 1.778], '空图位不显示');
  assert.doesNotMatch(html, /多视图|全身正视图/);
  assert.match(html, /<button type="button" class="shot" data-act="see-image"/, '点图片就打开窗口');
  assert.doesNotMatch(html, /查看|修改/, '没有遮罩和两个按钮');
  const card = () => page.run('lookCard(S.byId.get("甲"), S.lookById.get("l1"), "")');
  assert.match(card(), /data-act="fill-look"/, '空着的从「补图」加');
  assert.match(card(), /data-act="rename-look"/, '造型能改名');
  assert.deepEqual(page.json('emptySlots(S.lookById.get("l1")).map((s) => s.name)'), ['头部多视图', '全身图']);
  page.run('S.lookById.get("l1").canEdit = false');
  assert.doesNotMatch(card(), /data-act="fill-look"/, '不能改的人没有');
  assert.doesNotMatch(card(), /data-act="rename-look"/);
  page.run('Object.assign(S.lookById.get("l1"), { canEdit: true, files: Object.fromEntries(SLOTS.map((x) => [x.key, [{ hash: x.key, thumb: "t", w: 1, h: 1 }]])) })');
  assert.doesNotMatch(card(), /data-act="fill-look"/, '齐了就没有');
  page.run('S.lookById.get("l1").tags = ["礼服"]; S.lookById.get("l1").head = { score: 5.84, rank: 4, of: 12, status: "正式" }; S.lookById.get("l1").owner = "b"; S.lookById.get("l1").ownerName = "别人"');
  assert.match(card(), /look-name[^]*改名[^]*礼服[^]*look-score[^]*人像 <b>5\.84<\/b><\/span>[^]*<\/header>\s*<div class="strip/, '头部栏：名字和按钮、标签、分数，下面是图');
  assert.doesNotMatch(card(), /第 4|别人|上传于/, '不写名次和署名');
});

test('管理员的设置里多群通知和恢复文件，没有别的开关', () => {
  assert.match(web('lib-setup.js'), /S\.me\.admin \? adminCards\(/);
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  const cards = page.run("adminCards(true, '')");
  assert.match(cards, /群通知[^]*data-act="hook-test"[^]*管理员恢复文件[^]*data-act="key-export"/);
  assert.doesNotMatch(cards, /开放/);
});

test('“设置”两边用同一套卡片，资产库也能检查和换上新版本', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  const here = (update, more = {}) => page.run('here = next; seenVersion = "0.8.10"', { next: { version: '0.8.10', os: 'darwin', home: '/库', addrs: ['192.168.1.2'], toggles: { autostart: true, autostartSupported: true }, me: { id: 'me', name: '<小林>', code: 'AAAA-0001' }, update: { supported: true, ...update }, ...more } });
  here({ checked: 1, notes: [{ version: '0.8.10', groups: [{ title: '改进', items: ['<好用>'] }] }] });
  assert.match(page.run("homeCard('/库', 'data-act=\"open-local\" data-id=\"home\"') + userCard(here)"), /资产库文件夹[^]*data-id="home"[^]*用户名[^]*&lt;小林&gt;[^]*设备码[^]*AAAA-0001[^]*本机 IP[^]*192\.168\.1\.2[^]*程序版本/);
  const row = () => page.run("versionRow(here, () => '刚才', 'data-up')");
  assert.match(row(), /0\.8\.10[^]*已是最新（刚才 检查过）[^]*data-up="notes"[^]*data-up="check"/);
  assert.deepEqual(page.json('updateBanner()'), ['', '']);
  here({ error: '连不上 GitHub' });
  assert.match(row(), /连不上 GitHub/);
  here({ ready: true, latest: '0.8.11' });
  assert.match(row(), /新版本 0\.8\.11 已经下载好[^]*class="btn primary" data-up="apply"/);
  assert.match(page.run("updateBanner().join('')"), /新版本 0\.8\.11 已经下载好[^]*data-up="apply"[^]*data-up="later"/);
  page.run("updateLater = { ver: '0.8.11', until: Date.now() + 1000 }");
  assert.deepEqual(page.json('updateBanner()'), ['', ''], '点过“稍后”');
  here({}, { version: '0.8.11' });
  assert.match(page.run("updateBanner().join('')"), /已经更新到 0\.8\.11[^]*data-up="reload"/);
  assert.match(page.run("newsPages([{version:'1',groups:[{title:'<x>',items:['<y>']}]}])"), /&lt;x&gt;[^]*&lt;y&gt;/);
});

test('两个网页都载入共用的“设置”', () => {
  for (const file of ['home.html', 'index.html']) assert.match(web(file), /setup\.css[^]*setup\.js/, file);
});

test('标签胶囊：按空格、逗号自动分开，去重，最多 20 个；输入法选字时的空格不算', () => {
  const page = load();
  page.run("var box = tagBox(['校园'], () => {})");
  const type = (value, more = {}) => page.run('var el = { value }; box.inputs.tag(el, more); el.value', { value, more });
  const list = () => page.json('box.list');
  assert.equal(type('清冷'), '清冷', '还没打完');
  assert.equal(type('清冷 '), '');
  assert.equal(type('礼服，短发，银'), '银', '没打完的留着');
  assert.equal(type('校园,'), '', '重复的不再加');
  assert.equal(type('qing leng ', { isComposing: true }), 'qing leng ');
  assert.deepEqual(list(), ['校园', '清冷', '礼服', '短发']);
  assert.match(page.run('box.view()'), /class="tag-pill"[^>]*>清冷<button type="button" data-act="tag-x" data-tag="清冷"/);
  page.run("box.acts['tag-x']({ dataset: { tag: '清冷' }, closest: () => null })");
  page.run('box.back()');
  assert.deepEqual(list(), ['校园', '礼服']);
  assert.equal(page.run('box.changed()'), true);
  type(`${Array.from({ length: 30 }, (_, i) => `标签${i}`).join(' ')} `);
  assert.equal(list().length, 20);
  assert.deepEqual(page.json("(() => { const b = tagBox(['a'], () => {}); return b.take({ querySelector: () => ({ value: ' 没按空格的 ' }) }); })()"), ['a', '没按空格的']);
  assert.doesNotMatch(page.run("tagBox(['<b>'], () => {}).view()"), /<b>/);
});

test('默认随机顺序', () => {
  const page = load();
  assert.equal(page.run('ui.filters.sort'), 'random');
  assert.match(page.run('setState(lib); filtersPanel([])', { lib: library([], []) }), /value="random" selected>随机顺序/);
});

test('顶栏有“说明”“提个bug”“设置”，只用浏览器来看的没有', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  assert.match(page.run("topbar('')"), /data-act="help"[^]*说明[^]*data-act="bug"[^]*提个bug[^]*data-act="setup"/);
  page.run('setState(lib)', { lib: library([], [], { readonly: true }) });
  assert.doesNotMatch(page.run("topbar('')"), /data-act="(help|bug|setup)"/);
});

test('“说明”的每张卡片都有图标、标题和要指的按钮', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  const icons = new Set([...web('home.html').matchAll(/symbol id="i-([a-z-]+)"/g)].map(([, name]) => name));
  const topics = page.json('helpTopics()');
  assert.ok(topics.length >= 5);
  for (const t of topics) {
    assert.ok(icons.has(t.icon) && t.title && t.brief && t.steps.length, t.title);
    for (const s of t.steps) assert.ok(icons.has(s.icon) && s.at && s.title && s.html, s.title);
  }
});

test('项目挪了位置这类要告诉用户的话，资产库里也显示，用户的内容不当成网页', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], [], { notice: '项目「<b>星河」挪好了\n第二句' }) });
  assert.match(page.run('banners()'), /项目「&lt;b&gt;星河」挪好了<br>第二句[^]*data-act="notice-ok"/);
  page.run('setState(lib)', { lib: library([], []) });
  assert.doesNotMatch(page.run('banners()'), /notice-ok/);
});

test('提个bug：空的不发，没发出去时说明原因', async () => {
  const page = load();
  const say = async (answer) => page.run('fetch = async (url, o) => { asked = [url, JSON.parse(o.body)]; return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => answer, text: async () => JSON.stringify(answer) }; }; sendBug("点了没反应", "assets")', { answer });
  assert.match(await say({ sent: true }), /已发到 Lark 群/);
  assert.deepEqual(page.json('asked'), ['/api/bug', { text: '点了没反应', page: 'assets' }]);
  assert.match(await say({ sent: false, why: '管理员的电脑现在不在线' }), /已经记下，之后会自动发送：管理员的电脑现在不在线/);
  await assert.rejects(async () => page.run('sendBug("  ", "assets")'), /请写下遇到的问题/);
});

test('声线的名字和存在本机的文件一样，不写上传时的原名', () => {
  const page = load();
  const v = (hash, name) => ({ hash, name, mime: 'audio/mpeg', size: 1 });
  page.run('setState(lib)', { lib: library([asset('甲', { voices: [v('a', '录音 1.mp3'), v('b', '录音 2.mp3')], clips: ['甲_VOICE.mp3', '甲_VOICE2.mp3'] })], []) });
  const html = page.run('voicePanel(S.byId.get("甲"))');
  assert.match(html, /甲_VOICE\.mp3[^]*甲_VOICE2\.mp3/);
  assert.doesNotMatch(html, /录音/);
});

test('补图：空着的每种一格，都能点击和拖入，齐了就没有', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲')], [look('l1', '甲', { headFront: ['h1'], mood: ['m1'] })]) });
  page.run('let shown; openDialog = (o) => { shown = o; return { paint() {} }; }; fillDialog("l1")');
  const html = page.run('shown.view({})');
  assert.deepEqual([...html.matchAll(/data-drop="put" data-arg="(\w+)"/g)].map((m) => m[1]), ['headTurn', 'bodyTurn']);
  assert.equal(html.match(/点击或拖入/g).length, 2);
  page.run('Object.assign(S.lookById.get("l1").files, Object.fromEntries(SLOTS.map((x) => [x.key, [{ hash: x.key }]])))');
  assert.equal(page.run('shown.view({})'), '');
});

test('全身图：没有的不列，也不提醒少了几项；和另外两种一样有分数', () => {
  const page = load();
  const lib = library([asset('甲'), asset('乙')], [look('l1', '甲', { headFront: ['h1'], bodyTurn: ['b1'] }), look('l2', '乙', { mood: ['m1'], bodyFront: ['f1'] })]);
  assert.deepEqual(pictures(page, lib, 'bodyTurn'), ['l1:b1']);
  page.run('setState(lib); ui.mode = "bodyTurn"', { lib });
  assert.equal(page.run('onlyOther(S, ui.filters, "bodyTurn")'), 0);
  const html = page.run('libraryPage(catalog(S, ui.filters, ui.mode), { ...galleryImages(catalog(S, ui.filters, ui.mode), ui.mode), only: 0 })');
  assert.match(html, /氛围图<\/button>[^]*头部图<\/button>[^]*aria-pressed="true" data-act="mode" data-mode="bodyTurn"[^]*全身图/);
  assert.match(html, /全身图/);
  assert.match(html, /score-mark[^]*评测中/);
  assert.doesNotMatch(html, /还有/);
  page.run('ui.filters = { ...blankFilters, q: "没有这个" }');
  assert.match(page.run('libraryPage(catalog(S, ui.filters, ui.mode), { pictures: [], count: 0, only: 0 })'), /没有符合条件的全身图/);
});

test('收藏地址：引导和“说明”里都有能拖的链接；没装程序的人在顶部提示，点过不再出现', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  const steps = page.json('helpTopics().flatMap((t) => t.steps)').filter((s) => s.act);
  assert.equal(steps.length, 1);
  assert.match(steps[0].act.lead, /<a [^>]*href="http:\/\/MOREnMO\.local\/"/);
  const kept = new Map();
  const tip = () => page.run('siteTip()');
  page.run('localStorage = { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v) }; render = () => {}', { kept });
  assert.equal(tip(), '', '装了程序的在引导里说');
  page.run('setState(lib)', { lib: library([], [], { readonly: true }) });
  assert.match(tip(), /MOREnMO\.local[^]*\+D 收藏/);
  page.run("acts['site-kept']()");
  assert.equal(tip(), '');
});

test('全身分：造型卡片有这种图才多一行，明细和榜单里也有，几套用同一张只排一次', () => {
  const page = load();
  const cell = (score, rank) => ({ score, rank, of: 2, status: '正式' });
  const lib = library([asset('甲'), asset('乙')], [
    look('l1', '甲', { headFront: ['h1'], mood: ['m1'], bodyTurn: ['b1'] }, { head: cell(6, 1), body: cell(5.5, 1), scores: { 'bodyTurn/b1': { score: 5.5, status: '正式' } }, created: 1 }),
    look('l2', '甲', { headFront: ['h2'], bodyTurn: ['b1'] }, { body: cell(5.5, 1), created: 2 }),
    look('l3', '乙', { headFront: ['h3'], bodyTurn: ['b3'] }, { body: cell(4.5, 2) }),
    look('l4', '乙', { headFront: ['h4'] })]);
  page.run('setState(lib)', { lib });
  const scores = (id) => page.run('lookScores(S.lookById.get(id))', { id });
  assert.match(scores('l1'), /人像 <b>6\.00<\/b>[^]*氛围<i>评测中<\/i>[^]*全身 <b>5\.50<\/b>/);
  assert.doesNotMatch(scores('l4'), /全身|氛围/);
  page.run('let shown; openDialog = (o) => { shown = o; }; scoresDialog("l1")');
  assert.match(page.run('shown.view()'), /全身图[^]*5\.50/);
  assert.deepEqual(page.json('rankRows(S.looks, S.byId, { kind: "body", style: "写实", gender: "女" }, (l) => l).map((x) => x.l.id)'), ['l1', 'l3']);
  assert.match(page.run('rankPage([], "空", () => "", () => 1)'), /人像[^]*氛围[^]*全身/);
});

test('新建资产：中间是必填的和主图，「更多」在右边展开选填的，展开以后才能创建；左边能打开切图', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲')], [look('l1', '甲', { headFront: ['h1'] })]) });
  page.run('let shown; openDialog = (o) => { shown = o; return { paint() {}, el: { querySelector: () => null }, open: false }; }; createDialog(null)');
  const view = () => page.run('shown.view({ busy: false, error: "" })');
  assert.match(view(), /新建资产[^]*资产名[^]*造型名[^]*value="日常"[^]*性别[^]*画风[^]*头部正视图[^]*角色氛围图[^]*标签[^]*切图[^]*取消[^]*更多/);
  assert.doesNotMatch(view(), /所属项目|头部多视图|<span>创建<\/span>|cut-pane/);
  page.run('shown.acts.more()');
  assert.match(view(), /标签[^]*切图[^]*取消[^]*more-pane[^]*头部多视图[^]*声线[^]*全身图[^]*其他氛围图[^]*<span>创建<\/span>/);
  assert.doesNotMatch(view(), /data-act="more" title/, '展开以后按钮换成创建');
  page.run("shown.acts['cut-open']()");
  assert.match(view(), /^<section class="pane cut-pane"[^]*要切的图[^]*<form/, '切图在左边');
  page.run('createDialog("甲"); shown.acts.more()');
  assert.match(view(), /新增造型[^]*造型名[^]*沿用已有头部[^]*头部多视图[^]*批量选择[^]*全身图/);
  assert.doesNotMatch(view(), /全身正视图|全身多视图/, '去掉了');
  assert.doesNotMatch(view(), /声线/, '声线是资产的，不在造型里');
});

test('切图：找得到从头到尾的分界线和白边，纯色背景和半截的线不算', () => {
  const page = load();
  // 200 像素宽的一行：color(x, i) 是第 i 行第 x 个的灰度
  const find = (color) => page.json(`findDividers((i) => { const a = new Uint8ClampedArray(800); for (let x = 0; x < 200; x++) a.fill((${color})(x, i), x * 4, x * 4 + 3); return a; }, 200, 50)`);
  assert.deepEqual(find('(x) => (x < 90 ? 40 : 160)'), [{ a: 90, b: 90 }]);
  assert.deepEqual(find('(x) => (x >= 98 && x < 102 ? 255 : 120)'), [{ a: 98, b: 102 }], '白线算一条，裁的时候不要它');
  assert.deepEqual(find('(x) => (x < 60 ? 40 : x < 130 ? 160 : 90)'), [{ a: 60, b: 60 }, { a: 130, b: 130 }]);
  assert.deepEqual(find('() => 200'), []);
  assert.deepEqual(find('(x) => (x >= 100 && x < 103 ? 255 : 60)'), [{ a: 100, b: 103 }], '细线两边一个像素都不多丢');
  for (const w of [1, 2, 4, 5, 6]) assert.deepEqual(find(`(x) => (x >= 100 && x < ${100 + w} ? 255 : 60)`), [{ a: 100, b: 100 + w }], `${w} 像素的线`);
  assert.deepEqual(find('(x, i) => (x === 100 && i < 20 ? 0 : 200)'), [], '只有半截');
  assert.deepEqual(find('(x) => (x < 3 ? 0 : 200)'), [], '贴着边的不算');
  assert.deepEqual(find('(x) => 100 + x / 4'), [], '慢慢变的不算');
  const noise = '((x * 7919 + i * 104729 + x * i * 31) % 29)';
  assert.deepEqual(find(`(x, i) => 60 + ${noise}`), [], '画面本身的纹理不算');
  assert.deepEqual(find(`(x, i) => (x < 100 ? 20 : 150) + ${noise}`), [{ a: 100, b: 100 }], '有纹理的两张拼在一起，也找得到');
  assert.deepEqual(find(`(x, i) => (x >= 98 && x < 104 ? 255 : 60 + ${noise})`), [{ a: 98, b: 104 }]);
  assert.deepEqual(find('(x, i) => (x < 96 ? 30 : x < 101 ? (i * 5) % 200 : 220)').every((d) => d.a === d.b), true, '缝里有画面就不能丢');
});

test('切图：按线分成几行几列，每块的位置对得上原图，还能接着切其中一块', () => {
  const page = load();
  page.run('var root = newLeaf(0, 0, 1000, 800); root.lines.x.push({ at: 502, a: 500, b: 504 }); root.lines.y.push({ at: 300, a: 300, b: 300 }); splitLeaf(root)');
  const rects = () => page.json('leavesOf(root).map((l) => [l.x, l.y, l.w, l.h])');
  assert.deepEqual(rects(), [[0, 0, 500, 300], [504, 0, 496, 300], [0, 300, 500, 500], [504, 300, 496, 500]]);
  page.run('var one = leavesOf(root)[3]; one.lines.x.push({ at: 300, a: 300, b: 300 }, { at: 100, a: 100, b: 100 }); splitLeaf(one)');
  assert.deepEqual(rects().slice(3), [[504, 300, 100, 500], [604, 300, 200, 500], [804, 300, 196, 500]], '线不按先后，按位置排');
});

test('全身正视图去掉了：不让人放新的，以前放的照常显示，检查里提醒收拾', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲'), asset('乙')], [look('l1', '甲', { headFront: ['h1'], bodyFront: ['f1'] }), look('l2', '乙', { headFront: ['h2'], bodyFront: ['f2'], bodyTurn: ['b2'] })]) });
  assert.match(page.run('lookImages(S.byId.get("甲"), S.lookById.get("l1"))'), /全身正视图/);
  assert.deepEqual(page.json('doubts({ kinds: { f1: "body", f2: "collage" }, fine: [] }).map((x) => [x.l.id, x.slot, x.m.text, x.m.to])'), [['l1', 'bodyFront', '这个图位已经去掉', 'bodyTurn'], ['l2', 'bodyFront', '像是几张图拼在一起，请切开分别上传', '']]);
  assert.equal(page.json('doubts({ kinds: {}, fine: [] })')[1].m.to, '', '全身图里有图了，不对调');
  const slots = (names) => page.json('placeSlots(names.map((name) => ({ name })))', { names });
  assert.deepEqual(slots(['全身正视图.png', '全身多视图.png', '头部.png']), ['skip', 'bodyTurn', 'headFront'], '先用多视图，另一张不传，不混进氛围图');
  assert.deepEqual(slots(['A_日常_BODY.png', 'A_日常_BODY3.png', 'A_日常_HEAD.png', 'A_日常_HEAD3.png']), ['skip', 'bodyTurn', 'headFront', 'headTurn'], '认得出程序自己存的名字');
  assert.deepEqual(slots(['全身正视图.png']), ['bodyTurn']);
});

test('挪到：别的图位换过来，氛围图是添加，唯一的主图挪不走，去掉的图位不收图', () => {
  const page = load();
  const F = (o) => page.json('look("x", "a", o).files', { o, look });
  const after = (files, from, to, hash) => { const r = page.json('moved(files, from, to, hash)', { files: F(files), from, to, hash }); return Object.fromEntries(Object.entries(r).filter(([, v]) => v.length).map(([k, v]) => [k, v.map((f) => f.hash)])); };
  assert.deepEqual(after({ headFront: ['h'], headTurn: ['t'], mood: ['m'] }, 'headTurn', 'mood', 't'), { headFront: ['h'], mood: ['m', 't'] });
  assert.deepEqual(after({ headFront: ['h'], mood: ['m', 'n', 'o'] }, 'mood', 'headFront', 'n'), { headFront: ['n'], mood: ['m', 'h', 'o'] }, '只动这一张，别的氛围图留着');
  assert.deepEqual(after({ headFront: ['h'], mood: ['m', 'n'] }, 'mood', 'bodyTurn', 'm'), { headFront: ['h'], bodyTurn: ['m'], mood: ['n'] });
  const can = (files, from, hash) => page.json('moveChoices(files, from, hash).map((c) => [c.key, !!c.why])', { files: F(files), from, hash });
  assert.deepEqual(can({ headFront: ['h'] }, 'headFront', 'h'), [['headTurn', true], ['bodyTurn', true], ['mood', false]], '唯一的主图只能挪去氛围图');
  assert.deepEqual(can({ headFront: ['h'], bodyFront: ['f'], bodyTurn: ['b'] }, 'bodyFront', 'f'), [['headFront', true], ['headTurn', false], ['bodyTurn', true], ['mood', false]], '去掉的图位不收图，所以不对调');
});

test('挪到另一套造型、另一个变体：两套一起改；那边有图就换过来，原来那套不能没有主图', async () => {
  const page = load();
  const F = (o) => page.json('look("x", "a", o).files', { o, look });
  const across = (a, from, hash, b, to) => page.json('movedAcross(a, from, hash, b, to)', { a: F(a), from, hash, b: F(b), to }).map((r) => Object.fromEntries(Object.entries(r).filter(([, v]) => v.length).map(([k, v]) => [k, v.map((f) => f.hash)])));
  assert.deepEqual(across({ headFront: ['h'], mood: ['m', 'n'] }, 'mood', 'm', { headFront: ['x'], mood: ['y'] }, 'mood'), [{ headFront: ['h'], mood: ['n'] }, { headFront: ['x'], mood: ['y', 'm'] }]);
  assert.deepEqual(across({ headFront: ['h'], mood: ['m', 'n'] }, 'mood', 'm', { headFront: ['x'] }, 'headFront'), [{ headFront: ['h'], mood: ['x', 'n'] }, { headFront: ['m'] }], '那边的换过来');
  const can = (a, from, hash, b) => page.json('moveChoices(a, from, hash, b).map((c) => [c.key, c.why])', { a: F(a), from, hash, b: F(b) });
  assert.deepEqual(can({ headFront: ['h'] }, 'headFront', 'h', { headFront: ['x'], mood: ['h'] }).map(([k, w]) => [k, w.slice(0, 5)]), [['headFront', ''], ['headTurn', '原来那套只'], ['bodyTurn', '原来那套只'], ['mood', '那里已经有']], '对调的可以');
  // 场景
  const lib = library([scene('走廊'), scene('码头')], [look('s1', '走廊', { mood: ['a', 'b'] }, { name: '白天' }), look('s2', '走廊', { mood: ['c'] }, { name: '夜晚', created: 2 }), look('s3', '走廊', { mood: ['d'] }, { name: '别人的', canEdit: false }), look('p1', '码头', { mood: ['e'] })]);
  page.run('setState(lib)', { lib });
  viewer(page);
  const view = () => page.run('shown.view({ busy: false, error: "" })');
  page.run('imageDialog("s1", "a")');
  assert.match(view(), /data-act="move"/);
  page.run('imageDialog("p1", "e")');
  assert.doesNotMatch(view(), /data-act="move"/, '只有一个变体，没处可挪');
  page.run('moveDialog("s1", "a", (away) => { sent.push(away); })', { sent: [] });
  assert.match(view(), /夜晚[^]*1 张图/);
  assert.doesNotMatch(view(), /别人的|码头|头部|氛围图/);
  const sent = [];
  page.run('dialogs.push({ paint() {}, close() {}, async run(fn) { await fn(); return true; }, el: { contains: () => true } }); api = async (url, o) => { sent.push([url, JSON.parse(o.body).map((x) => [x.id, x.name, x.files.mood.map((f) => f.hash).join()])]); }; shown.acts.move({ dataset: { look: "s2", slot: "mood" } })', { sent });
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(JSON.parse(JSON.stringify(sent[0])), ['/api/library/looks-together', [['s2', '夜晚', 'c,a'], ['s1', '白天', 'b']]]);
  page.run('dialogs.pop(); moveDialog("s2", "c", () => {})');
  assert.match(view(), /disabled[^]*这个变体只有这一张/);
});

test('看大图时切图：图块按图位换上或者加上，原来那张可以拿掉，没有主图的存不了', () => {
  const page = load();
  const after = (files, put, gone = '') => { const r = page.json('afterCut(look("x", "a", files).files, put, gone)', { files, put, gone, look }); return Object.fromEntries(Object.entries(r).map(([k, v]) => [k, v.map((f) => f.hash)])); };
  const put = [{ slot: 'headFront', file: { hash: 'n1' } }, { slot: 'mood', file: { hash: 'n2' } }, { slot: 'mood', file: { hash: 'n2' } }];
  assert.deepEqual(after({ headFront: ['h'], bodyFront: ['b'], mood: ['m'] }, put), { headFront: ['n1'], headTurn: [], bodyFront: ['b'], bodyTurn: [], mood: ['m', 'n2'] });
  assert.deepEqual(after({ headFront: ['h'], mood: ['m', 'o'] }, [], 'm').mood, ['o'], '只拿掉切的那张');
  assert.equal(page.run('hasMain({ headFront: [], mood: [], bodyFront: [1] })'), false);
  assert.equal(page.run('hasMain({ headFront: [], mood: [1] })'), true);
});

test('认图：放对的、认不准的不提醒，不对的说该放哪，拼图请切开；氛围图只管拼图', () => {
  const page = load();
  const fit = (slot, kind) => page.json('misfit(slot, kind)', { slot, kind });
  for (const [slot, kind] of [['headFront', 'head'], ['headTurn', 'headTurn'], ['bodyFront', 'body'], ['bodyTurn', 'bodyTurn'], ['bodyTurn', 'body'], ['headFront', ''], ['mood', 'head'], ['mood', 'body'], ['mood', 'headTurn']]) assert.equal(fit(slot, kind), null, slot + kind);
  assert.deepEqual(fit('headFront', 'headTurn'), { text: '像是头部多视图', to: 'headTurn' });
  assert.deepEqual(fit('headFront', 'body'), { text: '像是全身图', to: 'bodyTurn' });
  assert.deepEqual(fit('bodyTurn', 'head'), { text: '像是单人头像', to: 'headFront' });
  for (const slot of ['headFront', 'mood']) assert.deepEqual(fit(slot, 'collage'), { text: '像是几张图拼在一起，请切开分别上传', to: '' });
});

test('检查：列出全库放得不像的，标过没错的、非人的不列；挪动时那边有图就对调', () => {
  const page = load();
  const kinds = { h1: 'head', h2: 'headTurn', t2: 'head', h3: 'body', n1: 'headTurn', x: 'collage', m: 'body', m2: 'collage', m3: 'collage' };
  page.run('setState(lib)', { lib: library([asset('甲'), asset('乙'), asset('鬼', { gender: '非人' })], [
    look('l1', '甲', { headFront: ['h1'] }), look('l2', '甲', { headFront: ['h2'], headTurn: ['t2'] }), look('l3', '乙', { headFront: ['h3'] }), look('l4', '鬼', { headFront: ['n1'] }), look('l5', '乙', { headFront: ['x'], mood: ['m', 'm2', 'm3'] })], { sight: true }) });
  page.run('Object.assign(check, { data })', { data: { can: true, left: 0, total: 6, kinds, fine: ['headFront/x'] } });
  assert.deepEqual(page.json('doubts(check.data).map((x) => [x.l.id, x.slot, x.m.to])'), [['l2', 'headFront', 'headTurn'], ['l2', 'headTurn', 'headFront'], ['l3', 'headFront', 'bodyTurn'], ['l5', 'mood', ''], ['l5', 'mood', '']]);
  const html = page.run('checkPage()');
  assert.match(html, /检查了 6 张图/);
  assert.equal(new Set(html.match(/<li data-key="[^"]+"/g)).size, 5, '一套造型的几张氛围图各列各的');
  assert.match(html, /像是头部多视图[^]*对调/);
  assert.equal(html.match(/data-act="cut-image"/g).length, 2, '拼图旁边能直接切');
  assert.match(html, /像是全身图[^]*先补一张头部正视图或氛围图"[^>]*disabled/, '唯一的主图不能挪走');
  const after = page.json('moved(S.lookById.get("l2").files, "headFront", "headTurn")');
  assert.deepEqual([after.headFront[0].hash, after.headTurn[0].hash], ['t2', 'h2']);
  page.run('check.data = { can: true, left: 0, total: 1, kinds: {}, fine: [] }');
  assert.match(page.run('checkPage()'), /没有发现放错的图/);
});

const scene = (id, over = {}) => asset(id, { scene: true, gender: '室内', ...over });

test('场景：和角色分开看，瀑布流和角色一样，每张图都单独出，筛选换成室内外，右上角没有三种图的切换', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { tags: ['冷'] }), scene('走廊', { tags: ['医院'] }), scene('码头', { gender: '室外' })], [
    look('l1', '甲', { headFront: ['h1'], mood: ['m1', 'm2'] }), look('s1', '走廊', { mood: ['a', 'a2', 'a3'] }, { name: '夜晚', tags: ['夜晚'] }), look('s2', '走廊', { mood: ['b'] }, { name: '白天', tags: ['白天'] }), look('s3', '码头', { mood: ['d'] })]) });
  const names = () => page.json('galleryImages(catalog(S, ui.filters, modeNow()), modeNow()).pictures.map((p) => p.file.hash)').sort();
  assert.deepEqual(names(), ['m1', 'm2'], '平时只有角色');
  const html = () => page.run('(() => { const d = catalog(S, ui.filters, modeNow()); return filtersPanel(d.tags) + libraryPage(d, { ...galleryImages(d, modeNow()), only: 0 }); })()');
  assert.match(html(), /只看我的[^]*class="switcher"[^]*角色[^]*场景[^]*性别[^]*画风[^]*氛围图[^]*头部图[^]*全身图/);
  page.run("ui.filters.sort = 'score'; ui.filters.gender = '女'; render = () => {}; scrollTo = () => {}; acts['filter-scene']({ dataset: { value: '1' } })");
  assert.deepEqual(names(), ['a', 'a2', 'a3', 'b', 'd'], '每张图都单独出');
  assert.match(html(), /室内外[^]*室内[^]*室外[^]*画风[^]*医院[^]*2 个场景 · 5 张图[^]*data-act="new-scene"[^]*look=s1/);
  assert.doesNotMatch(html(), /性别|头部图|全身图|评分最高|>冷</);
  page.run("setFilters({ tag: '夜晚' })");
  assert.deepEqual(names(), ['a', 'a2', 'a3'], '靠标签找到那个变体');
  page.run("acts['clear-filters']()");
  assert.equal(page.run('ui.filters.scene'), true, '重置筛选，还在场景里');
  assert.equal(page.json('onlyOther(S, ui.filters, "mood")'), 0);
  assert.equal(page.run('nameHolder("走廊", "")'), undefined, '场景不占角色的名字');
});

const viewer = (page) => page.run('let shown; openDialog = (o) => { shown = o; return { ...o, paint() {}, close() {}, async run(fn) { await fn(); return true; }, el: { querySelector: () => null, style: { setProperty() {} } } }; }');
test('场景页：和角色的一样，下面是变体；点开看全部图和提示词；能编辑、加图，同名的能合并', () => {
  const page = load();
  const lib = library([scene('走廊', { tags: ['医院'] }), scene('走廊2', { name: '走廊', tags: ['医院', '旧楼'] })], [look('s1', '走廊', { mood: ['a', 'b'] }, { name: '白天', tags: ['晴天'], prompt: 'A hallway', promptZh: '一条走廊', rated: false }),
    look('s3', '走廊', { mood: ['d'] }, { name: '夜晚', created: 2, rated: false }), look('s2', '走廊2', { mood: ['c'] }, { name: '默认' })], { describe: true });
  page.run('setState(lib)', { lib });
  const html = () => page.run('ui.route = { parts: ["c", "走廊"], query: new Map() }; assetPage("走廊")');
  assert.match(html(), /走廊[^]*室内[^]*写实[^]*医院[^]*编辑[^]*删除[^]*2 个变体[^]*新增[^]*白天[^]*夜晚[^]*class="look variant"[^]*白天[^]*编辑[^]*加图[^]*删除[^]*晴天[^]*提示词[^]*一条走廊[^]*同名的场景[^]*合并[^]*旧楼/);
  assert.doesNotMatch(html(), /声线|造型|补图|评测中|机位|改名|封面/);
  viewer(page);
  page.run('imageDialog("s1", "b")');
  const view = () => page.run('shown.view({ busy: false, error: "" })');
  assert.match(view(), /这个变体[^]*移除[^]*挪到[^]*添加[^]*替换/);
  assert.doesNotMatch(view(), /切图|机位|封面/);
  assert.equal(page.run('shown.title()'), '走廊 · 白天');
  page.run('acts["merge-scenes"]({ dataset: { id: "走廊" } })');
  assert.match(view(), /并进「走廊」[^]*aria-pressed="true"[^]*放进「白天」[^]*各算一个变体[^]*合并/);
  const sent = []; // 点「合并」提交的内容
  page.run('dialogs.push({ paint() {}, close() {}, async run(fn) { await fn(); return true; }, el: { contains: () => true } }); api = async (url, o) => { sent.push([url, o.body]); }; shown.acts.together({ dataset: { value: "" } }); shown.acts.merge({}); dialogs.pop()', { sent });
  assert.deepEqual(sent.map(([url, body]) => [url, JSON.parse(body)]), [['/api/library/merge/走廊', { ids: ['走廊2'], look: 's1', together: false }]]);
  page.run('acts["edit-asset"]({ dataset: { id: "走廊" } })');
  assert.match(view(), /场景名[^]*室内外[^]*画风[^]*标签[^]*识别[^]*所属项目/);
  assert.match(view(), /type="submit" class="btn primary"[^>]*disabled/, '没改过不用保存');
  page.run('shown.acts.trait({ dataset: { keyOf: "gender", value: "室外" } })');
  assert.doesNotMatch(view(), /type="submit" class="btn primary"[^>]*disabled/);
  page.run('variantEdit("s1")');
  assert.match(view(), /变体名[^]*白天[^]*标签[^]*识别[^]*提示词[^]*生成[^]*A hallway/);
  page.run('purgeDialog("走廊2", "s2")');
  assert.match(view(), /这一个变体[^]*整个场景/);
  lib.assets.forEach((a) => { a.canEdit = false; });
  lib.looks.forEach((l) => { l.canEdit = false; });
  page.run('setState(lib)', { lib });
  assert.doesNotMatch(html(), /加图|合并|data-act="purge"/, '不能改的人只能看，但能新增变体');
  assert.match(html(), /data-act="new-look"/);
});

test('变体没有封面：代表图每次进页面随机挑，停在页面上时不变；变体那一行和左边的大图都是', () => {
  const page = load();
  const pics = ['a', 'b', 'c', 'd', 'e', 'f'];
  page.run('setState(lib)', { lib: library([scene('走廊'), asset('甲')], [look('s1', '走廊', { mood: pics }), look('s2', '走廊', { mood: ['z'] }, { created: 2 }), look('l1', '甲', { mood: pics })]) });
  const row = () => page.run('lookPhoto(S.lookById.get("s1")).file.hash'), big = () => page.run('photoOf(S.looksOf("走廊")).file.hash');
  const seen = [new Set(), new Set()];
  for (let i = 0; i < 80; i++) {
    page.run('newVisit()');
    const at = [row(), big()];
    page.run('setState(lib)'); // 每隔几秒刷新一次资料
    assert.deepEqual([row(), big()], at);
    at.forEach((x, n) => seen[n].add(x));
  }
  assert.deepEqual([...seen[0]].sort(), pics);
  assert.ok(seen[1].size > 3);
  assert.equal(page.run('lookPhoto(S.lookById.get("l1")).file.hash'), 'a', '角色的不变');
});

test('识别的结果：变成名称、变体名、室内外、画风和标签，写错的不收；时间和光线的标签跟着变体走；角色的合成一串标签', () => {
  const page = load();
  const got = page.json('seenScene(r)', { r: { name: ['医院走廊'], place: ['室内'], style: ['写实'], site: ['医院'], time: ['夜晚'], mood: ['昏暗', '室内'], things: ['病床', '医院'] } });
  assert.deepEqual(got, { name: '医院走廊', gender: '室内', style: '写实', tags: ['医院', '夜晚', '昏暗', '病床'], variant: '夜晚', light: ['夜晚', '昏暗', '室内'] });
  assert.deepEqual(page.json('partTags(["医院", "雨天", "昏暗", "病床"], light)', { light: got.light }), { own: ['雨天', '昏暗'], all: ['医院', '病床'] });
  assert.deepEqual(page.json('seenScene(r)', { r: { place: ['水下'] } }), { name: '', gender: '', style: '', tags: [], variant: '', light: [] });
  assert.deepEqual(page.json('seenRole(r)', { r: { hair: ['短发'], wear: ['西装'], extra: [], feel: ['清冷', '短发'] } }), ['短发', '西装', '清冷']);
});

test('上传场景：每张一行，一行是一个变体；角度不同的并到一行，场景名一样的归到同一个场景', async () => {
  const page = load();
  page.run('setState(lib)', { lib: library([scene('天台', { tags: ['城市'] })], [look('s1', '天台', { mood: ['a'] }, { name: '白天' })], { describe: false }) });
  viewer(page);
  page.run('URL.createObjectURL = () => "blob:x"; URL.revokeObjectURL = () => {}; render = () => {}', {});
  page.run('sceneDialog(); shown.drops.file(["医院走廊.png", "码头.jpg", "天台.png"].map((name) => ({ name, type: "image/png", size: 5 })))');
  const view = () => page.run('shown.view({ busy: false, error: "" })');
  const row = (n) => ({ closest: () => ({ dataset: { row: view().match(/data-row="(\w+)"/g)[n].match(/"(\w+)"/)[1] } }) });
  const type = (n, key, value) => page.run('shown.inputs["row-text"](el)', { el: { ...row(n), value, dataset: { keyOf: key } } });
  const create = async () => { page.run('shown.forms.create()'); await new Promise((r) => setTimeout(r)); };
  assert.match(view(), /value="医院走廊"[^]*变体名[^]*室内[^]*室外[^]*写实[^]*非写实[^]*管理员的电脑不在线[^]*value="码头"[^]*并到上面[^]*value="天台"[^]*归到已有的「天台」[^]*每行是一个变体/);
  await create();
  assert.match(view(), /第 1 行还没选室内或室外/);
  type(1, 'name', '医院走廊');
  assert.match(view(), /归到上面的「医院走廊」/);
  for (const [k, v] of [['gender', '室内'], ['style', '写实']]) page.run('shown.acts["row-set"](el)', { el: { ...row(0), dataset: { keyOf: k, value: v } } });
  await create();
  assert.match(view(), /第 2 行的变体名「默认」和上面的一样[^]*并到上面/);
  type(1, 'variant', '夜晚');
  type(2, 'variant', '白天');
  await create();
  assert.match(view(), /第 3 行的变体名「白天」和「天台」里已有的一样/);
  page.run('shown.acts["row-up"](el)', { el: row(1) });
  assert.equal(view().match(/data-row=/g).length, 2);
  assert.match(view(), /医院走廊\.png[^]*码头\.jpg/, '两张并成一个变体');
  // 一次传同一个场景的两个变体：第二个归到刚建好的那个，这时网页上的资料还没刷新
  type(1, 'name', '医院走廊');
  type(1, 'variant', '夜晚');
  const sent = [];
  page.run('stageAll = async (list) => { list.forEach((p) => { p.done = { hash: p.file.name }; }); }; api = async (url, o) => { const b = JSON.parse(o.body); sent.push([url, b.name, b.asset ?? "", (b.look ?? b).files.mood.map((f) => f.hash).join()]); return { id: "新的" }; }; toast = () => {}', { sent });
  await create();
  await new Promise((r) => setTimeout(r, 20));
  assert.deepEqual(JSON.parse(JSON.stringify(sent)), [['/api/library/assets', '医院走廊', '', '医院走廊.png,码头.jpg'], ['/api/library/looks', '夜晚', '新的', '天台.png']]);
});

test('批量上传场景：一张图一个，子文件夹是一个场景，再下一层是变体，和角色的放法一样', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  const got = page.json('planScenes(list)', { list: ['医院走廊.png', '码头.jpg', '天台/2.png', '天台/1.png', '天台/夜晚/x.png', '天台/夜晚/深/x.png', '说明.txt', '.DS_Store'].map((p) => ({ path: p.split('/'), file: { name: p.split('/').at(-1), size: 10 } })) });
  assert.deepEqual(got.items.map((x) => [x.name, x.looks.map((l) => `${l.name} ${l.pics.length}`)]).sort(), [['医院走廊', ['默认 1']], ['天台', ['默认 2', '夜晚 1']], ['码头', ['默认 1']]].sort());
  assert.equal(got.items.find((x) => x.name === '天台').looks[0].pics[0].file.name, '1.png', '按文件名排');
  assert.deepEqual([got.skipped.hidden, got.skipped.other, got.skipped.deep], [1, 1, 1]);
  assert.deepEqual(page.json('checkItem(x, false, new Map())', { x: got.items[0] }).block, []);
  assert.match(page.json('checkItem(x, true, new Map())', { x: got.items[0] }).block[0], /已经有这个场景/);
});

test('资产页的分享：一行介绍加短链接', async () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { code: 'AB12' })], [look('l1', '甲', { headFront: ['h1'] })]) });
  assert.match(page.run('ui.route = { parts: ["c", "甲"], query: new Map() }; assetPage("甲")'), /data-act="share-asset"[^]*分享/);
  const got = [];
  page.run('toast = () => {}; globalThis.navigator = { clipboard: { writeText: async (t) => { got.push(t); } } }; acts["share-asset"]({ dataset: { id: "甲" } })', { got });
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(got, [`${page.run('S.me.name')}给你分享了「甲」：http://MOREnMO.local/AB12`]);
});

test('审片那边打开项目的资产页，用的是本机的项目编号，换成共用的标记', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { projects: ['r'] })], [look('l1', '甲', { headFront: ['h1'] })], { projects: [{ ref: 'r', pid: 'local1', name: '演示', people: [], active: true }] }) });
  assert.equal(page.run('refOf("local1")'), 'r');
  assert.equal(page.run('refOf("r")'), 'r');
  assert.equal(page.run('refOf()'), '');
  assert.equal(page.run('refOf("没有的")'), '没有的');
});

test('项目页分成角色和场景两块，选用资产时能切换', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([asset('甲', { projects: ['r'] }), scene('走廊', { projects: ['r'] }), scene('码头')], [look('l1', '甲', { headFront: ['h1'] }), look('s1', '走廊', { mood: ['a', 'b'] }), look('s2', '码头', { mood: ['d'] })], { projects: [{ ref: 'r', name: '剧', pid: 'p', active: true, people: [] }] }) });
  assert.match(page.run('projectPage(S.projects[0])'), /角色 <small class="dim">1<[^]*甲[^]*1 套造型[^]*场景 <small class="dim">1<[^]*走廊[^]*1 个变体/);
  page.run('let shown; openDialog = (o) => { shown = o; return o; }; pickAssets("r")');
  const view = () => page.run('shown.view({ busy: false, error: "" })');
  assert.match(view(), /aria-label="甲"/);
  assert.doesNotMatch(view(), /aria-label="码头"/);
  page.run('dialogs.push({ paint() {}, el: { contains: () => true, querySelector: () => ({}) } }); shown.acts["pick-kind"]({ dataset: { value: "1" } })');
  assert.match(view(), /aria-label="码头"[^]*已选 2 项/);
  assert.doesNotMatch(view(), /aria-label="甲"/);
});

test('大家的电脑：只在管理员的操作记录页，没更新的写明', () => {
  const page = load();
  page.run('setState(lib)', { lib: library([], []) });
  page.run("ui.logTab = 'devices'; fetched.devices.data = list", { list: [{ id: 'a', code: 'A', name: '小林', version: '0.9.5', os: 'macOS 27.2', arch: 'arm64', sees: true, online: true }, { id: 'b', code: 'B', name: '阿哲', version: '0.9.4', os: '', arch: '', sees: false, online: false }] });
  assert.match(page.run('logPage()'), /只有你看得到[^]*小林[^]*0\.9\.5[^]*macOS 27\.2，M 系列[^]*能[^]*在线[^]*阿哲[^]*0\.9\.4[^]*还没更新[^]*不在线/);
});
