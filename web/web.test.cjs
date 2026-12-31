'use strict';

// 与网页按同一顺序加载脚本。每个用例单独创建全局环境，只模拟用到的浏览器接口。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const web = (file) => fs.readFileSync(path.join(__dirname, file), 'utf8');
const scripts = [...web('index.html').matchAll(/<script src="\/static\/([^"]+)"><\/script>/g)]
  .map(([, filename]) => new vm.Script(web(filename), { filename }));

function load(storage = new Map(), session = new Map()) {
  const elements = new Map();
  const output = {};
  const classes = () => {
    const set = new Set();
    return { add: (c) => set.add(c), remove: (c) => set.delete(c), contains: (c) => set.has(c),
      toggle(c, on = !set.has(c)) { set[on ? 'add' : 'delete'](c); return on; } };
  };
  // listeners 里是最后登记的那个，fire 按登记顺序全部调用
  const element = () => ({
    classList: classes(), style: {}, dataset: {}, listeners: {}, handlers: [],
    hidden: true, paused: true, isConnected: true, value: '', innerHTML: '', textContent: '',
    addEventListener(type, cb, capture) { this.listeners[type] = cb; this.handlers.push({ type, cb, capture: !!capture }); },
    removeEventListener(type, cb) { this.handlers = this.handlers.filter((h) => h.type !== type || h.cb !== cb); },
    fire(type, e = {}, capture = false) { this.handlers.filter((h) => h.type === type && h.capture === capture).forEach((h) => h.cb({ type, target: this, preventDefault() {}, stopPropagation() {}, ...e })); },
    querySelector: () => null, querySelectorAll: () => [], closest: () => null, matches: () => false, contains: () => false,
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }),
    getContext: () => ({ clearRect() {}, drawImage() {}, fillRect() {}, strokeRect() {}, fillText() {}, save() {}, restore() {}, beginPath() {}, closePath() {}, stroke() {}, fill() {}, moveTo() {}, lineTo() {}, measureText: () => ({ width: 1 }) }),
    focus() {}, select() {}, setSelectionRange() {}, appendChild() {}, remove() {}, removeAttribute() {}, getAttribute: () => null, setAttribute() {}, scrollIntoView() {}, load() {},
    pause() { this.paused = true; }, click() { output.filename = this.download; },
  });
  const el = (key) => {
    if (!elements.has(key)) elements.set(key, element());
    return elements.get(key);
  };
  const browser = vm.createContext({
    document: { ...element(), createElement: element, querySelector: el, body: element(), hidden: false, hasFocus: () => true },
    window: element(), navigator: {}, HTMLVideoElement: class {}, ResizeObserver: class { observe() {} },
    sessionStorage: { getItem: (k) => session.get(k) ?? null, setItem: (k, v) => session.set(k, String(v)), removeItem: (k) => session.delete(k), key: (i) => [...session.keys()][i], get length() { return session.size; } },
    localStorage: { getItem: (k) => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k), key: (i) => [...storage.keys()][i], get length() { return storage.size; } },
    location: { hash: '', reload() { output.reload = true; } },
    setInterval() {}, setTimeout() {}, clearTimeout() {}, structuredClone, innerWidth: 1440, innerHeight: 790,
    URLSearchParams, Blob, atob, AbortController: globalThis.AbortController, URL: { createObjectURL(blob) { output.blob = blob; return 'blob:test'; } },
    fetch: async () => { throw Error('未连接服务'); },
  });
  scripts.forEach((s) => s.runInContext(browser));
  const run = (s) => vm.runInContext(s, browser);
  run(`pid = '甲'; setState({ me: { id: 'me', name: '小甲' }, projects: [], perms: {},
    formats: { image: ['png'], audio: ['oga', 'opus'], video: ['mp4'] },
    project: { id: pid, name: '甲', peers: [{ id: 'b', name: '小乙', online: true,
      videos: [{ name: '片段.mp4', fp: 'fp', group: 'g', version: 1, kind: 'video' }] }] } });`);
  return { el, output, run, session };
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
  run("S.peers[0].videos.push({fp:'fp2',name:'另一段.mp4',group:'g2',version:1});cur = { fp: 'fp', owner: 'b' }; renderVideos()");
  const list = el('#video-list');
  assert.match(list.innerHTML, /片段_v01/);
  assert.match(list.innerHTML, /data-vtool="share"/);
  const toggle = () => list.listeners.click({ target: { closest: () => ({ dataset: { groupOwner: 'b' } }) } });
  toggle();
  assert.match(list.innerHTML, /片段_v01/);
  assert.doesNotMatch(list.innerHTML, /另一段/);
  assert.match(list.innerHTML, /data-vtool="backup"/);
  assert.match(list.innerHTML, /data-vtool="export"/);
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

test('正在写批注、回复，或者草稿没能存进浏览器时，更新后不自动刷新；存好的草稿不挡，刷新后还在', () => {
  const storage = new Map();
  const { run, output, session } = load(storage);
  run(`seenVersion='0.7.3'; S.version='0.7.4'; editor={ strokes:[{}] }; renderUpdate();
    editor=null; replyDraft={ root:'a', text:'', atts:['img'] }; renderUpdate();
    const setItem=sessionStorage.setItem; sessionStorage.setItem=()=>{throw Error('存满了')}; stashReply(); renderUpdate()`);
  assert.equal(output.reload, undefined);
  run(`sessionStorage.setItem=setItem; takeReply('a',{}); stashReply(); renderUpdate()`);
  assert.equal(output.reload, true);
  assert.deepEqual([...load(storage, session).run("takeReply('a',{}); replyDraft.atts")], ['img']);
});

// picker 换掉选文件夹那一块：它要真的页面才画得出来
const picker = `mountPicker=()=>({path:'/片子',roots:[{path:'/片子',label:'片子'}]});`;

test('从邀请链接来的：找到邀请人才能加入，20 秒找不到就说原因、能重试；已经加入的直接进去', async () => {
  const { run, el } = load();
  run(`${picker} let now=100, found={members:[]}; const steps=[], sent=[]; Date.now=()=>now; checkFolder=async()=>true; setTimeout=(f)=>steps.push(f);
    refresh=async()=>{}; api=async(p,o)=>{ if(o) sent.push([p,JSON.parse(o.body)]); return p.endsWith('/find') ? found : {projects:[],mismatch:[],devices:0}; };
    S.addrs=['192.168.1.6']; pendingInvite={name:'邀请项目',code:'abcdef',addr:'192.168.1.5:28380',from:'小王'}; openInvite()`);
  await flush();
  assert.equal(run('modalKind'), 'invite');
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent[0])')), ['/api/projects/find', { code: 'abcdef', addr: '192.168.1.5:28380' }]);
  assert.match(el('#iv-state').innerHTML, /正在连接 小王/);
  assert.equal(el('#pf-ok').disabled, true);
  run('now+=20000; steps.splice(0).forEach(f=>f())');
  await flush();
  run('steps.splice(0).forEach(f=>f())');
  await flush();
  assert.match(el('#iv-state').innerHTML, /连不上 小王 的电脑[^]*data-pk="retry"/);
  assert.equal(el('#iv-ip').hidden, false);
  assert.equal(el('#pf-ok').disabled, true);
  // 邀请人用的是别的版本：说清楚该谁更新；附近别的人版本不同，和他没关系
  run(`near.mismatch=[{name:'老赵',version:'0.9.0',newer:true}]; near.devices=1; S.version='0.8.0'; renderPick()`);
  assert.match(el('#iv-state').innerHTML, /连不上 小王/);
  run(`near.mismatch[0].name='小王'; renderPick()`);
  assert.match(el('#iv-state').innerHTML, /小王 用的是新版本 0\.9\.0，你这台还是 0\.8\.0/);
  // 找到了
  run(`found={name:'改过的名字',members:['小王']}; seekInvite()`);
  await flush();
  assert.equal(el('#iv-name').textContent, '改过的名字');
  assert.equal(el('#pf-ok').disabled, false);
  el('#pk-nick').value = '小甲';
  el('#pf-new').checked = true;
  await run('submitForm()');
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent.find(([p])=>p==="/api/projects")[1])')), { code: 'abcdef', name: '改过的名字', dir: '/片子', newFolder: true, join: true });
  // 已经在里面
  run(`found={have:true,id:'甲',name:'甲',members:[]}; pendingInvite={name:'甲',code:'abcdef'}; openInvite()`);
  await flush();
  assert.equal(run('modalKind'), null);
  assert.match(el('#toast').textContent, /已经在项目「甲」里/);
});

test('打开网页直接进上次的项目，不用再选；没有项目、没填用户名时一定要选', () => {
  const kind = (prep) => { const { run } = load(); run(`${picker} S.projects=[{id:'甲',name:'甲'}]; ${prep}; greet()`); return run('modalKind'); };
  assert.equal(kind(''), null);
  assert.equal(kind("pendingLink={fp:'x'}"), null);
  assert.equal(kind('pendingInbox=true'), null);
  assert.equal(kind("pendingInbox=true; S.projects=[]; S.project=null"), 'pick');
  assert.equal(kind("S.me={...S.me,name:''}"), 'pick');
  assert.equal(kind('S.project=null; S.perms={need:true}'), null); // 先问完系统权限
  assert.equal(kind("S.project=null; openModal('setup','设置')"), 'setup');
  assert.equal(kind("pendingInvite={code:'abcdef',name:'乙'}"), 'invite');
  assert.equal(kind('toPick=true'), 'pick'); // 选到一半去看了权限，回来接着选
  // 一个项目都没有时关不掉
  const { run } = load();
  run(`${picker} S.projects=[]; S.project=null; greet(); stepBack()`);
  assert.equal(run('modalKind'), 'pick');
});

test('选项目窗口列哪些：上次用的在最前，加入了的不重复列，后找到的接在后面，正在填码的那一行不会消失', async () => {
  const { run } = load();
  run(`S.addrs=['192.168.1.6']; S.version='0.8.0'; pid='乙'; S.projects=[{id:'甲',name:'甲',unread:3},{id:'乙',name:'乙',online:['小王']},{id:'丙',name:'丙',error:true},{id:'丁',name:'丁',opening:true}];
    let got={searching:false,devices:2,mismatch:[],projects:[{ref:'r1',name:'品牌<b>',online:['小张','小李','小赵','小钱']},{ref:'r2',name:'甲',id:'甲',joined:true,online:['小孙']}]}; api=async()=>got`);
  await run('askNear()');
  const mine = JSON.parse(run('JSON.stringify(joinedRows())'));
  assert.deepEqual(mine.map((x) => x.name + x.who), ['乙小王 在线', '甲小孙 在线', '丙共享文件夹打不开', '丁正在打开…']);
  assert.equal(run('nearRows().map((r)=>r.name+r.who).join()'), '品牌<b>小张、小李 等 4 人 在线');
  assert.doesNotMatch(run('nearRows().map(rowHTML).join()'), /品牌<b>/);
  run(`form={ref:'r1',name:'品牌<b>'}; got={...got,projects:[{ref:'r0',name:'早的',online:['小周']}]}`);
  await run('askNear()');
  assert.equal(run('nearRows().map((r)=>r.name+r.who).join()'), '品牌<b>现在没有人在线,早的小周 在线');
  run('form=null; got.projects=[]');
  await run('askNear()');
  assert.match(run('nearNotes([])'), /附近有 2 台电脑开着程序，没有发现其他项目/);
  run(`near.mismatch=[{name:'老赵',version:'0.9.0',newer:true},{name:'',version:'',newer:false}]`);
  assert.match(run('nearNotes([])'), /老赵 用的是新版本 0\.9\.0，你这台还是 0\.8\.0[^]*有一台电脑 用的还是旧版本，和你这台（0\.8\.0）不能互通。请他更新/);
  run('S.addrs=[]');
  assert.match(run('nearNotes([])'), /没有连上局域网/);
});

test('加入时码不对就地说明；这里有旧文件夹时先问；新建用了别人的码时改成加入；连点只发一次', async () => {
  const { run, el } = load();
  run(`${picker} S.projects=[{id:'甲',name:'甲',shareDir:'/片子/甲'}]; let answer; const sent=[]; refresh=async()=>{}; switchProject=async()=>true; checkFolder=async()=>true;
    api=async(p,o)=>{ if(p==='/api/projects') { sent.push(JSON.parse(o.body)); return answer(); } if(p.endsWith('/find')) return {name:'品牌商单',members:['小张']}; return {projects:[],mismatch:[],devices:0}; };
    const fail=(status,text)=>()=>{throw Object.assign(Error(text),{status})}; openPick(); openJoin({ref:'r1',name:'品牌商单',online:['小张']})`);
  assert.match(el('#pk-form').innerHTML, /请 小张 发邀请链接给你/);
  await run('submitForm()');
  assert.equal(el('#pf-err').textContent, '填上加入码');
  el('#pf-code').value = '错的';
  run(`answer=fail(400,'加入码不对，请核对后再试')`);
  await run('submitForm()');
  assert.equal(el('#pf-err').textContent, '加入码不对，请核对后再试');
  assert.equal(el('#pf-ok').disabled, false);
  el('#pf-code').value = '春天 0001';
  run(`answer=fail(412,'/片子/品牌商单')`);
  await run('submitForm()');
  assert.equal(el('#pf-existing').hidden, false);
  assert.equal(el('#pf-previous').textContent, '/片子/品牌商单');
  assert.equal(el('#pf-ok').disabled, true);
  run('let done; answer=()=>new Promise((ok)=>{done=ok}); const n=sent.length');
  const twice = [run('submitForm(form.previous)'), run('submitForm(form.previous)')];
  await flush();
  assert.equal(run('sent.length-n'), 1);
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent.at(-1))')), { code: '春天 0001', name: '品牌商单', dir: '/片子/品牌商单', newFolder: false, join: true, ref: 'r1' });
  run(`done({id:'乙'})`);
  await Promise.all(twice);
  assert.equal(run('modalKind'), null);
  // 新建
  run('openCreate()');
  el('#pf-name').value = '新片子';
  el('#pf-code').value = '春天 0001';
  run(`answer=fail(409,'刚刚发现有人在用这个加入码')`);
  await run('submitForm()');
  assert.match(el('#pf-used').innerHTML, /这个加入码是「<b>品牌商单<\/b>」的，小张 在线[^]*加入/);
  assert.equal(el('#pf-ok').disabled, true);
  run(`answer=()=>({id:'乙'}); submitForm('',form.used)`);
  await flush();
  assert.equal(run('sent.at(-1).name+sent.at(-1).join'), '品牌商单true');
});

test('左边先出成员再出文件：打开、检查、读取都写到哪一步了，没列出来的说明原因，确实没有才说没有', () => {
  const { run, el } = load();
  const list = () => { run('lastListKey=""; renderVideos()'); return el('#video-list').innerHTML; };
  run(`enteredAt=0; S.people=[{id:'b',name:'小乙'}]; S.peers=[{id:'b',name:'小乙',online:true,videos:null},{id:'c',name:'小丙',online:true,videos:null,scanning:true},{id:'d',name:'小丁',online:false,videos:null}]; S.project.opening=true`);
  assert.match(list(), /正在打开共享文件夹…[^]*小丙[^]*正在整理文件，稍等…[^]*小乙[^]*正在读取文件…[^]*小丁（离线）[^]*还没看到过他的文件/);
  assert.match(el('#empty-hint').innerHTML, /正在打开共享文件夹/);
  run(`delete S.project.opening; S.project.scan={done:0,total:0}`);
  assert.match(list(), /正在检查文件…/);
  run(`S.project.scan={done:120,total:1500}; S.mine=[{name:'我的.mp4',fp:'m',group:'m',version:1,kind:'video'}]`);
  assert.match(list(), /正在检查文件 120 \/ 1500[^]*我的_v01/);
  assert.equal(el('#empty-hint').innerHTML, '从左边选一个视频、图片或音频开始审片');
  run(`delete S.project.scan; S.mine=[]; S.peers=[]; S.project.skipped={seq:240,unsupported:{n:5,names:['甲.mkv','<乙>.avi','丙.mxf']},folders:{n:1,names:['私密']}}`);
  const html = list();
  assert.match(html, /放进“分享”文件夹[^]*data-side="open"/);
  assert.match(html, /还有 5 个视频这里放不了（甲\.mkv、&lt;乙&gt;\.avi、丙\.mxf等）[^]*有 240 张连号的图片是序列帧[^]*1 个文件夹没有读取权限[^]*私密/);
  assert.match(html, /同事都不在线/);
  run('S.people=[]');
  assert.match(list(), /还没有同事加入/);
  run('enteredAt=Date.now()');
  assert.match(list(), /正在找这个项目里的同事…/);
  run(`S.shareError='打不开'`);
  assert.match(list(), /共享文件夹打不开，先按页面顶部的提示处理/);
});

test('鼠标按着列表时不重画，松开以后再画，不会点空', async () => {
  const { run, el } = load();
  run(`renderVideos(); const doc=document`);
  const before = el('#video-list').innerHTML;
  run(`doc.fire('pointerdown',{target:{closest:(s)=>s==='#video-list'}},true); S.peers[0].videos=[]; renderVideos()`);
  assert.equal(el('#video-list').innerHTML, before);
  run(`doc.fire('click',{target:{closest:()=>null}},true); renderVideos()`);
  assert.notEqual(el('#video-list').innerHTML, before);
});

test('文件链接：还在打开、检查、读取时接着等，等不到了说清楚是哪一种原因', () => {
  const { run } = load();
  const why = (prep, owner = 'b') => { run(prep); return JSON.parse(run(`JSON.stringify(linkWhy({owner:'${owner}'}))`)); };
  assert.match(why('S.project.opening=true', 'me').wait, /正在检查你的文件/);
  assert.match(why('delete S.project.opening; S.project.scan={done:1,total:2}', 'me').wait, /正在检查你的文件/);
  assert.match(why('delete S.project.scan', 'me').text, /不在你的共享文件夹里了/);
  assert.match(why(`S.shareError='打不开'`, 'me').text, /共享文件夹现在打不开/);
  assert.match(why('S.peers[0].videos=null').wait, /小乙 的文件还在准备/);
  assert.match(why('S.peers[0].videos=[]').text, /已经不在 小乙 的电脑上/);
  assert.match(why('S.peers[0].online=false').text, /小乙 现在不在线/);
});

test('复制的链接是一行：介绍和短网址；管理员的电脑不在线时用长的；没连上局域网时不复制', async () => {
  const { run, el } = load();
  run(`let copied='', sent=[], online=true; navigator.clipboard={writeText:async(t)=>{copied=t}}; S.port=28380; S.addrs=['192.168.1.6','10.0.0.6']; S.project.code='春天 0001'; S.project.linkRef='r1';
    api=async(u,o)=>{const b=typeof o.body==='string'?JSON.parse(o.body):o.body; sent.push([u,b]); if(!online) throw Error('不在线'); return {code:b.v?'k7m2xq':''}}`);
  await run(`shareProject('甲')`);
  assert.equal(run('copied'), `小甲邀请你加入「甲」：http://MOREnMO.local/j#${encodeURIComponent('春天 0001')}`);
  assert.equal(run('JSON.stringify(sent)'), '[["/api/short-link",{}]]', '加入码不发出去');
  assert.match(el('#toast').textContent, /只发给要加入的人/);
  run(`cur={fp:'fp',owner:'b',name:'片段.mp4',kind:'image'}`);
  await run('shareVideo()');
  assert.equal(run('copied'), '小甲给你分享了「片段」：http://MOREnMO.local/k7m2xq');
  assert.equal(run('JSON.stringify(sent[1][1])'), '{"v":"fp","o":"b","n":"甲","p":"r1","k":"image"}');
  run('online=false');
  await run('shareVideo()');
  assert.match(run('copied'), /^小甲给你分享了「片段」：http:\/\/192\.168\.1\.6:28380\/#v=fp&o=b&n=[^\n]+$/);
  run(`S.addrs=[]; copied=''`);
  await run(`shareProject('甲')`);
  assert.equal(run('copied'), '');
  assert.match(el('#dialog-box').innerHTML, /没连上局域网/);
});

test('邀请的短链接在浏览器里转成程序认得的写法，加入码里有特殊字符也不会断开', () => {
  const ctx = vm.createContext({ URLSearchParams });
  new vm.Script(web('join.js'), { filename: 'join.js' }).runInContext(ctx);
  const code = (hash) => { ctx.hash = hash; return new URLSearchParams(vm.runInContext('joinTarget("http://localhost:28380/", hash)', ctx).split('#')[1]).get('c'); };
  assert.equal(code('#abc123'), 'abc123');
  assert.equal(code(`#${encodeURIComponent('春天=1&2')}`), '春天=1&2');
  assert.equal(code('#100%off'), '100%off');
  assert.equal(vm.runInContext('joinTarget("http://localhost:28380/", "")', ctx), 'http://localhost:28380/');
});

test('项目标签的菜单：「资产」打开资产库里这个项目的资产页，回来时接着看刚才的文件', () => {
  const { run, el, session } = load();
  run(`let went=''; location.assign=(u)=>{went=u}; S.projects=[{id:'甲',name:'甲'},{id:'乙',name:'乙'}]; cur={fp:'fp',owner:'b'}; frame=12; el0={getBoundingClientRect:()=>({left:0,bottom:0}),classList:{add(){},remove(){}},setAttribute(){}}`.replace('el0=', 'globalThis.el0='));
  el('#tab-menu').querySelector = () => ({ focus() {} });
  run("openTabMenu('乙', el0)");
  assert.match(el('#tab-menu').innerHTML, /data-menu="assets"[^]*资产[^]*邀请[^]*改名[^]*退出/);
  el('#tab-menu').fire('click', { target: { closest: () => ({ dataset: { menu: 'assets' } }) } });
  assert.equal(run('went'), '/#/projects/乙');
  assert.deepEqual(JSON.parse(session.get('assets-back')), { project: '甲', owner: 'b', fp: 'fp', frame: 12 });
  run('toAssets()');
  assert.equal(run('went'), '/');
});

test('上下键切换左侧文件：按看到的顺序，到头就停；打字、写批注、开着窗口时不管', () => {
  const { run } = load();
  run(`let picked=[]; const row=(fp,on)=>({dataset:{owner:'b',fp},classList:{contains:()=>on===fp}}); let on=''; cur=null;
    document.querySelectorAll=(s)=>/video-item/.test(s)?['x','坏','y'].map((fp)=>row(fp,on)):[]; selectVideo=(o,fp)=>{ if(fp==='坏') return false; picked.push(fp); on=fp; return true; };`);
  const press = (key, more = {}) => run('(e) => document.fire("keydown", e)')({ key, preventDefault() {}, target: { matches: () => false, closest: () => null }, ...more });
  const picked = () => run('picked.join()');
  press('ArrowDown'); assert.equal(picked(), 'x', '没在看时从头开始');
  press('ArrowDown'); assert.equal(picked(), 'x,y', '打不开的跳过去');
  press('ArrowDown'); assert.equal(picked(), 'x,y');
  press('ArrowUp'); assert.equal(picked(), 'x,y,x');
  press('ArrowDown', { target: { matches: () => true, closest: () => null } });
  press('ArrowDown', { metaKey: true });
  run('editor={}'); press('ArrowDown'); run('editor=null');
  assert.equal(picked(), 'x,y,x');
});

test('按 IP 连上以后说清楚差哪一步', () => {
  const { run } = load();
  run(`S.version='0.8.0'; S.project.linkRef='r1'`);
  const said = (r, odd = '[]') => run(`S.mismatch=${odd}; connected(${r})`);
  assert.equal(said(`{name:'小王',projects:[{ref:'r1'}]}`), '已连上「小王」');
  assert.match(said(`{name:'小王',projects:[]}`), /还没加入这个项目，把邀请链接发给他/);
  assert.match(said(`{name:'老赵',version:'0.9.0'}`, `[{name:'老赵',version:'0.9.0',newer:true}]`), /版本不能互通。老赵 用的是新版本 0\.9\.0，你这台还是 0\.8\.0/);
});

function guide(navigator, hash = '', port = 0) {
  const html = web('guide.html');
  const nodes = Object.fromEntries([...html.matchAll(/id="([^"]+)"/g)].map(([, id]) => [id, {
    hidden: false, textContent: '', focus() {}, select() { this.selected = true; },
  }]));
  nodes.guide.dataset = { appPort: String(port), port: '28380' };
  nodes.sender.textContent = '小陈';
  nodes.prompt.value = html.match(/id="prompt"[^>]*value="([^"]+)"/)[1];
  const result = { nodes };
  const ctx = vm.createContext({
    navigator, URLSearchParams, location: { hash, host: '192.168.1.5:28380', replace: (url) => { result.url = url; } },
    document: { getElementById: (id) => nodes[id], addEventListener() {}, removeEventListener() {} },
    setInterval(fn) { result.check = fn; }, clearInterval() { result.stopped = true; },
    fetch: async (path) => {
      result.request = path;
      return { ok: true, json: async () => ({ port: result.port || 0 }) };
    },
  });
  new vm.Script(web('guide.js'), { filename: 'guide.js' }).runInContext(ctx);
  return result;
}

test('分享页在 Mac 和 Windows 各提供一个默认选择，可切换，识别不了则列出两项', () => {
  for (const nav of [{ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)' }, { userAgentData: { platform: 'macOS' } }]) {
    const { nodes } = guide(nav);
    assert.equal(nodes.mac.hidden, false);
    assert.equal(nodes.windows.hidden, true);
    assert.match(nodes['switch-target'].textContent, /Windows 版/);
    nodes['switch-os'].onclick();
    assert.match(nodes['switch-target'].textContent, /Mac 版/);
    assert.equal(nodes.windows.hidden, false);
    assert.equal(nodes.mac.hidden, true);
  }
  const win = guide({ userAgent: 'Windows NT 10.0; Win64; x64' }).nodes;
  assert.equal(win.mac.hidden, true);
  assert.equal(win.windows.hidden, false);
  const unknown = guide({}).nodes;
  assert.ok(!unknown.mac.hidden && !unknown.windows.hidden && unknown['switch-os'].hidden);
});

test('手机和使用桌面 UA 的 iPad 提示改用电脑，不误跳本机服务', () => {
  for (const nav of [{ userAgent: 'Android' }, { userAgent: 'iPhone' }, { platform: 'MacIntel', maxTouchPoints: 5 }]) {
    const { nodes, url, check } = guide(nav, '#c=ABCDEF', 28380);
    assert.ok(nodes.install.hidden && nodes.resume.hidden && !nodes.mobile.hidden);
    assert.equal(url, undefined);
    assert.equal(check, undefined);
  }
});

test('复制安装提示词不带项目信息，剪贴板不可用时保留手动选择', async () => {
  let copied;
  const hash = '#c=ABCDEF&n=保密项目';
  const { nodes } = guide({ clipboard: { writeText: (s) => { copied = s; } } }, hash);
  await nodes.copy.onclick();
  assert.match(copied, /https:\/\/github.com\/yljzcf\/LanFrame\/releases\/latest/);
  assert.match(copied, /SHA-256/);
  assert.equal(nodes['prompt-full'].textContent, copied);
  assert.match(nodes.next.textContent, /没有自动跳转，请点“加入”/);
  assert.equal(nodes['open-label'].textContent, '加入');
  assert.equal(guide({}, '#v=abc').nodes['open-label'].textContent, '打开');
  assert.doesNotMatch(copied, /ABCDEF|小陈|保密项目|localhost|192\.168/);
  const plain = guide({}, hash).nodes;
  await plain.copy.onclick();
  assert.equal(plain.prompt.selected, true);
  assert.match(plain['copy-status'].textContent, /选中/);
});

test('已运行时打开原文件，新安装后只轮询同源端口，自动回到原邀请', async () => {
  const file = guide({ platform:'MacIntel' }, '#v=123&o=owner&n=样片&p=ref&k=audio', 28381);
  const link = new URL(file.url);
  assert.equal(link.origin, 'http://localhost:28381');
  assert.equal(new URLSearchParams(link.hash.slice(1)).get('p'), 'ref');
  assert.match(file.nodes.headline.textContent, /一段音频/);
  const page = guide({ platform:'Win32' }, '#c=ABCDEF&n=项目甲');
  await page.check();
  assert.equal(page.request, '/guide/status');
  assert.equal(page.url, undefined);
  page.port = 28382;
  await page.check();
  const dest = new URL(page.url);
  assert.equal(dest.origin, 'http://localhost:28382');
  assert.deepEqual(Object.fromEntries(new URLSearchParams(dest.hash.slice(1))), { c: 'ABCDEF', n: '项目甲', h: '192.168.1.5:28380', u: '小陈' });
  assert.equal(page.stopped, true);
});

// 控制请求的完成顺序，覆盖上传中换文件、关窗和项目切换。
function setup() {
  const app = load();
  app.run(`
    const waiters = [], sent = [];
    api = (p,opts) => {sent.push([p, opts?.body]);return new Promise(r=>waiters.push(r))};
    drawOverlay = renderComments = loadAnns = () => {};
    const draft = (root,text) => ({root,text,atts:[],mentions:[]});
    const edit = f=>({mode:'create',frame:f,strokes:[],attachments:[],mentions:[]});
  `);
  return app;
}

test('发布中离开文件并开启新编辑器，原批注不得套用新文件和新帧',async () => {
  const {run}=setup();
  run(`
    cur = { fp:'old',owner:'b',name:'旧片.mp4',kind:'video',fps:25 };
    editor = edit(100); $('#ed-text').value = '旧片意见';
    let resolveShot;
    captureShot = () => new Promise(r=>resolveShot=r);
    const save = $('#ed-save').onclick();
    $('#ed-cancel').onclick();
    cur = { fp:'new',owner:'b',name:'新片.mp4',kind:'video',fps:50 };
    editor = edit(5); $('#ed-text').value='新片意见';
    resolveShot('old.png');
  `);
  await new Promise(setImmediate);
  if (run('sent.length')) {
    const req = JSON.parse(run('sent[0][1]'));
    await run("waiters[0]({id:'saved'});save");
    assert.ok(req.video.fp==='old' && req.content.frame===100, JSON.stringify(req));
  }
  assert.equal(run('editor?.frame'),5);
});

test('附件完成时已经更换草稿，不应插入新批注',async()=>{
  const {run}=setup();
  run(`stageImage=()=>new Promise(r=>waiters.push(r));editor=edit(0); const task=addAttachments([{type:'image/png'}]);
    $('#ed-cancel').onclick(); editor=edit(9);`);
  await run("waiters[0]('draft-image:之前的图'); task");
  assert.equal(run("editor.attachments.join()"),'');
});

test('回复上传多张图后换项目，不能把余图上传到新项目',async()=>{
  const {run}=setup();
  run(`stageImage=()=>new Promise(r=>waiters.push(r));replyDraft=draft('a','甲'); const upload=addReplyImages([{type:'image/png'},{type:'image/png'}]);
    stashReply(); pid='乙'; replyDraft=draft('b','乙');waiters[0]('draft-image:A');`);
  await new Promise(setImmediate);
  if (run('waiters.length>1')) await run("waiters[1]('draft-image:B');upload");
  assert.equal(run("sent.map(x=>x[0]).filter(p=>p.includes('/乙/')).length"),0,run("sent.map(x=>x[0]).join(' → ')"));
  assert.equal(run("replyDraft.atts.join()"),'');
});

test('同一条回复连发两次只能提交一次',async()=>{
  const {run}=setup();
  run(`replyDraft=draft('a','处理好了');const a=sendReply(),b=sendReply();`);
  await run("waiters.forEach(f=>f({})); Promise.all([a,b])");
  assert.equal(run('sent.length'),1);
});

test('上一条回复提交完时，不清空已经切换到的新草稿',async()=>{
  const {run}=setup();
  run(`replyDraft=draft('a','第一条');const req=sendReply();takeReply('b',draft('b','第二条'));`);
  await run("waiters[0]({});req");
  assert.equal(run('replyDraft?.text'),'第二条');
  assert.equal(run('replyDrafts.size'),0);
});

test('打开已收起成员的分享链接后能找到当前文件工具栏',async()=>{
  const {run,el}=load();
  run(`setCollapsed('b',true);
    reloadVideo = applyKind = renderTitle = renderMeta = renderVersionBar = () => {};
    renderComments = onFrameChanged = loadAnns = drawOverlay = () => {};
    api = async()=>({project:'甲'}); pendingLink={owner:'b',fp:'fp',since:Date.now()};`);
  await run('tryOpenLink()');
  assert.equal(run('cur?.fp'),'fp');
  assert.ok(el('#video-list').innerHTML.includes('data-vtool="export"'),'已选中文件，但导出按钮不可见');
});

test('快速进入不同目录，只保留最后一次点击的选择',async()=>{
  const {run,el}=setup();
  el('#picker').querySelector=key=>el('picker '+key);
  run(`const box=mountPicker('picker','/起始', $('#err'));
    const ok=path=>({path,roots:[],dirs:[],movable:0});
    const choose=p=>$('#picker').onclick({target:{closest:()=>({dataset:{p}})}});
    waiters[0](ok('/起始'));`);
  await new Promise(setImmediate);
  run(`choose('/先选'); choose('/后选');waiters[2](ok('/后选'));waiters[1](ok('/先选'));`);
  await new Promise(setImmediate);
  assert.equal(run('box.path'),'/后选');
});

test('备份准备中关窗再打开设置，较早的请求完成时不能关闭设置',async()=>{
  const {run}=setup();
  run(`fileSel={peer:'b',checked:new Map([['分享/文件',{}]])}; modalKind='files';
    refresh=async()=>{}; const work=startDownload();closeModal(); openModal('setup','新设置');`);
  await run("waiters[0]({});work");
  assert.equal(run('modalKind'),'setup');
});

test('同一项目切换到邀请链接时，当前加入码不能被塞入安装提示词',async()=>{
  const g=guide({platform:'MacIntel'},'#c=DEMO_CODE&n=私有片名');
  assert.doesNotMatch(g.nodes.prompt.value,/DEMO_CODE|私有片名/);
  assert.equal(g.nodes.windows.hidden,true);
  assert.equal(g.nodes.mac.hidden,false);
});

test('已退出项目的回复草稿不应一直阻止网页切换到新版',async()=>{
  const {run,output,el}=setup();
  await run(`
    S.projects=[{id:'甲',name:'甲',shareDir:'/甲'},{id:'乙',name:'乙',shareDir:'/乙'}];
    replyDraft=draft('r1','正在写的回复'); stashReply();
    askConfirm=async()=>true;
    api=async()=>({});
    refresh=async()=>{S.projects=S.projects.slice(1);enterProject('乙');S.project={id:'乙'};};
    removeProject('甲')
  `);
  assert.equal(run('pid'),'乙');
  run("seenVersion='0.7.4'; S.version='0.7.5'; renderUpdate()");
  assert.equal(output.reload,true,el('#update-text').textContent);
});

test('单击视频切换播放和暂停，批注、图片、波形及离线时不触发', () => {
  const {run,el}=load();
  run(`cur={kind:'video'}; video.play=async()=>{video.paused=false}; video.pause=()=>{video.paused=true}`);
  const click=el('#video').listeners.click;
  click();
  assert.equal(el('#video').paused,false);
  click();
  assert.equal(el('#video').paused,true);
  for(const mode of ["editor={}", "editor=null;cur.kind='image'", "cur.kind='audio'", "cur.kind='video';videoOffline=true"]) {
    run(mode);
    click();
    assert.equal(el('#video').paused,true,mode);
  }
});

test('折叠后只轮询当前文件，搜索临时显示结果并恢复之前的收起状态', async () => {
  const {run,el}=load();
  run(`
    const snapshot={...S.project,peers:[{...S.peers[0],videos:[...S.peers[0].videos,
      {fp:'other',name:'Café.mov',title:'第二幕',version:2,group:'g2'}]}]};
    setCollapsed('b',true);
    cur={...S.peers[0].videos[0],owner:'b'};
    S.project.folded={b:2};
    const requests=[];
    api=async p=>{ requests.push(p);return {project:snapshot} };
    renderVideos();
  `);
  assert.equal(run('viewQuery()'),'&fold=b&keep=fp');
  const box=el('#media-search');
  const list=el('#video-list');
  for (const q of ['第二幕','CAFÉ','小乙']) {
    box.value=q;
    await box.listeners.input();
    assert.match(list.innerHTML,/第二幕/);
    assert.match(list.innerHTML,/data-vtool="export"/);
  }
  assert.equal(run('requests.length'),1);
  box.value='';
  await box.listeners.input();
  assert.doesNotMatch(list.innerHTML,/第二幕/);
  assert.match(list.innerHTML,/aria-expanded="false"/);
  assert.equal(run('viewQuery()'),'&fold=b&keep=fp');
});

test('链接指向折叠后未返回的条目时，仅补取指定文件', async () => {
  const {run,el}=load();
  run(`
    const snapshot=JSON.parse(JSON.stringify(S.project));
    S.project.folded={b:1}; S.peers[0].videos=[];setCollapsed('b',true);
    let request;api=async p=>{request=p;return {project:snapshot}};
    reloadVideo=applyKind=renderTitle=renderMeta=renderVersionBar=()=>{};
    renderComments=onFrameChanged=loadAnns=drawOverlay=()=>{};
  `);
  assert.equal(await run("openListedVideo('b','fp')"),true);
  assert.match(run('request'),/fold=b&keep=fp/);
  assert.match(el('#video-list').innerHTML,/data-vtool="backup"/);
  assert.match(el('#video-list').innerHTML,/aria-expanded="false"/);
});

test('不同项目的同名回复草稿独立，退出只清本项目',()=>{
  const {run}=setup();
  run(`takeReply('root',draft('root','项目甲'));stashReply();
    pid='乙';takeReply('root',draft('root','项目乙'));stashReply();forgetProjectDrafts('甲');
    takeReply('root',draft('root','空'))`);
  assert.equal(run('replyDraft.text'),'项目乙');
  assert.equal(run('replyDrafts.size'),0);
});

test('同一次发布一旦进入提交阶段，不能取消或重复提交', async () => {
  const { run, el } = setup();
  run(`cur = {fp:'a',kind:'image',name:'样图.png',owner:'b'};
    editor=edit(0); $('#ed-text').value='原稿';
    captureShot=async ()=>'图.png';
    const sending=$('#ed-save').onclick()`);
  await new Promise(setImmediate);
  assert.equal(el('#ed-cancel').disabled, true);
  run("$('#ed-save').onclick(); $('#ed-cancel').onclick()");
  assert.equal(run('sent.length'),1);
  assert.equal(run('editor.submitted'),true);
  await run("waiters[0]({id:'a'});sending");
  assert.equal(run('editor'),null);
});

test('展开或搜索改变选择时，旧的折叠响应不能覆盖当前操作',async()=>{
  const {run}=setup();
  run(`setCollapsed('b',true);cur={fp:'current',owner:'b'};
    const request=refresh();
    setCollapsed('b',false);
    waiters[0]({project:{id:'甲',peers:[],mine:[]}})`);
  await run('request');
  assert.match(run('sent[0][0]'),/fold=b&keep=current/);
  assert.equal(run('S.peers[0].id'),'b');
});

test('选中父目录时只包含真正的子项，同前缀目录不受影响',()=>{
  const {run}=load();
  run("const selection=new Map([['分享/素材',{dir:true}]])");
  assert.equal(run("selectedParent('分享/素材/子/片.mp4',selection)"),true);
  assert.equal(run("selectedParent('分享/素材2/片.mp4',selection)"),false);
});


// ---------- 弹窗 ----------

// 按键：先是 document 上捕获阶段的处理，没被拦下才轮到后面的
function press(run, key, opts = {}) {
  let stopped = false;
  const e = { key, target: { matches: () => false, closest: () => null }, stopPropagation() { stopped = true; }, ...opts };
  const doc = run('document');
  doc.fire('keydown', e, true);
  if (!stopped) doc.fire('keydown', e);
}
const IME = { isComposing: true, keyCode: 229 };
const flush = () => new Promise(setImmediate);

test('确认和提示叠在窗口上面，不顶掉下面的；Esc 一次只关一层，几个提示排队', async () => {
  const { run, el } = load();
  run(`openModal('setup','设置'); const answer=askConfirm('删除？','说明','删除');`);
  assert.equal(run('modalKind'), 'setup');
  assert.equal(el('#modal-box').innerHTML, '设置');
  assert.match(el('#dialog-box').innerHTML, /删除？/);
  press(run, 'Escape');
  assert.equal(await run('answer'), false);
  assert.equal(el('#dialog').hidden, true);
  assert.equal(run('modalKind'), 'setup');
  press(run, 'Escape');
  assert.equal(run('modalKind'), null);
  assert.equal(el('#modal').hidden, true);
  run(`const seen=[]; tell('第一条').then(()=>seen.push(1)); tell('第二条').then(()=>seen.push(2))`);
  assert.match(el('#dialog-box').innerHTML, /第一条/);
  run('closeDialog(true)');
  await flush();
  assert.match(el('#dialog-box').innerHTML, /第二条/);
  assert.equal(run('seen.join()'), '1');
  run('closeDialog(true)');
  assert.equal(run('covered()'), false);
});

test('网页里不再用浏览器自带的提示框', () => {
  for (const [, file] of web('index.html').matchAll(/<script src="\/static\/([^"]+)">/g)) {
    assert.doesNotMatch(web(file), /(^|[^.\w])(alert|confirm|prompt)\(/m, file);
  }
});

test('几个脚本共用一个全局环境，最外层的名字不能重复', () => {
  const seen = new Map();
  for (const [, file] of web('index.html').matchAll(/<script src="\/static\/([^"]+)">/g)) {
    for (const [, name] of web(file).matchAll(/^(?:async )?(?:function|const|let|class) +([\w$]+)/gm)) {
      assert.ok(!seen.has(name), `${name} 在 ${seen.get(name)} 和 ${file} 里都有`);
      seen.set(name, file);
    }
  }
  assert.ok(seen.size > 300, `只查到 ${seen.size} 个`);
});

test('脚本一加载就要用到的元素，网页里都有', () => {
  const html = web('index.html');
  let n = 0;
  for (const [, file] of html.matchAll(/<script src="\/static\/([^"]+)">/g)) {
    for (const [, id] of web(file).matchAll(/^(?:(?:const|let) .*?= *)?\$\('#([\w-]+)[^']*'\)/gm)) {
      n++;
      assert.ok(html.includes(`id="${id}"`), `${file} 用到的 #${id} 不在网页里`);
    }
  }
  assert.ok(n > 40, `只查到 ${n} 处`);
});

test('按下和松开都在窗口外面才算点外面；有没保存的内容先问，必填的窗口关不掉', async () => {
  const { run, el } = load();
  const layer = el('#modal'), input = { isConnected: true, type: 'text', value: '新名字', defaultValue: '旧名字' };
  const click = (down, up) => { layer.fire('pointerdown', { target: down }); layer.fire('pointerup', { target: up }); layer.fire('click', { target: layer }); };
  run(`openModal('rename','改名')`);
  click(input, layer); // 从输入框里拖着选字，拖到外面才松手
  click(layer, input);
  assert.equal(run('modalKind'), 'rename');
  el('#modal-box').fire('input', { target: input });
  click(layer, layer);
  assert.match(el('#dialog-box').innerHTML, /放弃没保存的内容/);
  run('closeDialog(false)'); await flush();
  assert.equal(run('modalKind'), 'rename');
  press(run, 'Escape'); run('closeDialog(true)'); await flush();
  assert.equal(run('modalKind'), null);
  // 改了又改回去、程序自己填的，都不算
  run(`openModal('rename','改名')`);
  el('#modal-box').fire('input', { target: { ...input, value: '旧名字' } });
  click(layer, layer);
  assert.equal(run('modalKind'), null);
  run(`openModal('add-first','第一次',{required:true})`);
  click(layer, layer); press(run, 'Escape');
  assert.equal(run('modalKind'), 'add-first');
  run(`let left=0; openModal('urge','更新',{dismiss:()=>left++})`);
  press(run, 'Escape');
  assert.equal(run('left'), 1);
});

test('等结果的时候窗口已经关了：出错弹出来说，成功照样提示', async () => {
  const { run, el } = load();
  run(`refresh=async()=>{}; const waits=[]; api=()=>new Promise((ok,no)=>waits.push({ok,no})); openPeople()`);
  el('#ap-addr').value = '192.168.1.9';
  const first = el('#ap-ok').onclick();
  run('closeModal()');
  const gone = el('#ap-err');
  gone.isConnected = false;
  run(`waits[0].no(Error('连不上 192.168.1.9'))`);
  await first;
  assert.match(el('#dialog-box').innerHTML, /连不上 192\.168\.1\.9/);
  run('closeDialog(true); openPeople()');
  gone.isConnected = true;
  const second = el('#ap-ok').onclick();
  run(`waits[1].no(Error('连不上'))`);
  await second;
  assert.equal(gone.textContent, '连不上');
  assert.equal(run('dialog'), null);
  const third = el('#ap-ok').onclick();
  run(`closeModal(); waits[2].ok({name:'小王'})`);
  await third;
  assert.match(el('#toast').textContent, /已连上「小王」/);
  // 不能在等到结果以后才去找写错误的地方：那时窗口可能已经没了
  for (const f of ['members.js', 'notifications.js', 'settings.js', 'updates.js']) assert.doesNotMatch(web(f), /catch \(\w+\) \{\s*\$\('#[\w-]+'\)\.textContent/, f);
});

test('更新后窗口里有没保存的内容就先不刷新', () => {
  const { run, el, output } = load();
  run(`seenVersion='0.7.6'; S.version='0.8.0'; openModal('setup','设置')`);
  el('#modal-box').fire('input', { target: { isConnected: true, type: 'checkbox', checked: true, defaultChecked: false } });
  run('renderUpdate()');
  assert.equal(output.reload, undefined);
  run(`openModal('people','成员'); renderUpdate()`); // 只是开着窗口，不挡
  assert.equal(output.reload, true);
});

test('正在用输入法打字时，回车和 Esc 都不触发网页的操作', async () => {
  const { run, el } = load();
  run(`${picker} const calls=[]; refresh=async()=>{}; api=async(p)=>{calls.push(p);return {id:'乙'}}; S.projects=[{id:'甲',name:'甲'}]; openCreate()`);
  el('#pf-code').value = '春节短片2026ban';
  el('#pf-name').value = '春节短片';
  const enter = (opts) => el('#modal-box').fire('keydown', { key: 'Enter', target: { id: 'pf-code', matches: () => true, closest: () => null }, ...opts });
  enter(IME);
  enter({ keyCode: 229 }); // Safari 收尾的那一次
  assert.equal(run('calls.length'), 0);
  press(run, 'Escape', IME);
  assert.equal(run('modalKind'), 'create');
  run(`checkFolder=async()=>true`);
  enter();
  await flush();
  assert.equal(run('calls[0]'), '/api/projects');
  run('closeModal()');
  // 画面上的文字
  run(`cur={fp:'fp',owner:'b',kind:'video',name:'片段.mp4'}; editor={mode:'create',strokes:[],attachments:[],color:'#fff'};
    placeTextInput({clientX:0,clientY:0},[0,0])`);
  const input = run('textInput.el');
  input.value = '这里换成logo';
  input.fire('keydown', { key: 'Enter', ...IME });
  press(run, 'Escape', IME);
  assert.equal(run('textInput?.el.value'), '这里换成logo');
  input.fire('keydown', { key: 'Enter' });
  assert.equal(run('editor.strokes[0].text'), '这里换成logo');
  // @ 列表
  run(`editor.mentions=[]; S.people=[{id:'x',name:'Lily',code:'1',online:true}]; const ta=$('#ed-text'); ta.id='ed-text'; ta.value='@li'; ta.selectionStart=3; onMentionInput(ta)`);
  press(run, 'Enter', { target: run('ta'), ...IME });
  assert.equal(run('ta.value'), '@li');
  press(run, 'Enter', { target: run('ta') });
  assert.equal(run('ta.value'), '@Lily ');
});

// ---------- 连不上程序 ----------

const reply = (body, status = 200) => ({ ok: status < 400, status, text: async () => (typeof body === 'string' ? body : JSON.stringify(body)) });

test('程序退出后，接口报错是中文，连续三次取不到状态才显示红条，更新重启时不显示，恢复后消失', async () => {
  const { run, el } = load();
  await flush(); // 网页一打开就问了一次
  run('stateFails=0');
  assert.equal(await run(`post('/api/x').catch(e=>e.message)`), '连不上程序，请确认“资产与审片”还开着。写的内容还在，打开后再试一次');
  const bar = el('#offline-bar');
  await run('refresh()'); await run('refresh()');
  assert.equal(bar.hidden, true);
  await run('refresh()');
  assert.equal(bar.hidden, false);
  run(`updatingTo='0.8.0'; renderOffline()`);
  assert.equal(bar.hidden, true);
  run(`updatingTo=''; renderOffline()`);
  assert.equal(bar.hidden, false);
  // 在别的标签页点的更新：这边只知道重启前正在更新，一分钟还没回来才说
  run(`S.update={applying:true}; renderOffline()`);
  assert.equal(bar.hidden, true);
  run('stateFails=30; renderOffline()');
  assert.equal(bar.hidden, false);
  run('document').hidden = true;
  run('globalThis').fetch = async () => reply({ me: { id: 'me', name: '小甲' }, perms: { items: [] }, toggles: {},
    projects: [{ id: '甲', name: '甲', unread: 3 }, { id: '乙', name: '乙', unread: 2 }],
    project: { id: '甲', name: '甲', autoBackup: {}, peers: [], notice: '批注记录坏了，已用上一份恢复' } });
  await run('refresh()');
  assert.equal(bar.hidden, true);
  assert.equal(run('document.title'), '(5) 资产与审片');
  assert.equal(el('#notice-bar').hidden, false);
  assert.match(el('#notice-text').textContent, /已用上一份恢复/);
});

test('程序要告诉用户的话：和项目无关的先说，点“好的”只收起看到的那一句', async () => {
  const { run, el } = load();
  const bar = el('#notice-bar'), text = () => el('#notice-text').textContent;
  run(`const sent=[]; api=async(p)=>{ sent.push(p); return {}; };
    refresh=async()=>{ if(sent.at(-1)==='/api/notice/ok') S.notice=''; else S.project.notice=''; renderNotice(); };
    S.notice='设置文件坏了，换了新身份'; S.project.notice='批注记录坏了，已用上一份恢复'; renderNotice()`);
  assert.equal(bar.hidden, false);
  assert.match(text(), /换了新身份/);
  await el('#btn-notice').onclick();
  assert.match(text(), /批注记录坏了/);
  run(`pid='乙'`); // 刚点了别的标签页，看到的还是甲项目的
  await el('#btn-notice').onclick();
  assert.equal(bar.hidden, true);
  assert.equal(run('sent.join()'), '/api/notice/ok,/api/p/甲/notice/ok');
  assert.match(web('style.css'), /#notice-text \{[^}]*white-space: pre-line/); // 几句一起来时是用换行隔开的
});

test('标准库的英文回应不给用户看，412 带回来的文件夹路径原样保留', async () => {
  const { run } = load();
  const ask = (status, text) => {
    run('globalThis').fetch = async () => reply(text, status);
    return run(`post('/api/x').catch(e=>e.message)`);
  };
  assert.equal(await ask(404, '404 page not found\n'), '没有成功，请刷新页面再试');
  assert.equal(await ask(400, '这个项目已经退出了\n'), '这个项目已经退出了');
  assert.equal(await ask(412, '/Users/me/review/LAX43\n'), '/Users/me/review/LAX43');
});

test('批注栏分清正在读取、没读出来和还没有批注；读过一次以后再失败，已有的不清掉', async () => {
  const { run, el } = load();
  const list = () => el('#comment-list').innerHTML;
  run(`cur={fp:'fp',owner:'b',kind:'video',name:'片段.mp4'}; let fail=true; api=async()=>{ if(fail) throw Error('断了'); return {items:[],deleted:[],version:1}; }; renderComments()`);
  assert.match(list(), /正在读取批注/);
  await run('S.project.opening=true; loadAnns()'); // 程序刚打开，共享文件夹还没打开完
  assert.match(list(), /正在读取批注/);
  await run('S.project.opening=false; loadAnns()');
  assert.match(list(), /没读出来，正在重试/);
  await run('fail=false; loadAnns()');
  assert.match(list(), /这个视频还没有批注/);
  await run('fail=true; loadAnns()');
  assert.match(list(), /这个视频还没有批注/);
});

// ---------- 批注草稿 ----------

// 打开一个视频，停在某一帧，画面已经出来。画布记下截的是哪一帧，上传时能看出来
function player(storage, { frame = 100, fp = 'fp', kind = 'video', size = 10, session } = {}) {
  const app = load(storage, session);
  app.shots = [];
  app.run('document').createElement = () => {
    let at = null;
    const c = { value: '', style: {}, classList: { add() {} }, addEventListener() {}, remove() {}, focus() {},
      getContext: () => ({ drawImage(from) { at = from.at ?? from.currentTime; c.at = at; } }),
      toBlob(cb, type) { const blob = { type, size: type === 'image/png' ? size : 9, width: c.width, height: c.height, frame: Math.floor(at * 25) }; app.shots.push(blob); cb(blob); } };
    return c;
  };
  app.show = (f, name = fp) => app.run(`cur={fp:'${name}',owner:'b',ownerName:'小乙',name:'片段.mp4',version:1,kind:'${kind}',fps:25,frames:500}; frame=${f}; mediaMsg='';
    Object.assign(video,{videoWidth:1920,videoHeight:1080,readyState:4,seeking:false,error:null,duration:20,currentTime:${(f + 0.5) / 25}})`);
  app.show(frame);
  app.run(`renderComments=()=>{}`);
  return app;
}
const typed = (app) => app.run(`JSON.stringify([$('#ed-text').value, editor?.frame, editor?.strokes.length])`);

test('写了内容的批注按 Esc、点收起、换文件都收成草稿，不问；刷新后接着写；按项目和文件分开', async () => {
  const storage = new Map();
  let app = player(storage);
  app.run(`openEditor('create'); $('#ed-text').value='第一段意见'; editor.strokes.push({kind:'pen',points:[[0,0]]})`);
  press(app.run, 'Escape');
  assert.equal(app.run('editor'), null);
  assert.equal(app.run('dialog'), null);
  assert.match(app.el('#toast').textContent, /草稿已留着，再点“批注”接着写/);
  assert.equal(app.el('#btn-annotate').classList.contains('has-draft'), true);

  app = player(storage, { frame: 300, session: app.session }); // 刷新了网页，停在别的位置
  app.run(`openEditor('create')`);
  assert.equal(typed(app), '["第一段意见",100,1]');
  app.run(`$('#ed-text').value='第一段意见，补了一句'`);
  app.el('#ed-cancel').onclick();
  assert.match([...app.session.values()].join(), /补了一句/);

  app.show(0, 'fp2');
  app.run(`openEditor('create')`);
  assert.equal(typed(app), '["",0,0]');
  app.run(`$('#ed-text').value='另一个文件的'; loadAnns=async()=>{}; reloadVideo=()=>{};
    S.peers[0].videos.push({fp:'fp3',name:'第三个.mp4',group:'g3',version:1}); selectVideo('b','fp3')`);
  assert.equal(app.run('cur.fp'), 'fp3');
  assert.equal(app.run('dialog'), null);
  assert.match(app.el('#toast').textContent, /回到「片段_v01」再点“批注”接着写/);

  app.show(0); app.run(`pid='乙'; openEditor('create')`); // 别的项目里的同一个文件
  assert.equal(typed(app), '["",0,0]');
  assert.equal(app.run(`hasProjectDrafts('甲')`), true);
  app.run(`forgetProjectDrafts('甲')`);
  assert.equal(app.run(`hasProjectDrafts('甲')`), false);
});

test('画面上写完一段没按回车、直接在别处点一下，前一段留着', () => {
  const { run } = player(new Map());
  run(`openEditor('create'); const at={clientX:0,clientY:0}; placeTextInput(at,[0.1,0.1]); textInput.el.value='第一段'; placeTextInput(at,[0.5,0.5])`);
  assert.equal(run('JSON.stringify(editor.strokes.map(s=>[s.text,s.points[0][0]]))'), '[["第一段",0.1]]');
  run('placeTextInput(at,[0.7,0.7])'); // 空的不算
  assert.equal(run('editor.strokes.length'), 1);
});

test('什么都没写就直接关，不留草稿也不提示；修改旧批注没改动时一样', () => {
  const storage = new Map();
  const app = player(storage);
  app.run(`openEditor('create')`);
  press(app.run, 'Escape');
  assert.equal(app.run('editor'), null);
  assert.equal(app.el('#toast').textContent, '');
  const old = `{id:'a1',content:{text:'原来的意见',frame:40,strokes:[{kind:'pen',points:[]}]}}`;
  app.run(`openEditor('edit',${old})`);
  press(app.run, 'Escape');
  assert.equal([...app.session.keys()].filter((k) => k.startsWith('draft:')).length, 0);
  app.run(`openEditor('edit',${old}); $('#ed-text').value='改到一半'`);
  press(app.run, 'Escape');
  assert.match(app.el('#toast').textContent, /再点“修改”接着写/);
  app.run(`openEditor('edit',${old})`);
  assert.equal(typed(app), '["改到一半",40,1]');
});

test('有没发布的内容时，刷新和关网页之前浏览器要问；程序自己触发的刷新放行，并先存好草稿', () => {
  const storage = new Map();
  const app = player(storage);
  const asks = () => {
    let asked = false;
    app.run('window').fire('beforeunload', { preventDefault() { asked = true; } });
    return asked;
  };
  assert.equal(asks(), false);
  app.run(`openEditor('create')`);
  assert.equal(asks(), false); // 只是打开，还没写
  app.run(`$('#ed-text').value='写到一半'`);
  assert.equal(asks(), true);
  app.run('reloadPage()');
  assert.equal(app.output.reload, true);
  assert.equal(asks(), false);
  assert.match([...app.session.values()].join(), /写到一半/);
  const reply = load();
  reply.run(`replyDraft={root:'a',text:'回复写了一半',atts:[],mentions:[]}`);
  let asked = false;
  reply.run('window').fire('beforeunload', { preventDefault() { asked = true; } });
  assert.equal(asked, true);
});

test('收起的回复草稿刷新后还在，发出去以后不留', async () => {
  const storage = new Map();
  const { run, el, session } = load(storage);
  run(`cur={fp:'fp',kind:'video'}; renderComments=loadAnns=()=>{}; takeReply('r1',{root:'r1',edit:null,text:'',atts:[],mentions:[]}); replyDraft.text='稍后改'; closeReply()`);
  assert.match(el('#toast').textContent, /再点“回复”接着写/);
  const next = load(storage, session);
  next.run(`cur={fp:'fp',kind:'video'}; renderComments=loadAnns=()=>{}; api=async()=>({}); takeReply('r1',{text:''})`);
  assert.equal(next.run('replyDraft.text'), '稍后改');
  await next.run('sendReply()');
  assert.equal([...session.keys()].some((k) => k.startsWith('draft:')), false);
});

// ---------- 批注的截图和附图 ----------

test('打开编辑器时就截好图：写的时候对方掉线、画面回到开头，发出去的还是那一帧', async () => {
  const app = player(new Map(), { frame: 100 });
  app.run(`const sent=[]; api=async(p,o)=>{ sent.push([p,o?.body]); return p.endsWith('/images')?{name:'截图.png'}:{id:'new',items:[],deleted:[]}; };
    openEditor('create'); $('#ed-text').value='这里跳帧'`);
  await flush();
  app.run(`Object.assign(video,{currentTime:0,videoWidth:0,readyState:0,error:{code:2}})`);
  await app.run('publish()');
  assert.equal(app.run('sent[0][1].frame'), 100);
  const { content } = JSON.parse(app.run('sent[1][1]'));
  assert.deepEqual([content.frame, content.shot, content.text], [100, '截图.png', '这里跳帧']);
  assert.equal(app.run('editor'), null);
});

test('画面一直不到位时最多等 8 秒，不带截图照样发布，并且说明', async () => {
  const app = player(new Map(), { frame: 100 });
  app.run(`const timers=[]; setTimeout=(fn,ms)=>timers.push({fn,ms}); const sent=[]; api=async(p,o)=>{ sent.push([p,o?.body]); return {id:'new',items:[],deleted:[]}; };
    video.seeking=true; openEditor('create'); $('#ed-text').value='没截到的'; const done=publish()`);
  await flush();
  assert.equal(app.run('sent.length'), 0);
  app.run('timers.find(t=>t.ms===8000).fn()');
  await app.run('done');
  assert.equal(JSON.parse(app.run('sent[0][1]')).content.shot, undefined);
  assert.match(app.el('#toast').textContent, /没截到画面/);
});

test('超过 30 MB 的截图缩到长边 4096 像素存成 JPEG', async () => {
  const app = player(new Map(), { size: 31 << 20 });
  app.run(`video.videoWidth=7680; video.videoHeight=4320; openEditor('create')`);
  await flush();
  const last = app.shots.at(-1);
  assert.deepEqual([last.type, last.width, last.height], ['image/jpeg', 4096, 2304]);
});

test('正在写批注时，对方回来了也不重新加载，收起以后再加载', async () => {
  const app = player(new Map());
  app.run(`let loads=0; reloadVideo=()=>{loads++;videoOffline=false}; fetch=async()=>({ok:true}); openEditor('create'); videoOffline=true; followCurrent()`);
  await flush();
  assert.equal(app.run('loads'), 0);
  app.run('closeEditor(); followCurrent()');
  await flush();
  assert.equal(app.run('loads'), 1);
});

test('草稿附图在当前会话中刷新可用，点击发布才上传，成功后清掉临时图片', async () => {
  const storage = new Map();
  let app = player(storage);
  app.run(`fileDataURL=async ()=>'data:image/png;base64,YWJj'; api=()=>{throw Error('不能提前上传')};
    openEditor('create'); editor.shot=null; $('#ed-text').value='见图'`);
  await app.run("addAttachments([{type:'image/png',size:3}])");
  app.run('stashEditor()');
  const key = app.run('readDraft(newDraftKey()).attachments[0]');
  assert.match(app.session.get(key), /^data:image/);
  assert.equal(storage.has(key), false);
  app = player(storage, { session: app.session });
  app.run(`const sent=[]; loadAnns=async()=>{};
    api=async(p,o)=>{ sent.push([p,o.body]); return p.endsWith('/images') ? {name:'参考.png'} : {id:'x'}; };
    openEditor('create'); editor.shot=null`);
  await app.run('publish()');
  assert.equal(await app.run('sent[0][1].text()'), 'abc');
  assert.equal(app.run('JSON.parse(sent[1][1]).content.attachments[0]'), '参考.png');
  assert.equal(app.session.has(key), false);
  assert.equal(app.run('readDraft(newDraftKey())'), null);
});

test('旧稿附图已过期时停止提交，文字保留，提示重新添加', async () => {
  const app = player(new Map());
  app.run(`rawApi=async()=>({ok:false}); openEditor('create'); editor.shot=null;
    editor.attachments=['参考.png']; $('#ed-text').value='见图二'`);
  await app.run('publish()');
  assert.equal(app.el('#ed-error').textContent, '这张图片已经过期，请移除后重新添加');
  assert.match(app.el('#ed-attachments').innerHTML, /att gone/);
  assert.equal(app.el('#ed-text').value, '见图二');
});

test('一条最多 5000 字，快满时提示，超了说要删多少；附图最多 20 张', async () => {
  const app = player(new Map());
  assert.match(web('index.html'), /id="ed-text" maxlength="5000"/);
  app.run(`const sent=[]; api=async(p)=>{sent.push(p);return {name:'x'}}; openEditor('create'); editor.shot=null`);
  const ta = app.el('#ed-text');
  const hint = (n) => { ta.value = '字'.repeat(n); ta.fire('input'); return app.el('#ed-limit').textContent; };
  assert.equal(hint(100), '');
  assert.match(hint(4900), /还能写 100 字/);
  assert.match(hint(5000), /已经写满/);
  ta.value = '字'.repeat(5003);
  await app.run('publish()');
  assert.match(app.el('#ed-error').textContent, /请删掉 3 字/);
  ta.value = '大家看';
  app.run(`editor.mentions=[...Array(21).keys()].map(i=>({id:'d'+i,name:'大家'})); $('#ed-text').value='@大家 看'`);
  await app.run('publish()');
  assert.match(app.el('#ed-error').textContent, /最多 @ 20 个人/);
  app.run('editor.attachments=Array(20).fill("a")');
  await app.run(`addAttachments([{type:'image/png'}])`);
  assert.match(app.el('#ed-error').textContent, /最多加 20 张/);
  assert.equal(app.run('sent.length'), 0);
});

test('粘贴同时带着文字和图片时两样都留，访达里复制的图片文件不把文件名当文字', () => {
  const app = player(new Map());
  app.run(`let added=0; openEditor('create'); stageImages=(f)=>{added+=f.length}`);
  const paste = (text, ...names) => {
    let kept = true;
    app.el('#ed-text').fire('paste', { preventDefault() { kept = false; }, clipboardData: { getData: () => text, files: names.map((name) => ({ name, type: name.endsWith('.pdf') ? 'application/pdf' : 'image/png' })) } });
    return kept;
  };
  assert.equal(paste('一段说明', 'image.png'), true);
  assert.equal(app.run('added'), 1);
  assert.equal(paste('', 'image.png'), false);
  assert.equal(paste('图一.png\n图二.png', '图一.png', '图二.png'), false);
  assert.equal(app.run('added'), 4);
  assert.equal(paste('只有文字'), true);
  assert.equal(paste('', '合同.pdf'), true);
  assert.equal(app.run('added'), 4);
});

test('Ctrl 或 ⌘ 加回车发布批注，焦点在别的输入框里时不发', () => {
  const app = player(new Map());
  app.run(`let sent=0; publish=()=>{sent++}; openEditor('create')`);
  const on = (id) => ({ target: { id, matches: () => true, closest: () => null } });
  press(app.run, 'Enter', { metaKey: true, ...on('ed-text') });
  press(app.run, 'Enter', { ctrlKey: true }); // 刚在画面上画完，焦点不在输入框
  assert.equal(app.run('sent'), 2);
  press(app.run, 'Enter', { ctrlKey: true, ...on('media-search') });
  press(app.run, 'Enter', on('ed-text'));
  press(app.run, 'Enter', { ctrlKey: true, ...on('ed-text'), ...IME });
  assert.equal(app.run('sent'), 2);
});

// ---------- 播放：断线、替换、放不了 ----------

test('掉线后问在不在线不走缓存；取得到才重新加载，回到断线的位置；刚从提醒打开的不受影响', async () => {
  const { run, el } = player(new Map(), { frame: 400 });
  run(`const asked=[]; let ok=false; fetch=async(p,o)=>{asked.push(o);return {ok}}; video.src='旧的'; video.error={code:2}`);
  await run('onMediaError()');
  assert.equal(run('asked[0].cache'), 'no-store');
  assert.match(el('#video-msg').textContent, /小乙 的电脑不在线.*上线后会自动恢复/);
  run('followCurrent()'); await flush(); // 对方刚掉线，程序还以为他在线：取不到就不重新加载，画面不闪
  assert.equal(run('video.src'), '旧的');
  run('ok=true; followCurrent()'); await flush();
  assert.match(run('video.src'), /stream\/fp/);
  assert.equal(el('#video-msg').hidden, true);
  Object.assign(el('#video'), { currentTime: 0, error: null });
  el('#video').fire('loadedmetadata');
  assert.equal(Math.floor(run('video.currentTime') * 25), 400);
  // 从提醒打开：还在第 0 帧，批注到了才跳
  run(`frame=0; reloadVideo(); seekFrame(320)`);
  Object.assign(el('#video'), { currentTime: 0 });
  el('#video').fire('loadedmetadata');
  assert.equal(run('frame'), 320);
  assert.equal(run('pendingSeek'), null);
});

test('放不了时说清楚原因：编码要换成 H.264，程序退出了，文件被移走了', async () => {
  const { run, el } = player(new Map());
  const msg = () => el('#video-msg').textContent;
  assert.equal(run(`codecName('avc1')`), 'H.264');
  assert.equal(run(`codecName('hvc1')`), 'H.265');
  assert.equal(run(`codecName('apcn')`), 'ProRes 422');
  assert.equal(run(`codecName('constructor')`), 'constructor');
  run(`let loads=0; const real=reloadVideo; reloadVideo=()=>{loads++;loadSeq++;}; fetch=async()=>({ok:true}); cur.codec='apch'; video.error={code:4}`);
  await run('onMediaError()'); // 先重新加载一次，免得刚好碰上对方重启
  assert.equal(run('loads'), 1);
  await run('onMediaError()');
  assert.match(msg(), /放不了 ProRes 422 HQ 编码的视频。请 小乙 重新导出成 H\.264/);
  assert.equal(run('videoOffline'), false);
  run(`openEditor('create')`);
  assert.match(el('#dialog-box').innerHTML, /不能写新的批注，已有的批注可以照常回复/);
  run(`fetch=async()=>{throw Error('断了')}; retriedAt=0`);
  await run('onMediaError()');
  assert.match(msg(), /连不上程序/);
  run(`S.peers[0].videos[0].missing=true; followCurrent()`);
  assert.match(msg(), /已经不在 小乙 的电脑上了/);
  run('S.peers[0].online=false; followCurrent()'); // 他下线了也一样，上线后不会自己恢复
  assert.match(msg(), /已经不在 小乙 的电脑上了/);
  run('S.peers[0].online=true');
  run(`S.peers[0].videos=null; followCurrent()`); // 列表还没取到，不能说文件没了，也不能说他不在线
  assert.match(msg(), /小乙 的文件列表还没取到/);
  run(`S.peers[0].online=false; followCurrent()`);
  assert.match(msg(), /小乙 的电脑不在线/);
  run('S.peers[0].online=true');
  // 原主人在线，但他那边已经没有了，存备份的同事不在线
  run(`let probes=0; fetch=async()=>{probes++;return {ok:true}}; S.peers[0].videos=[{fp:'fp',name:'片段.mp4',backup:true,version:1}]; followCurrent()`);
  assert.match(msg(), /小乙 那边已经没有这个文件了，存着备份的同事现在不在线/);
  assert.equal(run('probes'), 0); // 不用每次轮询都白试一次
  run(`S.peers[0].videos[0].holders=['小丙']; followCurrent()`); await flush();
  assert.equal(run('probes'), 1);
  run(`S.peers[0].videos=null; videoOffline=true; cur.backup=false; cur.owner='me'; followCurrent()`);
  assert.match(msg(), /已经不在你的共享文件夹里了/);
  run(`S.shareError='打不开'; followCurrent()`);
  assert.match(msg(), /共享文件夹打不开/);
  // 程序刚重新打开，自己的文件还没查完：不能说文件没了，查到了自己恢复
  run(`S.shareError=''; S.project.opening=true; followCurrent()`);
  assert.match(msg(), /共享文件夹还在准备.*好了以后会自动恢复/);
  run(`S.project.opening=false; S.project.scan={done:3,total:90}; cur.live=true; S.mine=[{fp:'别的',name:'别的.mp4',version:1}]; probes=0; followCurrent()`);
  assert.match(msg(), /共享文件夹还在准备/);
  assert.equal(run('[probes, !!cur.next].join()'), '0,false');
  run(`S.mine.push({fp:'fp',name:'片段.mp4',version:1}); followCurrent()`); await flush();
  assert.equal(run('probes'), 1);
  run(`S.mine[1].missing=true; videoOffline=true; followCurrent()`); // 查过一遍以后又在检查新放进来的，已经标着不在的就是不在了
  assert.match(msg(), /已经不在你的共享文件夹里了/);
});

test('文件中间坏了一段：先重新加载一次、接着放，又放不下去就说清楚，点时间轴能跳过去', async () => {
  const { run, el } = player(new Map(), { frame: 145 });
  const msg = () => el('#video-msg').textContent;
  const fail = async () => { run('video.error={code:3}'); await run('onMediaError()'); };
  run(`fetch=async()=>({ok:true}); let plays=0; video.play=async()=>{plays++}; playing=true; video.src='旧的'`);
  await fail();
  assert.match(run('video.src'), /stream/);
  assert.equal(msg(), '');
  Object.assign(el('#video'), { currentTime: 0, error: null });
  el('#video').fire('loadedmetadata');
  el('#video').fire('loadeddata'); // 出得来第一帧，不等于后面没坏
  assert.equal(run('[Math.floor(video.currentTime*25), plays].join()'), '145,1');
  await fail();
  assert.match(msg(), /放到 00:00:05:20 就放不下去了，文件的这一段可能坏了。请 小乙 重新导出一次；也可以点时间轴/);
  run(`video.src='坏的'; loadAnns=async()=>{}`);
  el('#timeline').getBoundingClientRect = () => ({ left: 0, width: 500 });
  el('#timeline').fire('click', { clientX: 400, currentTarget: el('#timeline'), target: { closest: () => null } });
  assert.match(run('video.src'), /stream/);
  assert.equal(run('[msg=mediaMsg, pendingSeek.frame].join()'), ',400');
  // 过了很久又断一次，不能当成文件坏了
  run('retriedAt=Date.now()-60000; loadSeq=0');
  await fail();
  assert.equal(msg(), '');
});

test('正在看的文件被同名的新导出换掉时提示，能切过去，写了一半的批注跟着走', async () => {
  const { run, el } = player(new Map(), { frame: 60 });
  run(`Object.assign(cur,{dir:'素材',live:true}); loadAnns=async()=>{}; reloadVideo=()=>{}; openEditor('create'); $('#ed-text').value='这一版的意见';
    const showFiles=(...list)=>{S.peers[0].videos=list.map(v=>({name:'片段.mp4',dir:'素材',group:'g',version:1,kind:'video',...v}))}`);
  const bar = () => el('#version-bar').innerHTML;
  run(`showFiles({fp:'fp'},{fp:'x',dir:'别处'}); followCurrent()`);
  assert.equal(bar(), '');
  run(`S.peers[0].scanning=true; showFiles({fp:'新的'}); followCurrent()`); // 对方还在整理文件，先不下结论
  assert.equal(bar(), '');
  run(`S.peers[0].scanning=false; followCurrent()`);
  assert.match(bar(), /这个文件刚换了新的一版，你看的还是旧版。/);
  assert.match(bar(), /切换/);
  await run('openNext()');
  assert.equal(run('cur.fp'), '新的');
  assert.equal(bar(), '');
  assert.match(el('#toast').textContent, /跟到了新的一版/);
  run(`mediaMsg=''; openEditor('create')`);
  assert.equal(run(`[$('#ed-text').value, editor.frame].join()`), '这一版的意见,60');
  // 特意打开已经不在的旧版本，不提示
  run(`closeEditor(); showFiles({fp:'旧的',missing:true},{fp:'新的',version:2}); selectVideo('b','旧的'); followCurrent()`);
  assert.equal(bar(), '');
});

test('主人收起来时轮询只带正在看的文件，换了新的一版照样认得出', async () => {
  const { run, el } = player(new Map());
  run(`Object.assign(cur,{dir:'.',live:true}); S.project.folded={b:1}; S.peers[0].videos=null;
    api=async()=>({project:{id:pid,peers:[{id:'b',videos:[{fp:'新的',name:'片段.mp4',dir:'.',version:1}]}]}}); followCurrent()`);
  await flush();
  assert.match(el('#version-bar').innerHTML, /刚换了新的一版/);
});

test('点正在看的文件自己的名字不重新加载；放不了的再试一次', () => {
  const { run } = player(new Map(), { frame: 200 });
  run(`let loads=0; reloadVideo=()=>{loads++}; editor={mode:'create'}; selectVideo('b','fp')`);
  assert.equal(run('loads'), 0);
  assert.equal(run('frame'), 200);
  assert.ok(run('editor'));
  run(`editor=null; mediaMsg='放不了'; selectVideo('b','fp')`);
  assert.equal(run('loads'), 1);
});

test('从提醒打开时找不到的文件出现了，原地换上，写了一半的回复不收', async () => {
  const { run } = player(new Map(), { frame: 320 });
  run(`let loads=0; reloadVideo=()=>{loads++}; fetch=async()=>({ok:true}); cur.placeholder=true; cur.frames=0; videoOffline=true; mediaMsg='不在线';
    replyDraft={root:'r',text:'写到一半',atts:[],mentions:[]}; S.peers[0].videos[0].frames=900; followCurrent()`);
  await flush();
  assert.equal(run('loads'), 1);
  assert.equal(run('replyDraft?.text'), '写到一半');
  assert.equal(run('[cur.placeholder,cur.frames,frame].join()'), 'false,900,320');
});

// ---------- 批注栏 ----------

function panel(items = '[]') {
  const app = load();
  app.run(`cur={fp:'fp',owner:'b',kind:'video',name:'片段.mp4',fps:25,frames:500}; let server={items:${items},deleted:[],version:1};
    api=async()=>structuredClone(server); const ann=(id,o={})=>({id,author:'b',authorName:'小乙',created:1,history:[{content:{text:id}}],...o,content:{text:id,frame:10,...o.content}})`);
  app.list = () => app.el('#comment-list').innerHTML;
  return app;
}

test('当前文件的批注没变就不重画；打拼音时等这几个字打完再画', async () => {
  const { run, el } = panel();
  await run(`server.items=[ann('甲')]; loadAnns()`);
  run('let draws=0; const paint=renderComments; renderComments=()=>{draws++;paint()}');
  await run('server.version=2; loadAnns()'); // 别的文件来了批注
  assert.equal(run('draws'), 0);
  assert.equal(run('annVersion'), 2);
  await run(`server.version=3; server.items.push(ann('乙')); loadAnns()`);
  assert.equal(run('draws'), 1);

  run(`const later=[]; setTimeout=(fn)=>later.push(fn); takeReply('甲',{root:'甲',edit:null,text:'好的ma',atts:[],mentions:[]})`);
  const ta = { isConnected: true };
  run('document').activeElement = ta;
  el('#comment-list').fire('compositionstart', { target: ta });
  const before = el('#comment-list').innerHTML;
  await run(`server.version=4; server.items.push(ann('丙')); loadAnns()`);
  assert.equal(el('#comment-list').innerHTML, before);
  el('#comment-list').fire('compositionend', { target: ta });
  run('later.forEach(fn=>fn())');
  assert.match(el('#comment-list').innerHTML, /丙/);
});

test('原批注被删时回复框和内容都留着，说明发不出去；点别处不收，换文件再回来还在', async () => {
  const { run, el, list } = panel();
  await run(`server.items=[ann('甲'),ann('乙')]; loadAnns()`);
  run(`takeReply('甲',{root:'甲',edit:null,text:'写了三十多个字',atts:[],mentions:[]}); renderComments()`);
  assert.doesNotMatch(list(), /发不出去/);
  await run(`server.version=2; server.items=[ann('乙')]; loadAnns()`);
  assert.match(list(), /原批注已被作者删除/);
  assert.match(list(), /发不出去了。需要的话先把文字复制走/);
  assert.match(list(), /写了三十多个字/);
  assert.doesNotMatch(list(), /data-rb="send"/);
  assert.match(el('#toast').textContent, /被作者删除了/);
  const doc = run('document');
  doc.fire('click', { target: { closest: () => null } });
  assert.ok(run('replyDraft'));
  run('stashReply(true); annVersion=null');
  await run('loadAnns()');
  assert.equal(run('replyDraft?.text'), '写了三十多个字');
  // 要回复的那条回复被删、原批注还在：改成回复原批注
  await run(`dropReply(); server={version:3,deleted:[],items:[ann('乙'),ann('丁',{replyTo:'乙'})]}; loadAnns()`);
  run(`takeReply('乙',{root:'乙',edit:null,text:'收到',atts:[],mentions:[]}); replyTo(anns.items[1])`);
  await run(`server.version=4; server.items.pop(); loadAnns()`);
  assert.equal(run('replyDraft.to'), null);
  assert.match(list(), /data-rb="send"/);
});

test('截图还没传到时先占位，每次轮询再取一次，到了自己换上', async () => {
  const { run } = panel();
  run(`anns.items=[ann('甲',{content:{shot:'1.png'}})]; let here=false; loadImg=async()=>{ if(!here) throw Error('没有'); return {width:360,height:640}; }`);
  const box = { classList: new Set() };
  box.classList.remove = box.classList.delete;
  const cv = { dataset: { id: '甲' }, parentElement: box, getContext: run('document').createElement().getContext };
  run('globalThis').cv = cv;
  await run('drawThumb(cv)');
  assert.equal(box.classList.has('waiting'), true);
  assert.match(run('cardHTML(anns.items[0],[])'), /截图还没传到/);
  run('document').querySelectorAll = (sel) => (sel.includes('.waiting') ? [{ getBoundingClientRect: () => ({ top: 0, bottom: 10 }), querySelector: () => cv }] : []);
  run('here=true; retryImages()');
  await flush();
  assert.equal(box.classList.has('waiting'), false);
  assert.match(run('cardHTML(anns.items[0],[])'), /width="360" height="640"/); // 重画时按真实比例占位，列表不跳
});

test('没有画面时点批注显示当时的截图，走开、换文件就收起来；平时也能看大图', async () => {
  const { run, el } = panel();
  run(`anns.items=[ann('甲',{content:{shot:'1.png',frame:123}})]; loadImg=async()=>({src:'/图',width:16,height:9}); layoutVideo=()=>{}; showMsg('小乙 的电脑不在线')`);
  assert.equal(el('#video-msg').hidden, false);
  run(`focusAnn('甲')`); await flush();
  assert.equal(el('#shot').src, '/图');
  assert.equal(el('#shot').hidden, false);
  assert.equal(el('#video-msg').hidden, true);
  assert.match(el('#shot-note').textContent, /帧 123/);
  run('seekFrame(200)');
  assert.equal(el('#shot').hidden, true);
  assert.equal(el('#video-msg').hidden, false);
  run(`focusAnn('甲')`); await flush();
  run(`loadAnns=async()=>{}; S.peers[0].videos.push({fp:'没了',name:'没了.mp4',group:'g9',version:1,missing:true}); selectVideo('b','没了')`);
  assert.equal(el('#shot').hidden, true);
  run(`showMsg(''); cur.kind='video'`);
  await run(`openShot(ann('甲',{content:{shot:'1.png',frame:123,text:'<b>看这里</b>'}}))`);
  assert.equal(run('modalKind'), 'shot');
  assert.match(el('#modal-box').innerHTML, /帧 123.*&lt;b&gt;看这里/s);
});

test('点标记、发布以后，批注栏滚到那一条', async () => {
  const { run, el } = panel();
  const list = el('#comment-list');
  list.scrollTop = 0;
  list.getBoundingClientRect = () => ({ top: 100, bottom: 700 });
  const card = { dataset: { id: '甲' }, classList: { toggle() {} }, getBoundingClientRect: () => ({ top: 1500, bottom: 1620 }) };
  run('document').querySelectorAll = (sel) => (sel.includes('.card') ? [card] : []);
  run(`anns.items=[ann('甲')]; focusAnn('甲')`);
  assert.equal(list.scrollTop, 920);
  card.getBoundingClientRect = () => ({ top: 300, bottom: 420 }); // 已经看得见就不动
  run(`focusAnn('甲')`);
  assert.equal(list.scrollTop, 920);
});

// ---------- 其他 ----------

test('状态还没取到时，在搜索框里打字、点顶上的按钮都不报错', async () => {
  const { run, el } = load();
  run('S=null');
  el('#media-search').value = '片段';
  await el('#media-search').listeners.input();
  for (const id of ['#btn-help', '#btn-people', '#btn-settings', '#btn-add', '#btn-inbox', '#btn-downloads', '#btn-annotate', '#btn-play']) el(id).onclick();
  press(run, 'c');
  assert.equal(run('modalKind'), null);
});

test('切换标签页时程序正好退出了：不报错，恢复后点文件照常打开', async () => {
  const { run, el } = load();
  run(`reloadVideo=loadAnns=renderComments=()=>{}; const jia=S.project; let down=true;
    api=async()=>{ if(down) throw Error('断了'); return {...S,project:jia}; };
    views.set('甲',{owner:'b',fp:'fp',frame:40}); pid='乙'; S.projects=[{id:'甲',name:'甲'},{id:'乙',name:'乙'}]; S.project={id:'乙'}`);
  // 上一个项目的提示不留在新的标签页上；和项目无关的还在
  run(`S.shareError=S.project.shareError='打不开乙的文件夹'; S.project.notice='乙的批注记录坏了'; renderProjectBars(); $('#auto-bar').hidden=false`);
  assert.equal(el('#share-error').hidden || el('#notice-bar').hidden, false);
  assert.equal(await run(`switchProject('甲')`), true);
  assert.equal(run('S.project'), null);
  assert.equal(run('cur'), null);
  assert.ok(el('#share-error').hidden && el('#notice-bar').hidden && el('#auto-bar').hidden);
  run(`S.notice='设置文件坏了'; renderProjectBars()`);
  assert.equal(el('#notice-bar').hidden, false);
  el('#btn-share-change').onclick();
  run(`onHelpClick({target:{closest:()=>({dataset:{topic:'0'}})}})`);
  assert.equal(run('modalKind || tour'), null);
  run('down=false; setState({...S,project:jia})');
  assert.equal(await run(`openListedVideo('b','fp')`), true);
  assert.equal(run('cur.fp'), 'fp');
  // 退出了唯一的项目，它的提示也收起来
  run(`S.shareError=S.project.shareError='打不开甲的文件夹'; renderProjectBars(); api=async()=>({me:S.me,projects:[],perms:{},formats:S.formats})`);
  assert.equal(el('#share-error').hidden, false);
  await run('refresh()');
  assert.equal(el('#share-error').hidden, true);
  assert.equal(run('modalKind'), 'pick');
});

test('改名、归版本、改正文件名都用打开窗口时的文件和项目', async () => {
  const { run, el } = load();
  run(`const sent=[]; api=async(p,o)=>{ if(o) sent.push([p,JSON.parse(o.body)]); return {}; }; refresh=async()=>{}; askConfirm=async()=>true;
    const first={fp:'第一个',group:'g1',name:'EP_v02.mp4',version:6,kind:'video',versions:2}; cur={fp:'别的',group:'g2',name:'别的.mp4',kind:'video'}`);
  run(`openRename(first,'甲',[first]); pid='乙'`);
  el('#rn-name').value = '新名字';
  await el('#rn-ok').onclick();
  run(`openAdjustVersion(first,'甲',[first])`);
  await el('#vm-ok').onclick();
  await run(`fixVersionName(first,'甲')`);
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent.map(([p,b])=>[p,b.group,b.fp]))')).map(([p, g, f]) => [p, g || f]),
    [['/api/p/甲/versions/rename', 'g1'], ['/api/p/甲/versions/move', '第一个'], ['/api/p/甲/versions/fixname', '第一个']]);
});

test('改名时名称哪里不行就地说明，不发给程序：不能空着、太长，不能有 / 这类字符，不能以句点开头或结尾', async () => {
  const { run, el } = load();
  run(`const sent=[]; api=async(p,o)=>{ if(o) sent.push(JSON.parse(o.body)); return {}; }; refresh=async()=>{};
    const v={fp:'a',group:'g',name:'EP_v02.mp4',version:2,kind:'video'}; openRename(v,pid,[v])`);
  const input = el('#rn-name');
  el('#rn-files').checked = true;
  const why = (name) => { input.value = name; input.fire('input'); return el('#rn-err').textContent; };
  assert.equal(why('第3季 预告.最终'), ''); // 句点在中间没关系
  assert.match(el('#rn-preview').innerHTML, /第3季 预告\.最终_v02\.mp4/);
  for (const name of ['.预告', '预告.', ' .预告', '预告. ', '...']) assert.equal(why(name), '名称不能以句点开头或结尾', name);
  assert.equal(el('#rn-preview').innerHTML, '');
  await el('#rn-ok').onclick();
  assert.equal(run('sent.length'), 0);
  assert.equal(run('modalKind'), 'rename');
  assert.equal(why('  '), '名称不能为空');
  assert.match(why('第3季/预告'), /不能包含 \\ \/ :/);
  assert.match(why('字'.repeat(101)), /最多 100 个字/); // 原来的文件名就这么长，输入框拦不住
  why(' 预告 ');
  await el('#rn-ok').onclick();
  assert.equal(run('sent[0].name'), '预告');
  assert.equal(run('modalKind'), null);
});

test('“改正”提示可以忽略，记在浏览器里', () => {
  const storage = new Map();
  let app = load(storage);
  const show = () => { app.run(`cur={fp:'f6',owner:'me',name:'EP_v02.mp4',fileVer:2,version:6,group:'g',kind:'video'}; renderVersionBar()`); return app.el('#version-bar').innerHTML; };
  assert.match(show(), /改正.*忽略/s);
  app.run(`ignoreFix('f6')`);
  assert.equal(app.el('#version-bar').hidden, true);
  app = load(storage);
  assert.equal(show(), '');
});

test('导出的网页里自己的名字不带“（我）”；不是今年的日期带年份', async () => {
  const { run, output } = load();
  run(`cur={name:'样片.mp4',kind:'video',version:1,fps:25,owner:'b'}; anns.items=[
    {id:'a',author:'me',created:new Date(2020,4,6,7,8).getTime(),history:[{content:{text:'调亮'}}],content:{text:'调亮',frame:100}},
    {id:'r',author:'b',authorName:'小乙',created:2,replyTo:'a',quote:{text:'别的回复',author:'me'},history:[{content:{text:'收到'}}],content:{text:'收到',frame:100}}]`);
  await run('exportAnnotations()');
  const html = await output.blob.text();
  assert.doesNotMatch(html, /（我）/);
  assert.match(html, /小甲/);
  assert.match(html, /回复 小甲：/);
  assert.match(html, /2020-5-6 07:08/);
  assert.equal(run('nameOf("me")'), '小甲（我）');
  assert.doesNotMatch(run('fmtTime(Date.now())'), /^\d{4}-/);
});

test('同事的数据拼进网页之前都转义过，类型不认识的按文件名算', async () => {
  const { run, el } = load();
  const bad = `"><i>坏</i>`;
  run('globalThis').bad = bad;
  run(`const v={fp:bad,kind:bad,name:bad+'.mp4',title:bad,dir:bad,group:bad,version:1,versions:2,fileVer:3,size:1,codec:bad,holders:[bad],backup:true,suggest:bad,frames:100};
    setState({...S, os:'darwin', addrs:[bad], version:bad, downloads:[{id:bad,name:bad,peerName:bad,state:'failed',err:bad,failed:[bad],location:bad,project:pid}], projects:[{id:bad,name:bad,unread:1,code:bad,shareDir:bad,lead:bad,leadName:bad,auto:{on:true,limitMB:1}}],
      project:{id:pid,name:bad,code:bad,shareDir:bad,info:{lead:bad,leadName:bad},autoBackup:{on:true,limitMB:1},mine:[v],outsiders:[{name:bad,code:bad,addr:bad,version:bad}],
        peers:[{id:bad,name:bad,online:true,files:true,videos:[v]}],people:[{id:bad,name:bad,code:bad,online:true,addr:bad,version:bad}]}});
    indexPeople(); inboxes.set(pid,{items:[{id:bad,ann:bad,root:bad,kind:'comment',time:1,author:bad,authorName:bad,text:bad,frame:1,video:{fp:bad,name:bad,owner:bad}}]});
    const item=(id,o={})=>({id:id+bad,author:bad,authorName:bad,created:1,canEdit:true,history:[{time:1,content:{text:bad}},{time:2,content:{text:bad}}],...o,content:{text:bad,frame:1,shot:bad,attachments:[bad],mentions:[bad]}});
    cur={...v,kind:kindOfV(v),owner:bad,ownerName:bad,next:v}; annVersion=1; anns={items:[item('a'),item('r',{replyTo:'a'+bad,quote:{author:bad,authorName:bad,text:bad+'2'}}),item('o',{replyTo:bad,quote:{author:bad,authorName:bad,text:bad}})],deleted:[{authorName:bad,time:1}]};
    expanded.add('a'+bad); expanded.add(bad); replyDraft={root:'a'+bad,text:bad,atts:[bad],mentions:[],to:{id:'r'+bad,name:bad}}`);
  const shown = [];
  const look = (what, sel) => { run(what); shown.push([what, el(sel).innerHTML]); };
  look('renderVideos()', '#video-list');
  look('renderTabs()', '#tabs');
  look('renderComments()', '#comment-list');
  shown.push(['markers', el('#tl-markers').innerHTML]);
  look('renderTitle()', '#video-title');
  look('renderVersionBar()', '#version-bar');
  look('cur.owner="me"; renderVersionBar()', '#version-bar');
  look('openInbox()', '#inbox-list');
  look('openPeople()', '#people-list');
  shown.push(['outsiders', el('#outsiders').innerHTML]);
  look('openSetup()', '#modal-box');
  look('openDownloads()', '#dl-list');
  look(`openAdjustVersion({...v,kind:'video',group:'别的'},pid,[v])`, '#modal-box');
  look(`openRename({...v,kind:'video'},pid,[v])`, '#modal-box');
  look(`$('#rn-name').value=bad; tell(bad)`, '#dialog-box');
  look(`mentionPop.items=[{name:bad,code:bad}]; mentionPop.ta=$('#ed-text'); renderMention()`, '#mention-pop');
  await run(`imageDataURL=async()=>'data:'; exportAnnotations()`);
  for (const [what, html] of shown) {
    assert.ok(html.length > 5, `${what} 没有内容`);
    assert.ok(!html.includes('<i>坏'), `${what}：${html.slice(Math.max(0, html.indexOf('<i>坏') - 120), html.indexOf('<i>坏') + 20)}`);
  }
  assert.equal(run('cur.kind'), 'video');
});

// ---------- 传输、更新、按钮文字 ----------

const jobs = `const job=(state,o={})=>({id:state+(o.n||''),project:'甲',peer:'b',peerName:'小乙',name:'片子.mov',state,files:1,done:0,saved:0,size:100,got:0,location:'/x',...o});`;

test('传输里每种状态都说清楚在等什么、为什么没成功、能点什么', () => {
  const { run } = load();
  run(jobs);
  const row = (js) => { const r = JSON.parse(run(`JSON.stringify(dlRow(${js}))`)); return `${r['dl-head']}|${r['dl-state']}|${r['dl-info']}|${r['dl-notes']}|${r['dl-btns']}`.replace(/<svg.*?<\/svg>/g, '').replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' '); };
  assert.match(row(`job('waiting',{wait:'在等 小王 上线'})`), /等待中[^]*在等 小王 上线，上线后自动接着备份[^]*取消/);
  assert.match(row(`job('checking',{got:100})`), /核对中[^]*正在核对内容/);
  assert.match(row(`job('removing',{done:1,saved:1})`), /正在删除[^]*移到废纸篓/);
  assert.match(row(`job('failed',{err:'「片子.mov」已经被替换或删除',failedN:1})`), /没备份成功[^]*已经被替换或删除[^]*重试[^]*移除/);
  const part = row(`job('partial',{dir:true,files:9,done:2,saved:2,got:10,failedN:7,failed:['甲：没有权限','<b>乙：没有了']})`);
  assert.match(part, /7 个没备份成功[^]*甲：没有权限[^]*另外还有 5 个没备份成功[^]*重试 打开 删除 移除/);
  assert.match(row(`job('canceled',{got:50})`), /已取消[^]*没传完的部分还留着，点“重试”接着传，点“移除”才删掉/);
  assert.doesNotMatch(row(`job('canceled')`), /没传完/);
  assert.match(row(`job('done',{done:1,saved:0,got:100})`), /手动[^|]*\|\|[^|]*没有重复备份\|\| *打开 移除/); // 不是这次备份来的，不给“删除”
  assert.doesNotMatch(run(`dlHTML(dlRow(job('failed',{name:'<img onerror=1>',err:'<script>'})))`), /<img|<script/);
});

test('备份结束提示一次；没成功的不被后来成功的盖掉，重试又没成功再提示；自己取消的、打开网页前就结束的不提示', () => {
  const { run, el } = load();
  run(`${jobs} S.project.autoBackup={}; const show=(...l)=>{S.downloads=l;renderDownloads()}; show(job('failed',{n:0,doneAt:1}))`);
  const bar = el('#dl-done-bar');
  assert.equal(bar.hidden, true);
  assert.match(el('#btn-downloads').title, /1 项没备份成功/);
  run(`show(job('failed',{n:1,doneAt:2,err:'对方已经没有这个文件了'}),job('done',{n:2,doneAt:2}))`);
  assert.equal(bar.hidden, false);
  assert.match(el('#dl-done-text').textContent, /「片子\.mov」没备份成功：对方已经没有这个文件了。另外 1 项备份好了/);
  run(`show(job('failed',{n:1,doneAt:2,err:'对方已经没有这个文件了'}),job('done',{n:3,doneAt:3}))`);
  assert.match(el('#dl-done-text').textContent, /没备份成功/);
  run(`show(job('running',{id:'failed1'}))`); // 点了重试
  assert.equal(bar.hidden, true);
  run(`show(job('failed',{n:1,doneAt:9,err:'又断了'}))`);
  assert.match(el('#dl-done-text').textContent, /又断了/);
  run(`hideDlBar(); show(job('canceled',{n:5}))`);
  assert.equal(bar.hidden, true);
  run(`openModal('setup','设置'); show(job('done',{n:6,doneAt:10}))`); // 开着别的窗口时不顶掉
  assert.equal(run('modalKind'), 'setup');
  assert.equal(bar.hidden, false);
});

test('删除、移除的结果照实说：移走几个、有几个不在原来的位置', () => {
  const { run } = load();
  const said = (r) => run(`movedText(${r})`);
  assert.equal(said('{moved:1,missing:0}'), '已移到废纸篓');
  assert.equal(said('{moved:3,missing:2}'), '3 个文件已移到废纸篓。另外 2 个不在原来的位置，没有动');
  assert.equal(said('{moved:0,missing:1}'), '文件不在原来的位置了，只移除了记录');
  assert.equal(said("{moved:0,missing:0,note:'在本机改过，保留了'}"), '在本机改过，保留了');
  run(`S.os='windows'`);
  assert.equal(said('{moved:1}'), '已移到回收站');
});

test('更新：点“稍后”照常能用；要更新才能继续同步时提示一直留着，但弹窗也能推迟，不打断正在做的事', async () => {
  const { run, el } = load();
  run(`api=async()=>({}); S.version='0.8.0'; S.update={supported:true,ready:true,latest:'0.9.0',by:['小王']}; $('#video').paused=true`);
  const bar = () => { run('renderUpdate()'); return el('#update-bar').hidden ? '' : el('#update-text').textContent + el('#update-actions').innerHTML; };
  assert.match(bar(), /0\.9\.0 已经下载好[^]*更新[^]*稍后/);
  run('postponeUpdate()');
  assert.equal(bar(), '');
  run(`S.update.must=true; S.mismatch=[{name:'小王',newer:true},{name:'老赵',newer:false}]`);
  assert.match(bar(), /小王 用的是新版本，更新后才能继续和他同步/);
  assert.doesNotMatch(bar(), /稍后/);
  run(`document.hidden=false; S.update.urge=true; editor={}; urgeUpdate()`);
  assert.equal(run('modalKind'), null); // 正在写批注
  run('editor=null; urgeUpdate()');
  assert.equal(run('modalKind'), 'urge');
  assert.match(el('#modal-box').innerHTML, /先不更新也能用，只是看不到他的新内容[^]*稍后/);
  press(run, 'Escape');
  assert.equal(run('modalKind'), null);
  assert.match(bar(), /更新后才能继续/);
  // 换不上的给下载，不给“更新”
  run(`S.update.blocked='没有权限'; S.update.download='/download/x.zip'`);
  assert.match(bar(), /不能自动换上：没有权限[^]*href="\/download\/x\.zip"/);
  assert.doesNotMatch(el('#update-actions').innerHTML, /data-act="apply"/);
});

test('更新说明：提示条、弹窗、“设置”里都有“说明”，叠在窗口上面显示；清单里没写说明的不出现', () => {
  const { run, el } = load();
  run(`api=async()=>({}); S.version='0.8.0'; S.update={supported:true,ready:true,latest:'0.9.0',by:['小王']}; $('#video').paused=true`);
  const click = (id, act) => run(`$('${id}').onclick({target:{closest:()=>({dataset:{${act}:'notes'}})}})`);
  run('renderUpdate()');
  assert.doesNotMatch(el('#update-actions').innerHTML, /说明/);
  run(`S.update.notes=[{version:'0.9.0',groups:[{title:'新功能',items:['列表能换<升序>','能看说明']},{title:'修复',items:['不再中断']}]}]; renderUpdate()`);
  assert.match(el('#update-actions').innerHTML, /说明[^]*更新[^]*稍后/);
  click('#update-actions', 'act');
  assert.match(el('#dialog-box').innerHTML, /0\.9\.0 更新了什么[^]*<h3>新功能<\/h3><ul><li>列表能换&lt;升序&gt;<\/li><li>能看说明<\/li><\/ul><h3>修复<\/h3><ul><li>不再中断<\/li>/);
  assert.doesNotMatch(el('#dialog-box').innerHTML, /note-dot/, '只有一版时没有圆点');
  run('closeDialog(true)');

  // 跳过了几版：先显示最新的；圆点从左到右由旧到新，点了切换
  run(`S.update.notes.push({version:'0.8.1',groups:[{title:'改进',items:['旧的改进']}]}); showNotes()`);
  const html = el('#dialog-box').innerHTML;
  assert.deepEqual([...html.matchAll(/class="note-(page|dot)( on)?" data-ver="([^"]*)"/g)].map((m) => m.slice(1).join('')), ['page on0.9.0', 'pageundefined0.8.1', 'dotundefined0.8.1', 'dot on0.9.0'].map((t) => t.replace('undefined', '')));
  run(`var parts=['0.9.0','0.8.1'].map((ver)=>({...document.createElement(),dataset:{ver}})); document.querySelectorAll=()=>parts`);
  el('#dialog-box').fire('click', { target: { closest: (s) => (s === '.note-dot' ? { dataset: { ver: '0.8.1' } } : null) } });
  assert.equal(el('#dialog-box h2').textContent, '0.8.1 更新了什么');
  assert.equal(run(`parts.map((p)=>p.classList.contains('on')).join()`), 'false,true');
  run('document.querySelectorAll=()=>[]; closeDialog(true)');

  run('document.hidden=false; S.update.urge=true; urgeUpdate()');
  assert.match(el('#modal-box').innerHTML, /data-urge="notes"/);
  click('#modal-box', 'urge');
  assert.equal(run('modalKind + !!dialog'), 'urgetrue', '看说明不会关掉弹窗');
  run('closeDialog(true); closeModal()');

  // 已经是最新时，“设置”里看到的是正在用的这一版的
  run(`S.update={supported:true,ready:false,checked:1,notes:[{version:'0.8.0',groups:[{title:'新功能',items:['能看说明']}]}]}; renderUpdateSettings()`);
  assert.match(el('#su-update').innerHTML, /看看 0\.8\.0 更新了什么[^]*说明[^]*检查/);
  run('renderUpdate()');
  assert.equal(el('#update-bar').hidden, true);
});

test('点“更新”马上显示正在更新；没换成时说原因，程序照常用', async () => {
  const { run, el } = load();
  run(`let end; api=()=>new Promise((ok,no)=>{end={ok,no}}); S.version='0.8.0'; S.update={supported:true,ready:true,latest:'0.9.0'}; const going=applyUpdate()`);
  await flush();
  assert.match(el('#update-text').textContent, /正在更新到 0\.9\.0/);
  run(`end.no(Error('新版本在这台电脑上打不开，已经换回 0.8.0'))`);
  await run('going');
  assert.match(el('#dialog-box').innerHTML, /没有更新成功：新版本在这台电脑上打不开/);
  assert.match(el('#update-text').textContent, /已经下载好/);
});

test('按钮都是图标加两个字，网页里没有已经去掉的功能和旧说法', () => {
  const guidePage = web('guide.html');
  for (const label of ['下载', '前往', '复制', '切换']) assert.ok(guidePage.includes('</svg>' + label), label);
  assert.match(guidePage, /点“开始”/);
  assert.doesNotMatch(guidePage, /都点“允许”/);
  const files = fs.readdirSync(__dirname).filter((f) => /\.(js|html)$/.test(f) && !/^(lib-|home)/.test(f)); // 资产库的在 lib.test.cjs 里查
  for (const f of files) {
    const text = web(f);
    const labels = [...text.matchAll(/\bbtn\((?:'[\w-]+'|[^,()]+), '([^']*)'/g), ...text.matchAll(/<use href="#i-[\w-]+"\/><\/svg><span>([^<$]*)<\/span>/g)].map((m) => m[1]);
    for (const t of labels) if (t !== '提个bug') assert.equal([...t].length, 2, `${f}：${t}`); // 用户点名要这样写
    assert.doesNotMatch(text.replace(/\/\/.*$/gm, ''), /昵称|分享目录|共享目录|备份目录|启动服务|恢复服务|暂停服务|拿一份|S\.paused/, f);
  }
});

test('“上传”的位置：没有文件时和“打开”放在一起，有文件时在“我的分享”旁边；打不开时不出现', () => {
  const { run, el } = load();
  const list = () => { run('lastListKey=""; renderVideos()'); return el('#video-list').innerHTML; };
  const count = (html) => html.split('data-side="upload"').length - 1;
  let html = list();
  assert.equal(count(html), 1);
  assert.match(html, /<div class="row"><button[^>]*data-side="upload"[^>]*>[^]*?<\/button><button[^>]*data-side="open"/);
  run(`S.mine=[{name:'我的.mp4',fp:'m',group:'m',version:1,kind:'video'}]`);
  html = list();
  assert.equal(count(html), 1);
  assert.match(html, /<div class="mine-head"[^]*?我的分享<\/span>[^]*?<\/button><button[^>]*data-side="upload"[^]*?class="group-total">1</);
  assert.doesNotMatch(html, /data-side="open"/);
  run(`collapsedFor(pid).add('me'); S.project.folded={me:1}; S.mine=[]`);
  assert.equal(count(list()), 1, '收起来也能上传');
  run(`collapsedFor(pid).clear(); delete S.project.folded; S.shareError='打不开'`);
  assert.equal(count(list()), 0);
});

// 假的 XMLHttpRequest：记下每次发送，由用例决定什么时候有结果
const fakeXHR = `const sent=[]; XMLHttpRequest=class{ constructor(){this.upload={};this.headers={}} open(m,u){this.url=u} setRequestHeader(k,v){this.headers[k]=v}
  send(f){this.file=f;sent.push(this)} abort(){this.aborted=true;this.onabort()} reply(status,body){this.status=status;this.responseText=typeof body==='string'?body:JSON.stringify(body);this.onload()} };
  const F=(name,size=100)=>({name,size,lastModified:7}); const toasts=[]; toast=(t)=>{toasts.push(t)}; refresh=async()=>{};`;

test('上传一个接一个，进度写在“我的分享”下面；换到别的项目接着传；另存、重复、没成功的一起说清楚', async () => {
  const { run, el } = load();
  run(fakeXHR);
  run(`const task=startUpload('甲',[F('一.mp4'),F('二 #1.mp4'),F('三.mp4'),F('四.mkv')])`);
  assert.equal(run('sent.length'), 1);
  assert.equal(run('sent[0].headers["X-LanFrame"]'), '1');
  assert.match(el('#video-list').innerHTML, /正在上传 一\.mp4 0%（1 \/ 4）[^]*data-side="stop-upload"/);
  run('sent[0].upload.onprogress({loaded:55})');
  assert.equal(el('#up-text').textContent, '正在上传 一.mp4 55%（1 / 4）');
  run(`pid='乙'; sent[0].reply(200,{name:'一.mp4',had:false})`);
  await run('0');
  assert.equal(run('sent[1].url'), '/api/p/甲/upload?name=%E4%BA%8C%20%231.mp4&mtime=7');
  assert.equal(run('uploadText()'), '', '别的项目里不显示');
  run(`pid='甲'; sent[1].reply(200,{name:'二 #1 (1).mp4',had:false})`);
  await run('0');
  run(`sent[2].reply(200,{name:'旧的三.mp4',had:true})`);
  await run('0');
  run(`sent[3].reply(400,'这种格式这里放不了')`);
  await run('task');
  assert.equal(run('uploads.size'), 0);
  assert.match(el('#dialog-box').innerHTML, />已上传 2 个文件到「甲」的“分享”文件夹。\n\n二 #1\.mp4：存成了 二 #1 \(1\)\.mp4\n三\.mp4：已经有了，就是 旧的三\.mp4，没有再存一份\n四\.mkv：这种格式这里放不了</);
});

test('上传可以取消，传的时候再选的接在后面，关网页之前要问', async () => {
  const { run } = load();
  run(fakeXHR);
  run(`let asked=0; const leave=()=>{asked=0; window.fire('beforeunload',{preventDefault(){asked++}}); return asked};`);
  assert.equal(run('leave()'), 0);
  run(`const task=startUpload('甲',[F('一.mp4')]); startUpload('甲',[F('二.mp4'),F('三.mp4')])`);
  assert.equal(run('leave()'), 1);
  run(`sent[0].reply(200,{name:'一.mp4',had:false})`);
  await run('0');
  assert.equal(run('sent.length'), 2);
  run(`stopUpload('甲')`);
  await run('task');
  assert.equal(run('sent.length'), 2, '取消以后后面的不再传');
  assert.equal(run('sent[1].aborted'), true);
  assert.equal(run('dialog'), null);
  assert.equal(run('toasts.join()'), '「甲」已取消上传，已传好的 1 个文件保留');
  assert.equal(run('leave()'), 0);
});

const goneFile = (name, more) => ({ name, fp: name, group: name, version: 1, kind: 'video', size: 2048, ...more });

test('误删的先问原主人，备份的人那边等他确认了才问；“稍后”收起来，有新的再提示', () => {
  const { run, el } = load();
  const show = (project) => { run(`Object.assign(S.project, ${JSON.stringify({ lost: [], unwanted: [], ...project })}); renderGone()`); return el('#gone-bar').hidden ? '' : el('#gone-text').textContent; };
  assert.equal(show({}), '');
  assert.equal(show({ lost: [goneFile('片子.mp4', { holders: ['小乙', '小丙'] })] }), '你分享的「片子_v01」已经不在了，小乙、小丙那里还有备份。是误删的话，可以恢复。');
  const click = (act) => run(`$('#gone-actions').listeners.click({target:{closest:()=>({dataset:{gone:'${act}'}})}})`);
  click('later');
  assert.equal(el('#gone-bar').hidden, true);
  assert.match(show({ lost: [goneFile('片子.mp4', { holders: ['小乙'] }), goneFile('另一个.mp4', { holders: ['小乙'] })] }), /「另一个_v01」已经不在了/);
  assert.equal(show({ unwanted: [goneFile('甲.mp4', { origin: 'b', originName: '小乙' }), goneFile('乙.mp4', { origin: 'b', originName: '小乙' })] }),
    '小乙删除了「甲_v01」等 2 个文件，确认不要了。你这里还有备份，要清理吗？');
  run(`S.project=null; renderGone()`);
  assert.equal(el('#gone-bar').hidden, true, '没有项目时收起来');
});

test('自己删掉、同事还有备份的文件：“链接”左边是“通知”，通知过的变灰，别的文件没有', () => {
  const { run } = load();
  const button = (v, dropped = []) => run(`Object.assign(S.project, { dropped: ${JSON.stringify(dropped)} }); backupButton(${JSON.stringify(goneFile('片子.mp4', v))}, S.me.id)`);
  assert.match(button({ backup: true, holders: ['<小乙>', '小丙'] }), /data-vtool="tell" title="告诉&lt;小乙&gt;、小丙[^]*通知/);
  assert.match(button({ old: true, holders: ['小乙'] }), /data-vtool="tell"/);
  assert.match(button({ backup: true, holders: ['小乙'] }, ['片子.mp4']), /<button disabled title="已通知小乙[^]*已通知/);
  for (const v of [{}, { backup: true, holders: [] }, { holders: ['小乙'] }, { backup: true, missing: true, holders: ['小乙'] }]) assert.equal(button(v), '', JSON.stringify(v));
});

test('通知清理：先提醒可能是误删，确认了才发', async () => {
  const { run } = load();
  run(`const posts=[], toasts=[], asked=[]; api=async(p,o)=>{posts.push([p,JSON.parse(o.body).fps.join()]);return{}}; refresh=async()=>{}; toast=(t)=>toasts.push(t);
    let yes=false; askConfirm=async(...a)=>{asked.push(a); return yes}; cur={owner:S.me.id,fp:'x'}; findVideo=()=>({v:${JSON.stringify(goneFile('片子.mp4', { backup: true, holders: ['小乙'] }))}})`);
  await run('tellHolders()');
  assert.equal(run('posts.length'), 0, '点了取消');
  assert.match(run('asked[0].at(-1).warn'), /误删/);
  run('yes=true');
  await run('tellHolders()');
  assert.deepEqual(JSON.parse(run('JSON.stringify(posts)')), [['/api/p/甲/gone/drop', 'x']]);
  assert.equal(run('toasts.join()'), '已通知小乙');
});

test('误删和清理的窗口：只处理勾选的，发给打开窗口时的项目，名字都转义', async () => {
  const { run, el } = load();
  run(`const posts=[]; api=async(p,o)=>{const {fps}=JSON.parse(o.body);posts.push([p,fps.join()]);return{n:fps.length}}; refresh=async()=>{}; const toasts=[]; toast=(t)=>toasts.push(t);
    let boxes=[]; document.querySelectorAll=(s)=>s==='.gone-row input'?boxes:[];
    const press=(act)=>$('#modal-box').onclick({target:{closest:()=>({dataset:{gone:act}})}});
    const files=${JSON.stringify([goneFile('<b>.mp4', { holders: ['<i>'], origin: 'b', originName: '<u>' }), goneFile('二.mp4', { holders: ['小乙'], origin: 'b', originName: '小乙' })])};
    S.people=[]; S.peers=[]; openGone({kind:'lost',list:files}); boxes=[{checked:true,dataset:{fp:'x'}},{checked:false,dataset:{fp:'y'}}]`);
  let html = el('#modal-box').innerHTML;
  assert.match(html, /是误删的吗？[^]*&lt;b&gt;[^]*备份在 &lt;i&gt;[^]*data-gone="drop"[^]*data-gone="restore"/);
  assert.doesNotMatch(html, /<b>|<i>\.|data-gone="clean"/);
  run(`pid='乙'`);
  await run(`press('restore')`);
  assert.deepEqual(JSON.parse(run('JSON.stringify(posts)')), [['/api/p/甲/gone/restore', 'x']]);
  assert.match(run('toasts.join()'), /开始恢复 1 个文件/);
  run(`openGone({kind:'unwanted',list:files}); boxes=[]`);
  html = el('#modal-box').innerHTML;
  assert.match(html, /要清理这些备份吗？[^]*&lt;u&gt; 的[^]*data-gone="keep"[^]*data-gone="clean"/);
  await run(`press('clean')`);
  assert.equal(run('posts.length'), 1, '一个都没勾选时不发');
  assert.equal(el('#gone-err').textContent, '请先勾选文件');
});

test('传输里恢复自己的文件说“恢复”，没有“删除”', () => {
  const { run } = load();
  const job = { id: '1', state: 'done', name: '片子.mp4', files: 1, saved: 1, done: 1, size: 10, got: 10, peer: 'me', project: '甲', restore: true };
  const row = (d) => run(`dlHTML(dlRow(${JSON.stringify(d)}))`);
  assert.match(row(job), /title="已恢复"[^]*从同事的备份恢复/);
  assert.doesNotMatch(row(job), /data-dl-act="delete"/);
  assert.match(row({ ...job, restore: false }), /title="已备份"[^]*data-dl-act="delete"/);
});

test('备份过的按钮能点，鼠标移上去是“移除本机备份”；自己的、正在备份的没有', () => {
  const { run } = load();
  const html = (v, owner = 'b') => run(`S.downloads=[]; backupButton(${JSON.stringify({ fp: 'x', name: '片子.mp4', kind: 'video', ...v })}, '${owner}')`);
  assert.match(html({ local: true }), /aria-label="移除本机备份"[^]*#i-check[^]*<span>已存<\/span>[^]*#i-trash[^]*<span>移除<\/span>/);
  assert.doesNotMatch(html({ local: true }), /disabled/);
  assert.match(html({}), /data-vtool="backup"/);
  assert.equal(html({ local: true }, 'me'), '');
});

test('移除本机备份的说明：原主人还有、确认不要了、还没回答，说的不一样；可能是最后一份时特别提醒', () => {
  const { run } = load();
  run(`S.people=[]; S.peers=[{id:'b',name:'小乙',online:true,videos:[]}]; S.project.disowned=[]`);
  const say = (v) => JSON.parse(run(`JSON.stringify(cancelText(${JSON.stringify({ fp: 'x', name: '片子.mp4', kind: 'video', local: true, holders: ['本机'], ...v })}, 'b', '小乙'))`));
  let [warn, body] = say({});
  assert.equal(warn, '');
  assert.match(body, /^小乙 那里还有这个视频，以后想要可以再点“备份”。他不在线时，大家就看不了这个视频了。\n只将这台电脑上的副本移到废纸篓，原文件和批注保留。此文件将停止自动备份。$/);
  assert.match(say({ holders: ['本机', '小丙'] })[1], /他不在线时，只能从 小丙 那里看。/);
  run(`S.peers[0].online=false`);
  assert.match(say({})[1], /^小乙 现在不在线。他上线之前，大家就看不了这个视频了。/);
  run(`S.peers[0].online=true`);
  [warn, body] = say({ backup: true });
  assert.match(warn, /还没确认是不是误删。现在没看到别人有备份，你这份可能是最后一份。删掉以后，他要是误删的，就没法从程序里恢复了。$/);
  assert.match(body, /^只将这台电脑上的副本移到废纸篓/);
  [warn, body] = say({ backup: true, holders: ['本机', '小丙'] });
  assert.equal(warn, '', '别人还有的不用特别提醒');
  assert.match(body, /还没确认是不是误删。小丙 那里也有备份。/);
  run(`S.project.disowned=['x']`);
  [warn, body] = say({ backup: true });
  assert.equal(warn, '');
  assert.match(body, /^小乙 删除了这个视频，并且确认不要了。现在没看到别人有备份/);
  run(`S.project.disowned=[]`);
  assert.match(say({ old: true })[1], /^这是更早那次导出的，小乙 后来换成了新的。/);
});

test('移除本机备份：不同意什么都不做；同意以后先放开正在看的文件再删，失败了说原因', async () => {
  const { run } = load();
  run(`const log=[]; api=async(p,o)=>{log.push('发 '+p+' '+o.body);if(fail)throw Error('没能移到废纸篓');return{ok:true}}; let fail=false; refresh=async()=>log.push('刷新');
    toast=(t)=>log.push('提示 '+t); showDialog=async(h)=>log.push('弹出 '+h.replace(/<[^>]*>/g,'').trim().split('\\n')[0]); clearMedia=()=>log.push('放开'); showSavedShot=()=>{};
    let yes=false; let asked=null; askConfirm=async(...a)=>{asked=a;return yes};
    S.people=[]; S.peers=[{id:'b',name:'小乙',online:true,videos:[{name:'片子_v01.mp4',title:'片子',fp:'x',group:'g',version:1,kind:'video',local:true,holders:['本机']}]}];
    cur={fp:'x',owner:'b',kind:'image',name:'片子_v01.mp4'}`);
  await run('cancelBackup()');
  assert.equal(run('log.join()'), '');
  assert.match(run('asked[0]'), /^移除本机备份「.*片子.*」？$/);
  assert.equal(run('asked[2]+asked[5].keep'), '移除true', '不同意的按钮叫“保留”，不能两个都是取消');
  run('yes=true');
  await run('cancelBackup()');
  assert.equal(run('log.join("|")'), '放开|发 /api/p/甲/backup/remove {"owner":"b","fp":"x"}|提示 备份已移到废纸篓|刷新');
  assert.equal(run('videoOffline'), true, '别处还有的话，之后会接着放');
  run('log.length=0; fail=true');
  await run('cancelBackup()');
  assert.match(run('log.join("|")'), /弹出 没能移到废纸篓\|刷新$/);
  run(`log.length=0; S.peers[0].videos[0].local=false`);
  await run('cancelBackup()');
  assert.equal(run('log.length'), 0, '已经不是备份过的了');
});

test('清理备份：只有原主人确认不要了的默认勾上，别的写明原因；可能是最后一份时提醒', async () => {
  const { run, el } = load();
  const v = (fp, why, more) => ({ fp, name: `${fp}.mp4`, title: fp, version: 1, group: fp, kind: 'video', size: 1048576, project: '甲', owner: 'b', ownerName: '小乙', why, others: [], ...more });
  const list = [v('<误删>', 'lost'), v('离线', 'unknown', { others: ['小丙'] }), v('留着', 'disowned', { kept: true }), v('旧的', 'old', { modTime: 1 }), v('不要', 'disowned')];
  run(`const sent=[]; let given=${JSON.stringify(list)}; api=async(p,o)=>{ if(!o) return given; sent.push([p,JSON.parse(o.body)]); return {n:JSON.parse(o.body).length}; };
    refresh=async()=>{}; const toasts=[]; toast=(t)=>toasts.push(t); const freed=[]; letGo=(p,f)=>freed.push(p+f.join());
    S.people=[]; S.peers=[]; let boxes=[]; document.querySelectorAll=(s)=>s==='.gone-row input'?boxes:[]; let back=0; openDownloads=()=>back++;`);
  await run('openSweep()');
  const html = el('#modal-box').innerHTML;
  const order = [...html.matchAll(/<input type="checkbox" data-i="(\d)" (checked)?>[^]*?title="([^"]*)\.mp4"[^]*?class="why( warn)?">([^<]*)</g)].map((m) => [m[3], !!m[2], !!m[4], m[5]]);
  assert.deepEqual(order.map((x) => x.slice(0, 3)), [['不要', true, false], ['旧的', false, false], ['&lt;误删&gt;', false, true], ['离线', false, false], ['留着', false, false]]);
  assert.match(order[2][3], /还没确认是不是误删；没看到别人有备份/);
  assert.match(order[3][3], /离线或文件清单尚未载入，暂时无法确认；小丙 那里也有/);
  assert.match(order[4][3], /你说过要留着/);
  assert.doesNotMatch(html, /<误删>/);
  run('boxes=[0,1,2,3,4].map((i)=>({checked:i===0,dataset:{i}})); $("#modal-box").onchange({target:{id:""}})');
  assert.equal(el('#sw-sum').textContent, '选了 1 个，共 1.0 MB');
  assert.equal(el('#sw-warn').textContent, '');
  run('$("#modal-box").onchange({target:{id:"sw-all",checked:true}})');
  assert.match(el('#sw-warn').textContent, /^选中的有 1 个，原主人还没说不要/);
  run('$("#modal-box").onchange({target:{id:"sw-all",checked:false}})');
  assert.equal(el('#sw-ok').disabled, true);
  const press = (act) => run(`$('#modal-box').onclick({target:{closest:()=>({dataset:{sweep:'${act}'}})}})`);
  await press('clean');
  assert.equal(run('sent.length'), 0, '什么都没勾时不发');
  run('boxes[0].checked=boxes[3].checked=true');
  el('#sw-err').isConnected = true;
  await press('clean');
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent)')), [['/api/leftovers/clean', [{ project: '甲', fp: '不要' }, { project: '甲', fp: '离线' }]]]);
  assert.equal(run('freed.join()+back+toasts.join()'), '甲不要,离线12 个备份已移到废纸篓');
  run('given=[]');
  await run('openSweep()');
  assert.match(run('toasts.at(-1)'), /暂时没有可清理的媒体备份/);
});

test('传输里每一项：第一行是自动还是手动、文件名、状态，第二行是大小和来源；长文件名省掉中间', () => {
  const { run } = load();
  const row = (d) => JSON.parse(run(`JSON.stringify(dlRow(${JSON.stringify({ id: '1', state: 'done', name: '<片子>.mp4', location: '/备份/片子.mp4', files: 1, saved: 1, done: 1, size: 2048, got: 2048, peer: 'b', peerName: '小<乙>', project: '甲', ...d })}))`));
  const text = (html) => html.replace(/<[^>]*>/g, '|').replace(/\|+/g, '|');
  run(`S.people=[]; S.peers=[]; S.projects=[{id:'甲',name:'甲项目'},{id:'乙',name:'乙项目'}]`);
  assert.equal(text(row({ auto: true })['dl-head']), '|自动|📄 |&lt;片子&gt;.mp4|');
  assert.equal(text(row({})['dl-head']), '|手动|📄 |&lt;片子&gt;.mp4|');
  assert.equal(row({})['dl-state'], '', '备份好了的看绿色的进度条，不再写一遍');
  assert.equal(row({ state: 'waiting' })['dl-state'], '等待中');
  assert.equal(row({ state: 'canceled' })['dl-state'], '已取消');
  assert.equal(row({})['dl-info'], '2 KB · 来自 小&lt;乙&gt; · 甲项目');
  assert.equal(row({ restore: true })['dl-info'], '2 KB · 从同事的备份恢复 · 甲项目');
  assert.match(row({ state: 'running', got: 1024, speed: 512 })['dl-info'], /^1 KB \/ 2 KB · 来自 小&lt;乙&gt; · 甲项目 · 512 B\/秒 · 还要/);
  run(`S.projects=[{id:'甲',name:'甲项目'}]`);
  assert.equal(row({})['dl-info'], '2 KB · 来自 小&lt;乙&gt;');
  const long = 'LAX43_EP04_第四集_机房夜戏_调色后带字幕的完整版本👍🏽_v01.mp4';
  const [, head, tail] = row({ name: long })['dl-head'].match(/<span class="cut">([^<]*)<\/span><span class="tail">([^<]*)<\/span>/);
  assert.equal(head + tail, long, '一个字都不少，放不下时才由样式省掉中间');
  assert.match(tail, /_v01\.mp4$/);
});

test('不按用户分组：所有人的排在一起，写着是谁的；旧版本跟着最新的；收起的不管，选回去还在', async () => {
  const storage = new Map([['collapsed:甲', '["b"]']]);
  const { run, el } = load(storage);
  const day = 86400e3, t0 = new Date(new Date().getFullYear(), 5, 10, 9, 5).getTime();
  const file = (name, group, version, modTime, more) => ({ name, fp: name, group, version, fileVer: version, kind: 'video', modTime, size: 1, ...more });
  run(`let asks=0; refresh=async()=>{asks++}; S.project.folded={b:3}; S.peers[0].videos=[];
    S.mine=[${JSON.stringify(file('第10集_v01.mp4', 'm', 1, t0))}]`);
  const list = () => { run('lastListKey=""; renderVideos()'); return el('#video-list').innerHTML; };
  const rows = (html) => [...html.matchAll(/<button type="button" class="video-item (sub)?[^]*?<use href="#i-\w+"><\/use><\/svg>([^<]*)<\/span>\s*(?:<span class="sub-note">([^]*?)<\/span><\/span>)?/g)].map((m) => [m[2], !!m[1], (m[3] || '').replace(/<[^>]*>/g, '')]);
  assert.match(list(), /member-toggle/);
  assert.match(run('viewQuery()'), /fold=b/);

  el('#sort-files').value = 'name';
  await el('#sort-files').listeners.change();
  assert.equal(run('asks'), 1, '收起的成员的文件要另外取来');
  assert.equal(run('viewQuery()'), '', '不再让程序省掉谁的');
  assert.equal(storage.get('fileSort'), 'name');
  assert.match(el('#video-list').innerHTML, /正在更新文件/);
  run(`delete S.project.folded; S.peers=[
    {id:'b',name:'小乙',online:true,videos:${JSON.stringify([file('第2集_v02.mp4', 'g', 2, t0 + 3 * day), file('第2集_v01.mp4', 'g', 1, t0 - day), file('甲<片>.mp4', 'h', 1, t0 + day, { fileVer: 0, backup: true })])}},
    {id:'c',name:'小丙',online:false,videos:${JSON.stringify([file('第2集_v01.mp4', 'g', 1, t0 + 2 * day, { fp: 'c2' })])}},
    {id:'d',name:'小丁',online:true,scanning:true}]`);
  let html = list();
  assert.doesNotMatch(html, /member-toggle|<片>/);
  assert.deepEqual(rows(html), [
    ['第2集_v01', false, '来自 小丙（离线）'], ['第2集_v02', false, '来自 小乙'], ['第2集_v01', true, ''], ['第10集_v01', false, '我的分享'], ['甲&lt;片&gt;_v01', false, '来自 小乙 · 备份版']]);
  assert.match(html, /全部文件<\/span><button[^>]*data-side="upload"[^]*group-total">5</);
  assert.match(html, /小丁：正在整理文件/);
  assert.deepEqual(JSON.parse(run('JSON.stringify([...collapsedFor(pid)])')), ['b'], '收起的设置还留着');

  el('#sort-files').value = 'time';
  assert.deepEqual(rows(list()).map((r) => r[0] + r[2]), ['第2集_v02来自 小乙 · 6-13 09:05', '第2集_v016-9 09:05', '第2集_v01来自 小丙（离线） · 6-12 09:05', '甲&lt;片&gt;_v01来自 小乙 · 6-11 09:05 · 备份版', '第10集_v01我的分享 · 6-10 09:05']);

  // 搜索：文件名、成员名都能搜；正在看的没搜到也留着
  run(`$('#media-search').value='小丙'; cur={fp:'第10集_v01.mp4',owner:'me',name:'第10集_v01.mp4'}`);
  html = list();
  assert.deepEqual(rows(html).map((r) => r[0]), ['第10集_v01', '第2集_v01']);
  assert.match(html, /group-total">1 \/ 5</);
  run(`cur=null; $('#media-search').value='没有这个'`);
  assert.match(list(), /没有匹配的文件或成员/);

  el('#sort-files').value = 'owner';
  run(`$('#media-search').value=''`);
  assert.match(list(), /member-toggle/);
  assert.match(run('viewQuery()'), /fold=b/);
});

test('升序、降序：每种排法各记各的方向；刚点完显示新的方向，鼠标移开再回来才预览', async () => {
  const storage = new Map();
  const { run, el } = load(storage);
  const file = (name, modTime) => ({ name, fp: name, group: name, version: 1, fileVer: 1, kind: 'video', modTime, size: 1 });
  run(`refresh=async()=>{}; S.mine=${JSON.stringify([file('第2集_v01.mp4', 3000), file('第10集_v01.mp4', 1000)])};
    S.peers=[{id:'c',name:'王五',online:true,videos:[]},{id:'b',name:'阿明',online:true,videos:[]},{id:'d',name:'安安',online:false,videos:[]}]`);
  const dir = el('#sort-dir');
  const people = () => [...el('#video-list').innerHTML.matchAll(/class="group-name">([^<]*)</g)].map((m) => m[1]);
  const files = () => [...el('#video-list').innerHTML.matchAll(/<\/use><\/svg>(第[^<]*)</g)].map((m) => m[1]);
  const pick = (mode) => { el('#sort-files').value = mode; return el('#sort-files').listeners.change(); };

  run('renderVideos()');
  assert.equal(dir.classList.contains('desc'), false);
  assert.match(dir.title, /现在是升序。点一下改成降序/);
  assert.deepEqual(people(), ['我的分享', '阿明', '王五', '安安（离线）']);
  dir.listeners.click();
  assert.deepEqual(people(), ['我的分享', '王五', '阿明', '安安（离线）'], '自己的在最上面、在线的在前，方向只管名字');
  assert.equal(dir.classList.contains('desc'), true);
  assert.equal(dir.classList.contains('still'), true, '鼠标还在上面，先不预览');
  dir.listeners.pointerleave();
  assert.equal(dir.classList.contains('still'), false);

  await pick('name');
  assert.equal(dir.classList.contains('desc'), false);
  assert.deepEqual(files(), ['第2集_v01', '第10集_v01']);
  dir.listeners.click();
  assert.deepEqual(files(), ['第10集_v01', '第2集_v01']);

  await pick('time');
  assert.equal(dir.classList.contains('desc'), true, '更新时间默认新的在前');
  assert.match(dir.title, /现在是降序，新的在前。点一下改成升序，旧的在前/);
  assert.deepEqual(files(), ['第2集_v01', '第10集_v01']);
  dir.listeners.click();
  assert.deepEqual(files(), ['第10集_v01', '第2集_v01']);

  assert.deepEqual(JSON.parse(storage.get('fileSortDir')), { owner: -1, name: -1, time: 1 });
  assert.equal(load(storage).run('JSON.stringify(sortDirs)'), '{"owner":-1,"name":-1,"time":1}');
  assert.equal(load(new Map([['fileSortDir', '{"owner":5,"time":"x"}']])).run('JSON.stringify(sortDirs)'), '{"owner":1,"name":1,"time":-1}');
});

test('不按用户分组、一个文件都没有时，照样说怎么放文件；共享文件夹打不开的说明还在', () => {
  const { run, el } = load();
  el('#sort-files').value = 'time';
  const list = () => { run('lastListKey=""; renderVideos()'); return el('#video-list').innerHTML; };
  run('S.mine=[]; S.peers[0].videos=[]');
  const html = list();
  assert.doesNotMatch(html, /data-side="upload"|data-side="invite"/);
  assert.match(el('#empty-hint').innerHTML, /data-side="upload"[^]*data-side="invite"/);
  assert.match(html, /data-side="open"/);
  run(`S.peers[0].videos=[{name:'片段.mp4',fp:'fp',group:'g',version:1,kind:'video'}]; S.shareError='打不开'`);
  assert.match(list(), /共享文件夹打不开/);
  assert.doesNotMatch(list(), /data-side="upload"/);
});

test('设置里每个项目一块：项目名、负责人、加入码、总共占用，再是自动备份的开关和备份占用', () => {
  const { run } = load();
  run(`S.people=[]; indexPeople?.()`);
  const card = run(`setupCard({id:'乙',name:'红裙子',code:'加入码<1>',shareDir:'/片子/红裙子',lead:'x',leadName:'小丙',error:true,auto:{on:false,limitMB:300}})`);
  assert.match(card, /项目名[^]*红裙子[^]*负责人[^]*小丙[^]*项目加入码[^]*加入码&lt;1&gt;[^]*总共占用[^]*data-su-size="total"[^]*data-su-auto >自动备份[^]*data-su-limit[^>]*value="300"[^]*备份占用<\/span><b data-su-size="backups"[^]*\/片子\/红裙子[^]*打不开[^]*data-su-act="open"[^]*data-su-act="change"/);
  assert.match(run(`setupCard({id:'甲',name:'星河',code:'1',shareDir:'/星河',auto:{on:true,limitMB:500}})`), /暂无[^]*data-su-auto checked>/);
});

test('设置里自动备份的情况：平时不说话，在传、在等、没成功、磁盘满了、改了没保存的各有说法，不混进别的项目', () => {
  const { run } = load();
  run(jobs);
  const G = 2 ** 30;
  const note = (auto, staged) => run(`autoNote(${JSON.stringify({ id: '甲', name: '甲', auto: { on: true, limitMB: 500, free: 200 * G, ...auto } })},${!!staged})`);
  run(`S.downloads=[]`);
  assert.equal(note({}), '');
  assert.equal(note({ todo: 3, bytes: 2 * G }), '还没开始 3 项，共 2.0 GB。');
  assert.equal(note({ on: false, todo: 3, bytes: 2 * G }), '打开后会备份 3 项，共 2.0 GB。');
  assert.equal(note({}, true), '点“保存”后生效。');
  assert.match(note({ low: true, free: 3 * G }), /^磁盘只剩 3\.0 GB，自动备份先停下了[^]*“清理”/);
  run(`S.downloads=[job('running',{auto:true}),job('waiting',{auto:true,wait:'在等 小乙 上线'}),job('failed',{auto:true}),job('running',{n:2,auto:true,project:'乙'}),job('running',{n:3})]`);
  assert.equal(note({}), '正在备份 1 项；「片子.mov」在等 小乙 上线，其他的照常备份；1 项没备份成功，点左上角“传输”看原因。');
});

test('设置里磁盘那一行：几个项目加起来占了多少；在不同磁盘上的分开说；打不开的不算', () => {
  const { run } = load();
  const G = 2 ** 30;
  const p = (name, total, free, more) => ({ name, usage: total == null ? undefined : { total: total * G }, auto: { free: free * G }, ...more });
  const say = (...list) => run(`diskNote(${JSON.stringify(list)})`);
  const tail = '磁盘剩余少于 20 GB 时，自动备份会先停下。';
  assert.equal(say(p('甲', 1, 200)), `磁盘还剩 200.0 GB。${tail}`);
  assert.equal(say(p('甲', 1, 200), p('乙', 2.5, 199.9)), `所有项目共占用 3.5 GB，磁盘还剩 200.0 GB。${tail}`);
  assert.equal(say(p('甲', 1, 200), p('乙', 2, 50)), `所有项目共占用 3.0 GB，「甲」的磁盘还剩 200.0 GB，「乙」的磁盘还剩 50.0 GB。${tail}`);
  assert.equal(say(p('甲', 1, 200), p('乙', null, 200)), `磁盘还剩 200.0 GB。${tail}`, '还没算完的先不加');
  assert.equal(say(p('甲', 1, 200), p('乙', null, 0, { error: true })), `磁盘还剩 200.0 GB。${tail}`);
  assert.equal(say(p('甲', null, 0, { error: true })), tail);
});

test('设置里一个项目的两个占用用同一个单位：都到 1 GB 才用 GB，有一个不到就都用 MB；是 0 的不影响', () => {
  const { run } = load();
  const G = 2 ** 30, M = 2 ** 20;
  const pair = (total, backups) => { const p = JSON.parse(run(`JSON.stringify(sizePair({total:${total},backups:${backups}}))`)); return `${p.total}|${p.backups}`; };
  assert.equal(pair(12.34 * G, 1.96 * G), '12.3 GB|2.0 GB');
  assert.equal(pair(G, G), '1.0 GB|1.0 GB');
  assert.equal(pair(1.9 * G, 600.4 * M), '1946 MB|600 MB');
  assert.equal(pair(1.9 * G, G - 1), '1946 MB|1024 MB');
  assert.equal(pair(800 * M, 0), '800 MB|0 MB');
  assert.equal(pair(354, 0), '0 MB|0 MB');
  assert.equal(pair(120 * G, 0), '120.0 GB|0 GB');
  assert.equal(pair(120 * G, 6148), '120.0 GB|0 GB', '只有 .DS_Store 这类几 KB 的');
  assert.equal(pair(120 * G, M), '122880 MB|1 MB');
});

// inboxScene 是开着「片段.mp4」、等着收提醒的网页。here 是有没有人正用着它，notify 是程序能不能弹系统通知，web 是浏览器让不让弹
function inboxScene({ here = true, hidden = false, notify = 'ok', web = 'granted', open = 'fp' } = {}) {
  const { run, el } = load();
  run(`globalThis.said = { toast: [], web: [], read: 0, opened: [] }; globalThis.items = [];
    toast = (text) => said.toast.push(text);
    refresh = async () => {}; renderComments = () => {};
    globalThis.Notification = window.Notification = class { constructor(title) { said.web.push(title); } close() {} };
    Notification.permission = '${web}';
    api = async (path, opts) => {
      if (path.endsWith('/inbox/read')) said.read++;
      if (path.endsWith('/opened')) said.opened.push(JSON.parse(opts.body));
      return { items };
    };
    S.notify = '${notify}';
    S.projects = [{ id: pid, name: '甲', unread: 0, newest: '', inboxVersion: 1 }];
    cur = ${open ? `{ fp: '${open}', owner: 'b', kind: 'video', name: '片段.mp4' }` : 'null'}; annVersion = 1;`);
  // 有没有人在：窗口在不在最前面。poll 是一次轮询，程序和网页都照这时候的来
  const poll = async (there) => {
    run(`document.hidden = ${!there && hidden}; document.hasFocus = () => ${there}; S.watched = present()`);
    await run('checkInbox()');
  };
  let n = 0;
  const arrive = (extra = '') => run(`items = [{ id: 'n${++n}', ann: 'a${n}', root: 'a${n}', kind: 'comment', label: '批注了你的视频', time: ${n}, author: 'b', authorName: '小乙', text: '第${n}条',
    frame: 1, video: { fp: 'fp', name: '片段.mp4', owner: 'me' } ${extra}}, ...items]; annVersion = S.annVersion = ${n + 1}; anns.items = items.map(it => ({id:it.ann})); Object.assign(S.projects[0], { unread: items.length, newest: 'n${n}', inboxVersion: ${n + 1} });`);
  return { run, el, poll, arrive, here, said: () => JSON.parse(run('JSON.stringify(said)')) };
}

test('新提醒由谁来说：有人用着网页时页面提示一句，不然程序弹；程序弹不了才由浏览器弹', async () => {
  for (const [name, opts, toast, web, read] of [
    ['正看着这个文件', { here: true }, 1, 0, true],
    ['正看着别的文件', { here: true, open: 'other' }, 1, 0, false],
    ['网页露在旁边，人在用别的软件', { here: false }, 0, 0, false],
    ['网页在后台', { here: false, hidden: true }, 0, 0, false],
    ['程序弹不了，浏览器能弹', { here: false, notify: '' }, 0, 1, false],
    ['用户没让程序弹，但允许了浏览器', { here: false, notify: 'denied' }, 0, 1, false],
    ['都弹不了', { here: false, notify: '', web: 'default' }, 0, 0, false],
  ]) {
    const s = inboxScene(opts);
    await s.poll(s.here);
    s.arrive();
    await s.poll(s.here);
    const got = s.said();
    assert.deepEqual([got.toast.length, got.web.length, got.read > 0], [toast, web, read], name);
  }
});

test('人不在时来的批注不算看过，回来以后才算，卡片上写着“新”；换文件就不写了', async () => {
  const s = inboxScene();
  await s.poll(false);
  s.arrive();
  await s.poll(false);
  assert.equal(s.said().read, 0);
  assert.equal(s.run('inboxItems()[0].read'), undefined);
  assert.equal(s.run('newTag("a1")'), '');
  await s.poll(true);
  assert.equal(s.said().read, 1);
  assert.match(s.run('newTag("a1")'), /新/);
  assert.equal(s.run('newTag("别的")'), '');
  s.run('renderTitle = renderMeta = renderVersionBar = applyKind = onFrameChanged = loadAnns = () => {}; cur = null; selectVideo("b", "fp")');
  assert.equal(s.run('newTag("a1")'), '');
});

test('开着网页一分钟没动过，算人不在；正在播放的算在', () => {
  const { run } = load();
  assert.equal(run('present()'), true);
  run('activeAt = Date.now() - 61000');
  assert.equal(run('present()'), false);
  run('video.paused = false');
  assert.equal(run('present()'), true);
  run('document.hasFocus = () => false');
  assert.equal(run('present()'), false);
});

test('一起来的几条提醒合成一句，不会只看到最后一条', async () => {
  const s = inboxScene();
  await s.poll(true);
  s.arrive(); s.arrive(); s.arrive();
  await s.poll(true);
  assert.deepEqual(s.said().toast, ['3 条新提醒，最新的是 小乙 批注了你的视频：第3条']);
});

test('点系统通知直接跳到那一条，找不到了就打开提醒窗口', async () => {
  const s = inboxScene();
  s.run('globalThis.went = []; openInboxItem = (it, p) => went.push([it.id, p]); openInbox = () => went.push("list"); switchProject = async (id) => { went.push(id); return true; }');
  s.arrive();
  const click = async (hash) => {
    s.run(`went.length = 0; location.hash = ${JSON.stringify(hash)}; location.pathname = '/'; globalThis.history = { replaceState() {} }; parseLink()`);
    await s.poll(true);
    return JSON.parse(s.run('JSON.stringify(went)'));
  };
  assert.deepEqual(await click('#inbox=甲/n1'), [['n1', '甲']]);
  assert.deepEqual(await click('#inbox=甲/删了'), ['甲', 'list']);
  assert.deepEqual(await click('#inbox=退出了的/n1'), ['甲', 'list']);
  assert.deepEqual(await click('#inbox'), ['甲', 'list']);
});

test('提醒窗口说明为什么弹不了通知、怎么开；能弹的时候什么都不说', () => {
  for (const [notify, web, says, button] of [
    ['ok', 'denied', /^$/, /^$/], ['denied', 'granted', /系统通知未开启/, /设置/], ['unknown', 'default', /请点“允许”/, /^$/],
    ['', 'default', /开启通知/, /通知/], ['', 'denied', /地址栏左边/, /^$/], ['', 'granted', /^$/, /^$/],
  ]) {
    const { run } = inboxScene({ notify, web });
    assert.match(run('notifyHint()[0]'), says, `${notify}/${web}`);
    assert.match(run('notifyHint()[1]'), button, `${notify}/${web}`);
  }
});

test('同事新放的文件名字加粗，打开过就不加粗；收起来时加粗他的名字；和提醒的红点分开', async () => {
  const s = inboxScene({ open: '' });
  s.run(`setState({ ...S, project: { ...S.project, unopened: { b: ['fp'] } } }); lastListKey = ''; renderVideos()`);
  const html = () => s.el('#video-list').innerHTML;
  assert.match(html(), /class="video-item[^"]*unopened"[^>]*data-fp="fp"/);
  assert.match(html(), /新文件，还没打开过。/);
  assert.doesNotMatch(html(), /new-dot/);
  s.run(`setCollapsed('b', true); renderVideos()`);
  assert.match(html(), /group-name unopened/);
  s.run(`setCollapsed('b', false); reloadVideo = renderTitle = renderMeta = renderVersionBar = applyKind = onFrameChanged = loadAnns = () => {}; selectVideo('b', 'fp')`);
  assert.doesNotMatch(html(), /unopened/);
  assert.deepEqual(s.said().opened, [{ owner: 'b', fp: 'fp' }]);
  s.run(`cur = null; selectVideo('b', 'fp')`);
  assert.equal(s.said().opened.length, 1, '打开过的不用再记');
});

test('同一个文件和讨论在两个标签页各自保存，刷新可恢复，新会话没有草稿', () => {
  const storage = new Map();
  const a = player(storage), b = player(storage);
  for (const [app, text] of [[a, '声音'], [b, '画面']]) {
    app.run("openEditor('create'); takeReply('r',{root:'r',text:'',atts:[],mentions:[]})");
    app.el('#ed-text').value = text;
    app.run("replyDraft.text=$('#ed-text').value; keepDrafts()");
  }
  a.run("window.fire('pagehide'); forgetProjectDrafts(pid)");
  assert.equal(a.run('hasProjectDrafts(pid)'), false);
  const restored = player(storage, { session: b.session });
  assert.equal(restored.run('readDraft(newDraftKey()).text'), '画面');
  assert.equal(restored.run("takeReply('r',{}); replyDraft.text"), '画面');
  assert.equal(player(storage).run('hasProjectDrafts(pid)'), false);
  assert.equal([...storage.keys()].some((k) => k.startsWith('draft')), false);
});

test('旧草稿确认写入本标签页后才移除原件，容量不足或同名冲突时保留原件', () => {
  const key = 'draft:甲:new:fp', raw = JSON.stringify({ text: '旧稿', frame: 1 });
  const storage = new Map([[key, raw], ['annSort', 'old']]);
  const blocked = new Map();
  blocked.set = () => { throw Error('没有可用空间'); };
  assert.match(load(storage, blocked).run('draftNotice'), /原件已保留/);
  assert.equal(storage.get(key), raw);
  const conflict = new Map([[key, '{"text":"本页"}']]);
  assert.equal(player(storage, { session: conflict }).run('readDraft(newDraftKey()).text'), '本页');
  assert.equal(storage.get(key), raw);
  const a = player(storage);
  assert.equal(a.run('readDraft(newDraftKey()).text'), '旧稿');
  assert.match(a.run('draftNotice'), /关页前/);
  assert.equal(storage.has(key), false);
  assert.equal(storage.get('annSort'), 'old');
});

test('超出会话存储限制的附图只保留在本页，提示风险，丢弃时释放', async () => {
  const { run, el, session } = player();
  run("let released=''; URL.revokeObjectURL=(url)=>released=url; openEditor('create'); $('#ed-text').value='附图'");
  await run("addAttachments([{size:4<<20,type:'image/png'}])");
  assert.equal(run('draftFiles.size'), 1);
  assert.equal(el('#draft-warning').hidden, false);
  assert.equal([...session.keys()].some((k) => k.startsWith('draft-image:')), false);
  const restored = player(new Map(), { session: new Map(session) });
  restored.run("openEditor('create')");
  assert.equal(restored.el('#ed-text').value, '附图');
  assert.match(restored.el('#ed-attachments').innerHTML, /重新添加/);
  await run('askConfirm=async()=>true; dropEditor()');
  assert.equal(run('released'), 'blob:test');
  assert.equal(run('draftFiles.size + draftMem.size'), 0);
  assert.equal(el('#draft-warning').hidden, true);
});

test('提交时的草稿与随后修改的版本分开清理，旧请求完成不删新稿', () => {
  const { run } = player();
  run("const key=newDraftKey(); saveDraft(key,{text:'提交'}); const sent=draftRaw(key); saveDraft(key,{text:'后写'}); clearSentDraft(key,sent)");
  assert.equal(run('readDraft(key).text'), '后写');
  run('clearSentDraft(key,draftRaw(key))');
  assert.equal(run('readDraft(key)'), null);
});

test('正在上传时延后版本刷新和手动更新，任务结束后再自动刷新', async () => {
  const { run, output } = load();
  run(`uploads.set(pid,{files:[{name:'a.mp4'}],at:0}); seenVersion='0.8.6'; S.version='0.8.7';
    S.update={latest:'0.8.8',ready:true}; let called=false; api=async()=>{called=true}; renderUpdate()`);
  await run('applyUpdate()');
  assert.equal(output.reload, undefined);
  assert.equal(run('called'), false);
  run('uploads.clear(); closeDialog(); renderUpdate()');
  assert.equal(output.reload, true);
});

test('窗口遮挡、版本不同或卡片没显示时不报已读，恢复后只发已出现的 ID，失败再试', async () => {
  const s = inboxScene();
  await s.poll(true);
  s.arrive(); s.arrive();
  s.run(`const calls=[], old=api; api=async(path,opts)=>{
    if(!path.endsWith('/inbox/read'))return old(path,opts);
    calls.push(JSON.parse(opts.body)); if(calls.length===1) throw Error('连接中断'); return {};
  }; modalKind='setup'`);
  await s.poll(true);
  s.run("modalKind=''; annVersion=1");
  await s.poll(true);
  s.run('annVersion=S.annVersion; anns.items=[]');
  await s.poll(true);
  assert.equal(s.run('calls.length'), 0);
  s.run("anns.items=[{id:'a1'}]");
  await s.poll(true); await flush();
  assert.ok(!s.run('inboxItems()[1].read'));
  await s.poll(true); await flush();
  assert.equal(s.run('JSON.stringify(calls)'), '[{"ids":["n1"]},{"ids":["n1"]}]');
  assert.ok(s.run('inboxItems()[1].read && !inboxItems()[0].read'));
});

test('同一批提醒标记已读后，翻到首页的旧消息不再提示为新消息', async () => {
  const s = inboxScene({ open: '' });
  s.arrive(); await s.poll(true);
  s.run("items=[{...items[0],id:'older',ann:'earlier'}]; S.projects[0].unread=2");
  await s.poll(true);
  assert.deepEqual(s.said().toast, []);
});

test('权限请求未送达和设置未保存都提供重试，保存失败时说明原因', async () => {
  const {run, el} = load();
  run(`S.me.name=''; S.perms={need:true,asking:false,items:[{id:'network',state:'unknown'}]};
    api=async()=>{throw Error('连接中断')}; openPerms()`);
  assert.match(el('#pm-actions').innerHTML, /开始/);
  await run("$('#modal-box').onclick({target:{closest:()=>({dataset:{pm:'ask'}})}})");
  run('pollPerms()');
  assert.match(el('#pm-actions').innerHTML, /重试/);
  assert.doesNotMatch(el('#pm-actions').innerHTML, /disabled/);
  run('S.perms.saveFailed=true; pollPerms()');
  assert.match(el('#pm-lead').innerHTML, /设置没能保存/);
  assert.match(el('#pm-actions').innerHTML, /重试/);
});

test('切走后忽略迟到的清理结果，自动备份只统计本项目受影响的未完成任务', async () => {
  const {run} = load();
  run(`let reply; api=()=>new Promise(r=>reply=r); modalKind='downloads'; const waiting=openSweep();
    closeModal(); openModal('setup','设置'); reply([{why:'unknown',others:[],name:'a.mp4'}]);
    const dl={project:pid,auto:true,state:'queued',size:10<<20};
    S.downloads=[dl,{...dl,size:100<<20},{...dl,project:'乙'},{...dl,auto:false},{...dl,state:'done'}]`);
  await run('waiting');
  assert.equal(run('modalKind'), 'setup');
  assert.equal(run('affectedBackups(pid,false,500).length'), 2);
  assert.equal(run('affectedBackups(pid,true,10).length'), 1);
  assert.match(run('autoImpact(2)'), /停止 2 项自动备份.*删除未传完的部分/);
});

test('从其他项目复制邀请只取目标项目概况，文件提示按实际来源说明', async () => {
  const {run, el} = load();
  run(`S.projects=[{id:'乙',name:'演示',code:'abcdef'}]; let copied=null,requests=0;
    api=async()=>{requests++}; copyLink=async(_,p)=>copied=p; renderVideos()`);
  await run("shareProject('乙')");
  assert.equal(run('requests'), 0);
  assert.equal(run('copied.n+" "+copied.c'),'演示 abcdef');
  assert.match(el('#video-list').innerHTML, /<button type="button" class="video-item/);
  assert.match(el('#video-list').innerHTML, /来自小乙的分享/);
});

test('图片按批注时间排列，换回音频后恢复之前的时间码偏好', () => {
  const {run, el} = load();
  run("preferredSort='tc'; cur={kind:'image'}; syncAnnSort()");
  assert.equal(el('#sort-anns').value, 'new');
  assert.equal(el('#sort-anns option[value="tc"]').hidden, true);
  run("cur.kind='audio'; syncAnnSort()");
  assert.equal(el('#sort-anns').value, 'tc');
  assert.equal(el('#sort-anns option[value="tc"]').hidden, false);
});

test('从资产库切换回来，接着看刚才的文件和那一帧，只恢复一次', async () => {
  const back = JSON.stringify({ project: '甲', owner: 'b', fp: 'fp', frame: 48 });
  const session = new Map([['assets-back', back]]);
  const { run } = load(new Map(), session);
  assert.equal(session.has('assets-back'), false);
  run("S.projects = [{ id: '甲', name: '甲' }]");
  await run('resumeView()');
  assert.deepEqual([run('cur?.fp'), run('cur?.owner'), run('pendingSeek?.frame'), run('backTo')], ['fp', 'b', 48, null]);

  // 文件还没查到时接着等，等太久、退出了那个项目就算了
  const wait = load(new Map(), new Map([['assets-back', back.replace('"fp":"fp"', '"fp":"还没查到"')]])).run;
  wait("S.projects = [{ id: '甲', name: '甲' }]");
  await wait('resumeView()');
  assert.equal(wait('!!backTo && !cur'), true);
  wait('backTo.since -= 21000');
  await wait('resumeView()');
  assert.equal(wait('backTo'), null);
  const gone = load(new Map(), new Map([['assets-back', back]])).run;
  await gone('resumeView()');
  assert.equal(gone('backTo || cur'), null);
  assert.equal(load(new Map(), new Map([['assets-back', '坏的']])).run('backTo'), null);
});

test('右上角有“提个bug”，窗口和资产库的是同一份内容', () => {
  assert.match(web('index.html'), /id="btn-help"[^]*id="btn-people"[^]*id="btn-bug"[^]*提个bug[^]*id="btn-settings"/);
  const { run, el } = load();
  run('openBug()');
  assert.match(el('#modal-box').innerHTML, /提个bug[^]*id="bug-text"[^]*maxlength="1000"[^]*发到 Lark 群[^]*id="bug-ok"/);
});

test('左上角是能点的 logo，人人都能切换到资产库', () => {
  assert.match(web('index.html'), /<button id="btn-assets" class="brand" data-tip="切换到资产库"[^>]*>MOREnMO<\/button>/);
  assert.doesNotMatch(web('index.html'), /id="btn-assets"[^>]* hidden/);
});

test('“设置”从上到下：「资产库」文件夹、各个项目、用户和程序版本；还没选「资产库」放在哪时没有第一项', () => {
  const { run, el } = load();
  run(`S={...S,me:{id:'me',name:'小林',code:'AAAA-0001'},os:'darwin',home:'/库',project:{},toggles:{},addrs:[],update:{},downloads:[],projects:[{id:'甲',name:'星河',code:'1',shareDir:'/库/内部审片/星河',auto:{on:true,limitMB:500}},{id:'乙',name:'别处的',code:'2',shareDir:'/库2/别处的',auto:{on:true,limitMB:500}}]}; indexPeople?.(); refresh=async()=>{}; openSetup()`);
  const html = el('#modal-box').innerHTML;
  assert.doesNotMatch(html, /data-su-act="change"/, '位置是定好的，不用更换');
  assert.match(run(`setupCard({...S.projects[0],error:'不见了'})`), /打不开[^]*data-su-act="change"[^]*指定/);
  assert.match(html, /资产库文件夹[^]*data-su-act="home"[^]*项目名[^]*星河[^]*>内部审片\/星河<[^]*>\/库2\/别处的<[^]*id="su-disk"[^]*用户名[^]*设备码[^]*程序版本[^]*开机启动[^]*静默运行/);
  run(`S.home=''; openSetup()`);
  assert.doesNotMatch(el('#modal-box').innerHTML, /资产库/);
  assert.match(el('#modal-box').innerHTML, /data-su-act="change"[^]*更换/);
  assert.equal(run(`S.home='C:\\\\库'; shortDir('C:\\\\库\\\\内部审片\\\\星河')`), '内部审片\\星河');
});

test('有资产库时，新建、加入项目不用选位置；有以前的文件夹时可以沿用或者另建', async () => {
  const { run, el } = load();
  run(`${picker} S.home='/库'; S.projects=[{id:'甲',name:'甲',shareDir:'/别处/甲'}]; let answer; const sent=[]; refresh=async()=>{}; switchProject=async()=>true;
    api=async(p,o)=>{ if(p==='/api/projects') { sent.push(JSON.parse(o.body)); return answer(); } return {projects:[],mismatch:[],devices:0}; };
    openPick(); openJoin({ref:'r1',name:'品牌商单',online:['小张']})`);
  assert.doesNotMatch(el('#pk-form').innerHTML, /data-pk="folder"|pf-picker|pf-new/);
  assert.match(el('#pf-dir').innerHTML, /内部审片\/品牌商单/);
  el('#pf-code').value = '春天 0001';
  run(`answer=()=>{throw Object.assign(Error('/库/内部审片/品牌商单'),{status:412})}`);
  await run('submitForm()');
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent[0])')), { code: '春天 0001', name: '品牌商单', dir: '/库/内部审片', newFolder: true, join: true, ref: 'r1' });
  assert.equal(el('#pf-existing').hidden, false);
  run(`answer=()=>({id:'乙'})`);
  await run(`onPickClick({target:{closest:()=>({dataset:{pk:'fresh'}})}})`);
  assert.deepEqual(JSON.parse(run('JSON.stringify(sent[1])')), { code: '春天 0001', name: '品牌商单', dir: '/库/内部审片', newFolder: true, join: true, ref: 'r1', fresh: true });
  assert.equal(run('modalKind'), null);
});
