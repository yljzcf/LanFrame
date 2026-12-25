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
    URLSearchParams, Blob, AbortController: globalThis.AbortController, URL: { createObjectURL(blob) { output.blob = blob; return 'blob:test'; } },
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
    navigator, URLSearchParams, location: { hash, replace: (url) => { result.url = url; } },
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
    nodes['switch-os'].onclick();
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
  assert.match(nodes.next.textContent, /10 分钟/);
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
  assert.deepEqual(Object.fromEntries(new URLSearchParams(dest.hash.slice(1))), { c: 'ABCDEF', n: '项目甲' });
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
  run(`editor=edit(0); const task=addAttachments([{type:'image/png'}]);
    $('#ed-cancel').onclick(); editor=edit(9);`);
  await run("waiters[0]({name:'之前的图.png'}); task");
  assert.equal(run("editor.attachments.join()"),'');
});

test('回复上传多张图后换项目，不能把余图上传到新项目',async()=>{
  const {run}=setup();
  run(`replyDraft=draft('a','甲'); const upload=addReplyImages([{type:'image/png'},{type:'image/png'}]);
    stashReply(); pid='乙'; replyDraft=draft('b','乙');waiters[0]({name:'A.png'});`);
  await new Promise(setImmediate);
  if (run('waiters.length>1')) await run("waiters[1]({name:'B.png'});upload");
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

test('同一项目切换到邀请链接时，当前验证码不能被塞入安装提示词',async()=>{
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
