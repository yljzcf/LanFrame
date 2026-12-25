'use strict';

// 与网页按同一顺序加载脚本。每个用例单独创建全局环境，只模拟用到的浏览器接口。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const web = (file) => fs.readFileSync(path.join(__dirname, '../web', file), 'utf8');
const scripts = [...web('index.html').matchAll(/<script src="\/static\/([^"]+)"><\/script>/g)]
  .map(([, filename]) => new vm.Script(web(filename), { filename }));

function load(storage = new Map()) {
  const elements = new Map();
  const output = {};
  const element = () => ({
    classList: { add() {}, remove() {}, toggle() {} }, style: {}, dataset: {}, listeners: {},
    hidden: true, paused: true, isConnected: true, value: '', innerHTML: '',
    addEventListener(type, cb) { this.listeners[type] = cb; },
    querySelectorAll: () => [], getContext: () => ({}), focus() {}, appendChild() {}, remove() {},
    click() { output.filename = this.download; },
  });
  const el = (key) => {
    if (!elements.has(key)) elements.set(key, element());
    return elements.get(key);
  };
  const browser = vm.createContext({
    document: { ...element(), createElement: element, querySelector: el, body: element() },
    window: element(), navigator: {}, HTMLVideoElement: class {}, ResizeObserver: class { observe() {} },
    localStorage: { getItem: (k) => storage.get(k), setItem: (k, v) => storage.set(k, v) },
    location: { hash: '', reload() { output.reload = true; } },
    setInterval() {}, setTimeout() {}, clearTimeout() {}, alert(msg) { throw Error(msg); },
    URLSearchParams, Blob, URL: { createObjectURL(blob) { output.blob = blob; return 'blob:test'; } },
    fetch: async () => { throw Error('未连接服务'); },
  });
  scripts.forEach((s) => s.runInContext(browser));
  const run = (s) => vm.runInContext(s, browser);
  run(`pid = '甲'; setState({ me: { id: 'me', name: '小甲' }, projects: [], perms: {},
    formats: { image: ['png'], audio: ['oga', 'opus'], video: ['mp4'] },
    project: { id: pid, name: '甲', peers: [{ id: 'b', name: '小乙', online: true,
      videos: [{ name: '片段.mp4', fp: 'fp', group: 'g', version: 1, kind: 'video' }] }] } });`);
  return { el, output, run };
}

test('文件大小、格式和文件名的版本后缀使用统一规则', () => {
  const { run } = load();
  assert.equal(run('fmtBytes(1024)'), '1 KB');
  assert.equal(run('kindOf("音乐.OPUS")'), 'audio');
  for (const name of ['预告_v02', '预告-ver3', '预告 Version 12', '预告']) {
    assert.equal(run(`baseName("${name}.mp4")`), '预告');
    assert.match(run(`withVersion("${name}", 5)`), /^预告[-_ ]v05$/);
  }
});

test('成员可以单独收起，切换项目和刷新后保留状态，播放器不受影响', () => {
  const storage = new Map();
  const { run, el } = load(storage);
  run("cur = { fp: 'fp', owner: 'b' }; renderVideos()");
  const list = el('#video-list');
  assert.match(list.innerHTML, /片段_v01/);
  assert.match(list.innerHTML, /data-vtool="share"/);
  const toggle = () => list.listeners.click({ target: { closest: () => ({ dataset: { groupOwner: 'b' } }) } });
  toggle();
  assert.doesNotMatch(list.innerHTML, /片段_v01/);
  assert.match(list.innerHTML, /data-group-owner="b"\s+aria-expanded="false"/);
  assert.match(list.innerHTML, /data-group-owner="me"\s+aria-expanded="true"/);
  assert.equal(run('cur.fp'), 'fp');
  assert.equal(run("collapsedFor('乙').has('b')"), false);
  assert.equal(load(storage).run("collapsedFor('甲').has('b')"), true);
  toggle();
  assert.match(list.innerHTML, /片段_v01/);
});

test('同名文件切换项目及并发请求乱序时，旧批注不能覆盖新批注', async () => {
  const { run } = load();
  run(`const requests = [];
    api = () => new Promise(r => requests.push(r));
    renderComments = drawOverlay = applyPendingFocus = readCurrentVideo = () => {};
    cur = {fp:'相同'}; const a = loadAnns(); pid = '乙'; const b = loadAnns(); const c = loadAnns();`);
  await run('requests[1]({version: 2}); b');
  assert.equal(run('annVersion'), 2); // 慢于轮询间隔时，仍应显示首个到达的结果
  await run('requests[2]({version: 3}); c');
  await run('requests[0]({version: 1}); a');
  assert.equal(run('annVersion'), 3);
  run('const d = loadAnns(), e = loadAnns()');
  await run('requests[4]({version: 5}); e');
  await run('requests[3]({version: 4}); d');
  assert.equal(run('annVersion'), 5);
});

test('导出期间切项目，截图、名称和帧率仍取原文件，已删除的引用不导出', async () => {
  const { run, output } = load();
  run(`cur = {name:'样片.mp4', kind:'video', version:1, fps:25};
    anns.items = [
      {id:'a',author:'me',created:1,history:[{}],content:{shot:'1.png',text:'调亮',frame:100,attachments:['2.png']}},
      {id:'b',author:'me',created:2,replyTo:'gone',quote:{text:'已删原文',author:'b'},content:{frame:100,text:'收到'}}
    ];
    let resume; const images = [];
    imageDataURL = (p,n) => { images.push(p + n); return n==='1.png' ? new Promise(r => resume=r) : 'ok'; };
    const task = exportAnnotations();
    pid = '乙'; cur = {name:'另一部.mp4',version:3,kind:'video',fps:50}; anns = {items:[]}; resume('ok');`);
  await run('task');
  assert.equal(run('images.join(",")'), '甲1.png,甲2.png');
  assert.match(output.filename, /^样片_v01_批注_/);
  const html = await output.blob.text();
  for (const s of ['00:00:04:00', '样片_v01', '调亮', '收到', '原批注已删除']) assert.ok(html.includes(s), s);
  assert.doesNotMatch(html, /已删原文|另一部/);
});

test('纯画笔、纯附件和收起的回复草稿都阻止更新后自动刷新', () => {
  const { run, output } = load();
  run(`seenVersion='0.7.3'; S.version='0.7.4'; editor={ strokes:[{}] }; renderUpdate();
    editor=null; replyDraft={ root:'a', text:'', atts:['img'] }; renderUpdate(); stashReply(); renderUpdate()`);
  assert.equal(output.reload, undefined);
  run('replyDrafts.clear(); renderUpdate()');
  assert.equal(output.reload, true);
});

test('邀请查找失败或服务暂停时只能重试，不会误建同名项目', async () => {
  for (const paused of [false, true]) {
    const { run, el } = load();
    run(`let now=100; Date.now=()=>now;
      api = async () => { now=30000; return { paused:${paused}, members:[] }; };
      pendingInvite={name:'邀请项目',code:'abcdef'}; openAdd()`);
    await new Promise(setImmediate);
    assert.match(el('#ad-found').innerHTML, paused ? /恢复服务/ : /暂时找不到/);
    assert.doesNotMatch(el('#ad-found').innerHTML, /ad-name/);
    assert.equal(el('#ad-ok').disabled, true);
    assert.match(el('#ad-find').innerHTML, /重新查找/);
  }
});
