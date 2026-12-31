'use strict';

// 资产详情：资料、下载、谁存着、声线试听、各套造型。

// saveAsset 把一项资产的资料整个提交一遍，改了哪些在 change 里
const saveAsset = (a, change) => post(`/api/library/assets/${a.id}`, { name: a.name, gender: a.gender, style: a.style, age: a.age, voice: a.voice, tags: a.tags, voices: a.voices, updated: a.updated, ...change });

const cover = (f, alt, shape = false) => `<div class="cover">${f ? pic(f, alt, shape) : '<span>还没有图片</span>'}</div>`;
const tagList = (tags, label = '') => (tags.length ? `<div class="tags"${label && ` aria-label="${label}"`}>${tags.map((t) => `<span>${esc(t)}</span>`).join('')}</div>` : '');
// lookScores 是一套造型的人像分、氛围分、全身分，一行一个，名次在榜单里看。没有这种图的不显示，没上榜的写“评测中”；点开看每张图的
function lookScores(l) {
  if (!l.rated) return '';
  const item = (c, name, has) => (!has ? '' : c ? `<span>${name} <b>${showScore(c.score)}</b>${c.status === '暂定' ? '<i>暂定</i>' : ''}</span>` : `<span>${name}<i>评测中</i></span>`);
  return `<button type="button" class="look-score" data-act="scores" data-look="${l.id}" title="看每张图的分数">${item(l.head, '人像', l.files.headFront.length)}${item(l.mood, '氛围', l.files.mood.length)}${item(l.body, '全身', l.files.bodyTurn.length)}</button>`;
}
function scoresDialog(id) {
  openDialog({
    title: () => `「${S.lookById.get(id).name}」的分数`,
    cls: 'scores-dialog',
    view() {
      const l = S.lookById.get(id);
      if (!l) return '';
      const row = (slot) => l.files[slot].map((f, i) => { const c = scoreOf(l, slot, f); return `<li data-key="${slot}-${f.hash}">${pic(f, '')}<span class="grow">${slotName(slot)}${l.files[slot].length > 1 ? ` ${i + 1}` : ''}</span>${c ? `${trialTag(c)}<b>${showScore(c.score)}</b>` : '<span class="dim">评测中</span>'}</li>`; }).join('');
      return `<div class="body"><ul class="pic-scores">${row('headFront')}${row('mood')}${row('bodyTurn')}</ul><p class="dim">5 分约为本池平均水平。相差 0.5 分以内，基本分不出高低。</p></div>`;
    },
  });
}
acts.scores = (el) => scoresDialog(el.dataset.look);

// wordsOf：场景和角色共用一套界面，叫法不一样
const wordsOf = (a) => (a.scene ? { name: '场景名', trait: '室内外', part: '变体', unit: '个变体', one: '这个变体' } : { name: '资产名', trait: '性别', part: '造型', unit: '套造型', one: '这套造型' });

function assetPage(id) {
  const a = S.byId.get(id);
  if (!a) return `<main class="page"><div class="empty"><h1>找不到这项资产</h1><p>可能已经删除了，或者资料还没传过来。</p><a class="btn" href="#/" title="返回资产库">${ico('undo', 15)}返回</a></div></main>`;
  const looks = S.looksOf(id), image = ui.route.query.get('image'); // 从旧到新，新增的在最后
  const open = looks.find((l) => l.id === ui.route.query.get('look')) ?? looks[0];
  const photo = photoOf(S.looksOf(id));
  const projects = S.projects.filter((p) => a.projects.includes(p.ref));
  const w = wordsOf(a);
  return `<main class="page person" data-key="asset-${id}">
    <header class="asset-summary">
      <div class="asset-title"><h1 title="${w.name}">${esc(a.name)}</h1>${a.canEdit && !a.scene ? btn('edit', '改名', `data-act="rename-asset" data-id="${id}" title="改资产名"`, 'quiet mini') : ''}
        <span class="trait" title="${w.trait}">${esc(a.gender)}</span><span class="trait" title="画风">${esc(a.style)}</span>${tagList(a.tags, '自定义标签')}</div>
      <div class="acts">${downloadBtn(a)}${S.readonly ? '' : btn('share', '分享', `data-act="share-asset" data-id="${id}" title="复制链接，发给同事"`) + btn('edit', '编辑', `data-act="edit-asset" data-id="${id}" title="${a.canEdit ? `编辑${a.scene ? '场景名、室内外' : '性别'}、画风、标签和所属项目` : '只有创建人和管理员可以编辑'}"${attr(!a.canEdit, 'disabled')}`)}
        ${deleteBtn(a)}</div>
      ${a.job?.error && !a.auto ? `<p class="asset-note error" role="status" data-key="note">还没下载好：${esc(a.job.error)}${/自动|接着/.test(a.job.error) ? '' : '。会自动重试'}</p>` : ''}
    </header>
    <aside class="asset-media">
      ${cover(photo?.file, a.name, true)}
      ${a.scene ? '' : voicePanel(a)}
      <dl class="asset-meta">
        <div><dt>所属项目${projectGroups(a.canEdit).length && !S.readonly ? btn('edit', '调整', `data-act="asset-projects" data-id="${id}" title="调整所属项目"`, 'quiet mini') : ''}</dt>
          <dd class="project-links">${projects.length ? projects.map((p) => `<a href="${projectLink(p)}">${esc(p.name)}</a>`).join('') : '未关联项目'}</dd></div>
        <div><dt>创建人${S.me.admin ? btn('user', '分配', `data-act="owner" data-id="${id}" title="把创建人改成别人"`, 'quiet mini') : ''}</dt><dd title="${esc(a.ownerName)}">${esc(who(a.owner, a.ownerName))}</dd></div>
      </dl>
      ${S.readonly ? '' : holdersPanel(a)}
    </aside>
    <section class="looks">
      <div class="bar"><h2>${looks.length} ${w.unit}</h2>${S.readonly ? '' : btn('plus', '新增', `data-act="new-look" data-id="${id}" title="${a.scene ? '给这个场景新增变体，比如夜晚、雨天' : '给这项资产新增一套造型'}"`)}</div>
      ${looks.length > 1 ? `<div class="look-row"><div class="look-cards" role="group" aria-label="${w.part}">${looks.map((l) => lookThumb(l, l === open)).join('')}</div>
        <button type="button" class="look-nav" data-act="look-nav" data-step="-1" aria-label="往左看${w.part}">${ico('left', 18)}</button><button type="button" class="look-nav" data-act="look-nav" data-step="1" aria-label="往右看${w.part}">${ico('right', 18)}</button></div>` : ''}
      ${!open ? '' : a.scene ? variantCard(a, open) : lookCard(a, open, image)}${a.scene ? samePart(a) : ''}
    </section>
  </main>`;
}
// 分享一项资产：复制一行「小林给你分享了「名字」：短网址」，见 app/links.go
acts['share-asset'] = async ({ dataset: { id } }) => {
  const a = S.byId.get(id), text = `${S.me.name}给你分享了「${a.name}」：http://${SITE}/${a.code}`;
  try { await navigator.clipboard.writeText(text); toast(`链接已复制。${S.me.admin || S.adminOnline ? '' : '管理员的电脑现在不在线，等它打开后才点得开'}`); } catch { openDialog({ title: '复制链接', view: () => `<div class="body"><textarea class="share-text" rows="3" readonly data-focus>${esc(text)}</textarea></div>` }); }
};
const addTo = (id) => (S.byId.get(id).scene ? sceneDialog([], id) : createDialog(id));
acts['new-look'] = (el) => addTo(el.dataset.id);
acts['edit-asset'] = ({ dataset: { id } }) => (S.byId.get(id).scene ? sceneEdit(id) : editAsset(id));
acts['rename-asset'] = (el) => renameAsset(el.dataset.id);

// 下载和清理和审片的「备份」是一样的：点了以后变灰，存好了写「已下载」，鼠标移上去变成「清理」，点了只清理本机的，又变回「下载」。
// 创建人、上传人和管理员的电脑会自动存，不用点；管理员的电脑是最后的备份，不能只清理本机的
const swapBtn = (icon, was, then, attrs, thenIcon = 'x', cls = '') => `<button type="button" class="btn swap${cls && ` ${cls}`}" aria-label="${then}" ${attrs}><span class="was">${ico(icon, 15)}<span>${was}</span></span><span class="then">${ico(thenIcon, 15)}<span>${then}</span></span></button>`;
function downloadBtn(a) {
  if (S.readonly) return `<a class="btn primary" href="/api/library/download/${a.id}" download title="下载原图的压缩包，共 ${mb(a.size)}">${ico('download', 15)}<span>下载</span></a>`;
  const id = `data-id="${a.id}"`;
  const { got = 0, total = 0 } = a.job ?? {};
  const state = keepState(a);
  const rest = S.looksOf(a.id).filter((l) => l.local !== 'saved').length;
  const clean = () => swapBtn('check', '已下载', '清理', `data-act="drop-local" ${id} title="清理本机保存的该${a.scene ? '场景' : '资产'}，移到${S.trash}，资产库里不受影响"`, 'trash');
  if (state === 'none') return btn('download', '下载', `data-act="download" ${id} title="把原图${a.voices.length ? '和音频' : ''}存到「资产库」文件夹，共 ${mb(a.size)}"`, 'primary');
  if (state === 'part') return btn('download', '下载其余', `data-act="download" ${id} title="本机还没有的 ${rest} ${wordsOf(a).unit}也存下来"`, 'primary');
  if (state === 'old') return btn('download', '更新', `data-act="download" ${id} title="创建人换过图片，点击更新到最新的"`, 'primary');
  if (state === 'leaving') return swapBtn('trash', '等待清理', '继续保留', `data-act="download" ${id} title="管理员的电脑还没收全原图，收全以后自动清理本机的"`, 'undo');
  if (state === 'saved') {
    return canDropLocal(a, S.me.admin) ? clean() : btn('check', '已下载', 'disabled title="管理员的电脑自动存着全部资产，是最后的备份"');
  }
  const text = state === 'error' ? '等待下载' : `下载中${total ? ` ${Math.floor((100 * got) / total)}%` : ''}`;
  return a.auto ? btn('spinner', text, 'disabled title="会自动存一份到这台电脑"') : swapBtn('spinner', text, '取消下载', `data-act="download-stop" ${id} title="不存到本机了"`);
}
// lookLocalBtn 是一套造型的下载和清理，和整项资产的一样
function lookLocalBtn(a, l) {
  if (S.readonly || S.me.admin) return '';
  const id = `data-id="${l.id}"`;
  if (l.local === 'saved') return swapBtn('check', '已下载', '清理', `data-act="drop-local" ${id} title="清理本机保存的该${wordsOf(a).part}，移到${S.trash}，资产库里不受影响"`, 'trash', 'quiet mini');
  if (l.local === 'leaving') return swapBtn('trash', '等待清理', '继续保留', `data-act="download" ${id} title="管理员的电脑还没收全原图，收全以后自动清理本机的"`, 'undo', 'quiet mini');
  return a.job || a.auto && a.local !== 'part' ? '' : btn('download', a.scene ? '下载' : '下载本套', `data-act="download" ${id} title="只把${wordsOf(a).one}存到本机"`, 'quiet mini');
}
// deleteBtn 从资产库里删除，创建人和管理员才有。项目正在用的资产，创建人不能删
function deleteBtn(a) {
  if (!a.canEdit) return '';
  const used = S.projects.filter((p) => a.projects.includes(p.ref)).map((p) => `「${esc(p.name)}」`).join('');
  return used && !S.me.admin ? btn('trash', '删除', `disabled title="项目${used}正在用，请先从项目里移出，或者请管理员删除"`)
    : btn('trash', '删除', `data-act="purge" data-id="${a.id}" title="从资产库里删除，所有人都看不到了，不能恢复"`, 'danger-text');
}

function holdersPanel(a) {
  const going = a.local === 'leaving';
  const full = a.holders.filter((h) => h.current && !h.part);
  const safe = a.safe || !a.mine ? '' : `<p class="warn">管理员的电脑还没收到原图，${going ? '你电脑上的那份会留到它收全' : '先不要删自己电脑上的'}。${S.adminOnline ? '' : '等它打开后会自动传过去。'}</p>`;
  const few = full.length > 1 || going ? '' : `<p class="warn">${full.length ? '只有一份完整的，建议再有一个人下载。' : '还没有电脑存全原图。'}</p>`;
  const state = (h) => (h.part ? ['部分', 'dim', `只存了几${wordsOf(a).unit}`] : h.current ? ['完整', 'dim', `存着全部${wordsOf(a).part}`] : ['未更新', 'warn', '创建人换过图片，他那里还是以前的']);
  return `<section class="holders" aria-label="存着的人"><h2>${ico('backup', 17)}存着的人<small>${a.holders.length} 份</small></h2>
    <ul>${a.holders.map((h) => { const [text, cls, tip] = state(h); return `<li data-key="${esc(h.id)}"><i class="dot${h.online ? ' on' : ''}" title="${h.online ? '在线' : '不在线'}"></i><span class="grow" title="${h.online ? '在线' : '不在线'}">${esc(who(h.id, h.name))}</span><small class="${cls}" title="${tip}">${text}</small></li>`; }).join('')}</ul>${safe}${few}</section>`;
}

// lookThumb 是一套造型的卡片：一样高，宽按图片的比例。点了在下面看它的全部图片
function lookThumb(l, on) {
  const p = lookPhoto(l);
  return `<button type="button" class="look-card" style="--r:${ratioOf(p?.file, 0.75)}" data-key="${l.id}" data-act="open-look" data-id="${l.id}" aria-pressed="${on}">
    <span class="look-pic">${p ? pic(p.file, '') : ''}${p ? scoreMark(l, p.slot, p.file) : ''}</span><b title="${esc(l.name)}">${esc(l.name)}</b></button>`;
}
acts['open-look'] = (el) => {
  const l = S.lookById.get(el.dataset.id);
  history.replaceState(null, '', assetLink(S.byId.get(l.asset), { look: l.id })); // 复制地址、返回时还是这一套
  ui.route = resolveRoute(location.hash);
  render();
  document.getElementById(l.id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); // 造型多时，下面的图在屏幕外面
};

acts['look-nav'] = (el) => {
  const row = $('.look-cards');
  row.scrollBy({ left: Number(el.dataset.step) * row.clientWidth * 0.8, behavior: 'smooth' });
};

// paintLooks 每次画完、窗口或左边的大图变了大小以后叫：定造型行的高，让图片下沿和左边大图的下沿平齐；
// 大图在上面时（窄窗口、手机）、剩下的高度太矮时，用样式里的高。两头还有没露出来的，才显示左右的箭头
let shownLook = '';
const looksWatcher = new ResizeObserver(() => paintLooks());
const MIN_LOOK = 88, MAX_LOOK = 420;
function paintLooks() {
  const row = $('.look-cards'), big = $('.asset-media .cover');
  if (!row || !big) { shownLook = ''; return; }
  for (const el of [big, $('.asset-summary'), row]) looksWatcher.observe(el); // 已经在看的不会重复
  const at = big.getBoundingClientRect(), pics = $('.look-pic', row).getBoundingClientRect();
  const h = at.right <= pics.left + row.scrollLeft + 1 ? Math.round(at.bottom - pics.top) : 0;
  if (h >= MIN_LOOK) row.style.setProperty('--h', `${Math.min(h, MAX_LOOK)}px`); else row.style.removeProperty('--h');
  const on = $('[aria-pressed=true]', row);
  if (on && on.dataset.id !== shownLook) { // 换了一套时，滑到看得见的地方
    const first = !shownLook, a = on.offsetLeft, b = a + on.offsetWidth;
    shownLook = on.dataset.id;
    if (a < row.scrollLeft || b > row.scrollLeft + row.clientWidth) row.scrollTo({ left: a - (row.clientWidth - on.offsetWidth) / 2, behavior: first ? 'instant' : 'smooth' });
  }
  paintNav(row);
}
// paintHead 决定造型卡片右上角的分数横排还是竖排：图片那一行够长，放得下名字、按钮和横着的分数时才横排。
// 按图片的宽算，不按卡片的宽：卡片是包着内容的，分数横过来会把它撑宽
const headWatcher = new ResizeObserver(() => paintHead());
function paintHead() {
  const score = $('.look > header .look-score');
  if (!score) return;
  const box = score.closest('.look'), name = $('.look-name', box), pics = box.querySelectorAll('.strip figure');
  headWatcher.observe(box);
  const wide = (el) => { el.style.width = 'max-content'; const w = el.offsetWidth; el.style.width = ''; return w; };
  score.classList.add('flat');
  const need = wide(name) + 20 + wide(score), room = pics.length ? pics[pics.length - 1].getBoundingClientRect().right - pics[0].getBoundingClientRect().left : 0;
  const oneLine = pics.length && pics[0].offsetTop === pics[pics.length - 1].offsetTop; // 窄窗口里图会换行，那时卡片占满一行
  score.classList.toggle('flat', need <= (oneLine ? room : $('.strip', box).clientWidth));
}
function paintNav(row) {
  const [left, right] = row.parentElement.querySelectorAll('.look-nav');
  left.hidden = row.scrollLeft < 4;
  right.hidden = row.scrollLeft + row.clientWidth > row.scrollWidth - 4;
  row.parentElement.style.setProperty('--mid', `${$('.look-pic', row).offsetHeight / 2}px`);
}
document.addEventListener('scroll', (e) => { if (e.target.classList?.contains('look-cards')) paintNav(e.target); }, true);

acts['rename-look'] = (el) => {
  const { id } = el.dataset, was = S.lookById.get(id).name;
  const d = openDialog({
    title: `改造型名「${was}」`,
    cls: 'rename-dialog',
    view: (d) => (S.lookById.has(id) ? `<form data-form="save"><div class="body">${field('造型名', `<input name="name" value="${esc(was)}" maxlength="${MAX_LOOK_NAME}" autocomplete="off" data-focus>`)}${errorLine(d)}</div>
      <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '')}</footer></form>` : ''),
    forms: {
      async save({ name }) {
        name = name.trim();
        if (!name) { d.error = '请填写造型名'; d.paint(); return; }
        if (name === was || await d.run(() => saveLook(S.lookById.get(id), { name }), '已改名')) d.close();
      },
    },
  });
};

// lookCard 是点开的那套造型：上面是头部栏，左边两行是名字和按钮、标签，右边是分数，一行一个，够长时横着排；下面是图片。卡片刚好包住内容，不留空白
function lookCard(a, l, image) {
  return `<article id="${l.id}" data-key="${l.id}" class="look"><header>
      <div class="look-info"><div class="look-name"><h3>${esc(l.name)}</h3>
        ${l.canEdit ? btn('edit', '改名', `data-act="rename-look" data-id="${l.id}" title="改这套造型的名字"`, 'quiet mini') : ''}
        ${l.canEdit && emptySlots(l).length ? btn('plus', '补图', `data-act="fill-look" data-id="${l.id}" title="给「${esc(l.name)}」加上还没有的图"`, 'quiet mini') : ''}
        ${lookLocalBtn(a, l)}
        ${l.canEdit ? btn('trash', '删除', `data-act="purge" data-id="${a.id}" data-look="${l.id}" title="从资产库里删除这套造型，所有人都看不到了，不能恢复"`, 'quiet mini danger-text') : ''}</div>
        ${tagList(l.tags)}</div>
      ${lookScores(l)}</header>
    ${lookImages(a, l, image)}</article>`;
}

// ---------- 声线试听 ----------

const clipName = (a, i) => a.clips?.[i] || a.voices[i].name; // 和存在本机的文件名一样（用户定的）
const voiceBusy = new Map(); // 正在上传音频的资产 -> 进度
function voicePanel(a) {
  const busy = voiceBusy.get(a.id);
  return `<section class="voice" aria-label="声线试听"><h2>${ico('music', 17)}声线试听</h2>
    ${a.voices.map((v, i) => `<div class="clip" data-key="${v.hash}"><span title="${esc(clipName(a, i))}">${esc(clipName(a, i))}</span>
      ${a.canEdit ? btn('x', '移除', `data-act="drop-voice" data-id="${a.id}" data-hash="${v.hash}"${attr(busy, 'disabled')}`, 'quiet') : ''}
      <audio controls controlslist="nodownload" preload="${a.local ? 'metadata' : 'none'}" aria-label="${esc(clipName(a, i))}" src="${fileUrl(v)}"></audio></div>`).join('')}
    ${!a.voices.length && !a.canEdit ? '<p class="dim">暂无试听音频</p>' : ''}
    ${a.canEdit ? dropZone('voice', { accept: AUDIO_ACCEPT, multiple: true, label: '添加声线音频', cls: 'line', disabled: !!busy, arg: a.id }, busy || `${ico('upload', 15)}点击或拖入音频`) : ''}</section>`;
}
document.addEventListener('play', (e) => document.querySelectorAll('audio').forEach((x) => { if (x !== e.target) x.pause(); }), true);

drops.voice = async (files, id) => {
  const total = files.reduce((n, f) => n + f.size, 0);
  const tell = (text) => { voiceBusy.set(id, text); render(); };
  await act(`voice-${id}`, async () => {
    tell('上传中…');
    try {
      const big = files.find((f) => f.size > MAX_FILE_MB << 20);
      if (big) throw new Error(`「${big.name}」超过 ${MAX_FILE_MB} MB`);
      const done = await stageAll(files.map((file) => ({ file, kind: 'audio' })), (n) => tell(`上传中 ${Math.round((100 * n) / total)}%`));
      const a = S.byId.get(id);
      const voices = uniqueFiles([...a.voices, ...done]);
      if (voices.length === a.voices.length) throw new Error('这段音频已经有了');
      await saveAsset(a, { voices });
    } finally { voiceBusy.delete(id); render(); }
  }, `已添加 ${files.length} 段音频`);
};
acts['drop-voice'] = ({ dataset: x }) => {
  const a = S.byId.get(x.id), name = clipName(a, a.voices.findIndex((f) => f.hash === x.hash));
  confirmDo({
    title: '移除试听音频？', icon: 'x', action: '移除', danger: true, ok: '已移除音频',
    body: `<p>「${esc(name)}」会从这项资产里去掉。</p>`,
    run: () => { const a = S.byId.get(x.id); return saveAsset(a, { voices: a.voices.filter((f) => f.hash !== x.hash) }); },
  });
};

// ---------- 编辑资料 ----------

// 改名在资产名旁边，不在这里
function editAsset(id) {
  const start = S.byId.get(id);
  const v = { gender: start.gender, style: start.style, pids: projectsOf(start) };
  const before = JSON.stringify(v);
  const about = (a) => JSON.stringify([a.gender, a.style, a.tags, a.age, a.voice, a.owner]);
  const repool = () => (v.gender !== start.gender || v.style !== start.style) && S.looksOf(id).some((l) => l.head || l.mood || l.body);
  const stale = () => about(S.byId.get(id)) !== about(start); // 造型、名字变了也会更新时间，资料没变就不要紧
  const tags = tagBox(start.tags, () => d.paint());
  const seer = roleSeer(tags, () => { const l = S.looksOf(id)[0]; return l?.files.bodyTurn[0] ?? photoOf(S.looksOf(id))?.file; }, () => d.paint());
  const d = openDialog({
    title: `编辑「${start.name}」`,
    cls: 'edit-dialog',
    tagBox: tags,
    view(d) {
      if (!S.byId.get(id)) return '';
      return `<form data-form="save" novalidate><div class="body grid">
        ${stale() && !d.busy ? '<p role="alert" class="field full error" data-key="stale">资产资料刚被别人改过，请关闭后重新编辑。</p>' : ''}
        ${traits(v.gender, v.style)}
        ${repool() ? '<p class="field full warn" role="status" data-key="repool">改了性别或画风，这项资产的图片要重新评分。改回来，以前的分数还在。</p>' : ''}
        <div class="field full" data-key="projects"><span>所属项目</span>${projectPicker(v.pids, d.busy)}</div>
        <div class="field full" data-key="tags"><span class="with-see">风格标签${seer.view()}</span>${tags.view(attr(d.busy, 'disabled'))}</div>
        ${d.error ? `<div class="field full" data-key="wrong">${errorLine(d)}</div>` : ''}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '', { off: stale() })}</footer></form>`;
    },
    dirty: () => JSON.stringify(v) !== before || tags.changed() || !!$('[data-input=tag]', d.el)?.value.trim(),
    inputs: { ...tags.inputs, project(el) { v.pids = toggle(v.pids, el.value, el.checked); dialogOf(el).paint(); } },
    acts: { ...tags.acts, see: () => seer.see(), trait(el) { v[el.dataset.keyOf] = el.dataset.value; dialogOf(el).paint(); } },
    forms: {
      async save() {
        const list = tags.take(d.el);
        if (await d.run(async () => {
          await saveAsset(S.byId.get(id), { tags: list, gender: v.gender, style: v.style });
          await saveProjects(id, v.pids);
        }, '已保存')) d.close();
      },
    },
  });
}
