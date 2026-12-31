'use strict';

// 资产详情：资料、下载、谁存着、声线试听、各套造型。

// saveAsset 把一项资产的资料整个提交一遍，改了哪些在 change 里
const saveAsset = (a, change) => post(`/api/library/assets/${a.id}`, { name: a.name, gender: a.gender, style: a.style, age: a.age, voice: a.voice, tags: a.tags, voices: a.voices, updated: a.updated, ...change });

const cover = (f, alt, shape = false) => `<div class="cover">${f ? pic(f, alt, shape) : '<span>还没有图片</span>'}</div>`;
const tagList = (tags, label = '') => (tags.length ? `<div class="tags"${label && ` aria-label="${label}"`}>${tags.map((t) => `<span>${esc(t)}</span>`).join('')}</div>` : '');
// lookScores 是一套造型的人像分、氛围分和名次。没有这种图的不显示，没上榜的写“评测中”；点开看每张图的
function lookScores(l) {
  if (!l.rated) return '';
  const item = (c, name, has) => (!has ? '' : c ? `<span>${name} <b>${showScore(c.score)}</b>${c.status === '暂定' ? ' 暂定' : ''}<i>（第 ${c.rank} / ${c.of} 名）</i></span>` : `<span>${name}<i>评测中</i></span>`);
  return `<button type="button" class="look-score" data-act="scores" data-look="${l.id}" title="看每张图的分数">${item(l.head, '人像', l.files.headFront.length)}${item(l.mood, '氛围', l.files.mood.length)}</button>`;
}
function scoresDialog(id) {
  openDialog({
    title: () => `「${S.lookById.get(id).name}」的分数`,
    cls: 'scores-dialog',
    view() {
      const l = S.lookById.get(id);
      if (!l) return '';
      const row = (slot) => l.files[slot].map((f, i) => { const c = scoreOf(l, slot, f); return `<li data-key="${slot}-${f.hash}">${pic(f, '')}<span class="grow">${slotName(slot)}${l.files[slot].length > 1 ? ` ${i + 1}` : ''}</span>${c ? `${trialTag(c)}<b>${showScore(c.score)}</b>` : '<span class="dim">评测中</span>'}</li>`; }).join('');
      return `<div class="body"><ul class="pic-scores">${row('headFront')}${row('mood')}</ul><p class="dim">5 分约为本池平均水平。相差 0.5 分以内，基本分不出高低。</p></div>`;
    },
  });
}
acts.scores = (el) => scoresDialog(el.dataset.look);

function assetPage(id) {
  const a = S.byId.get(id);
  if (!a) return `<main class="page"><div class="empty"><h1>找不到这项资产</h1><p>可能已经清理了，或者资料还没传过来。</p><a class="btn" href="#/" title="返回资产库">${ico('undo', 15)}返回</a></div></main>`;
  const looks = S.looksOf(id), image = ui.route.query.get('image'); // 从旧到新，新增的在最后
  const open = looks.find((l) => l.id === ui.route.query.get('look')) ?? looks[0];
  const photo = photoOf(S.looksOf(id));
  const projects = S.projects.filter((p) => a.projects.includes(p.ref));
  return `<main class="page person" data-key="asset-${id}">
    <header class="asset-summary">
      <div class="asset-title"><h1 title="资产名">${esc(a.name)}</h1>
        <span class="trait" title="性别">${esc(a.gender)}</span><span class="trait" title="画风">${esc(a.style)}</span>${cleanedTag(a.cleaned)}</div>
      ${tagList(a.tags, '自定义标签')}
      <div class="acts">${downloadBtn(a)}${S.readonly ? '' : btn('edit', '编辑', `data-act="edit-asset" data-id="${id}" title="${a.canEdit ? '编辑资产名、性别、画风、标签和所属项目' : '只有创建人和管理员可以编辑'}"${attr(!a.canEdit, 'disabled')}`)}
        ${a.canEdit && !a.cleaned ? btn('trash', '清理', `data-act="clean" data-id="${id}" title="清理整项资产，会带上标记，不会马上消失"`) : ''}
        ${S.me.admin ? btn('trash', '删除', `data-act="purge" data-id="${id}" title="彻底清理：马上从所有人的资产库里消失，不能恢复"`, 'danger-text') : ''}</div>
      ${a.job?.error && !a.auto ? `<p class="asset-note error" role="status" data-key="note">还没下载好：${esc(a.job.error)}${/自动|接着/.test(a.job.error) ? '' : '。会自动重试'}</p>` : ''}
      ${a.cleaned ? `<div class="asset-row cleaned" data-key="clean"><p class="grow">${markText(a.cleaned)}。资产照常能用，存着的人都清理后才消失</p>${a.canEdit ? btn('undo', '恢复', `data-act="clean-undo" data-id="${id}" title="取消清理，去掉标记"`) : ''}</div>` : ''}
    </header>
    <aside class="asset-media">
      ${cover(photo?.file, a.name, true)}
      ${voicePanel(a)}
      <dl class="asset-meta">
        <div><dt>所属项目${projectGroups(a.canEdit).length && !S.readonly ? btn('edit', '调整', `data-act="asset-projects" data-id="${id}" title="调整所属项目"`, 'quiet mini') : ''}</dt>
          <dd class="project-links">${projects.length ? projects.map((p) => `<a href="${projectLink(p)}">${esc(p.name)}</a>`).join('') : '未关联项目'}</dd></div>
        <div><dt>创建人${S.me.admin ? btn('user', '分配', `data-act="owner" data-id="${id}" title="把创建人改成别人"`, 'quiet mini') : ''}</dt><dd title="${esc(a.ownerName)}">${esc(who(a.owner, a.ownerName))}</dd></div>
      </dl>
      ${S.readonly ? '' : holdersPanel(a)}
    </aside>
    <section class="looks">
      <div class="bar"><h2>${looks.length} 套造型</h2>${S.readonly ? '' : btn('plus', '新增', `data-act="new-look" data-id="${id}" title="给这项资产新增一套造型"`)}</div>
      ${looks.length > 1 ? `<div class="look-cards" role="group" aria-label="造型">${looks.map((l) => lookThumb(l, l === open)).join('')}</div>` : ''}
      ${open ? lookCard(a, open, image) : ''}
    </section>
  </main>`;
}
acts['new-look'] = (el) => createDialog(el.dataset.id);
acts['edit-asset'] = (el) => editAsset(el.dataset.id);

// downloadBtn 和审片的「备份」是一样的：点了以后变灰，存好了写「已下载」，鼠标移上去变成能做的事。
// 创建人、上传人和管理员的电脑会自动存，不用点
const swapBtn = (icon, was, then, attrs, thenIcon = 'x') => `<button type="button" class="btn swap" aria-label="${then}" ${attrs}><span class="was">${ico(icon, 15)}<span>${was}</span></span><span class="then">${ico(thenIcon, 15)}<span>${then}</span></span></button>`;
function downloadBtn(a) {
  if (S.readonly) return `<a class="btn primary" href="/api/library/download/${a.id}" download title="下载原图的压缩包，共 ${mb(a.size)}">${ico('download', 15)}<span>下载</span></a>`;
  const id = `data-id="${a.id}"`;
  const { got = 0, total = 0 } = a.job ?? {};
  const state = keepState(a);
  if (state === 'none') return btn('download', '下载', `data-act="download" ${id} title="把原图${a.voices.length ? '和音频' : ''}存到「资产库」文件夹，共 ${mb(a.size)}"`, 'primary');
  if (state === 'old') return btn('download', '更新', `data-act="download" ${id} title="创建人换过图片，点击更新到最新的"`, 'primary');
  if (state === 'leaving') return swapBtn('trash', '等待清理', '继续保留', `data-act="download" ${id} title="管理员的电脑还没收全原图，收全以后自动清理本机的"`, 'undo');
  if (state === 'saved') {
    return canDropLocal(a, S.me.admin) ? swapBtn('check', '已下载', '清理本机资产', `data-act="drop-local" ${id} title="只清理这台电脑上存着的，移到${S.trash}"`, 'trash')
      : btn('check', '已下载', 'disabled title="管理员的电脑自动存着全部资产，是最后的备份"');
  }
  const text = state === 'error' ? '等待下载' : `下载中${total ? ` ${Math.floor((100 * got) / total)}%` : ''}`;
  return a.auto ? btn('spinner', text, 'disabled title="会自动存一份到这台电脑"') : swapBtn('spinner', text, '取消下载', `data-act="download-stop" ${id} title="不存到本机了"`);
}

const markText = (m) => `${esc(who(m.by, m.byName))} 在 ${when(m.at)} 清理了${m.reason ? `，原因：${esc(m.reason)}` : ''}`;
function holdersPanel(a) {
  const going = a.local === 'leaving';
  const safe = a.safe || !a.mine ? '' : `<p class="warn">管理员的电脑还没收到原图，${going ? '你电脑上的那份会留到它收全' : '先不要删自己电脑上的'}。${S.adminOnline ? '' : '等它打开后会自动传过去。'}</p>`;
  const few = a.holders.length > 1 || a.cleaned || going ? '' : `<p class="warn">${a.holders.length ? '只有一份，建议再有一个人下载。' : '还没有电脑存全原图。'}</p>`;
  return `<section class="holders" aria-label="存着的人"><h2>${ico('backup', 17)}存着的人<small>${a.holders.length} 份</small></h2>
    <ul>${a.holders.map((h) => `<li data-key="${esc(h.id)}"><i class="dot${h.online ? ' on' : ''}" title="${h.online ? '在线' : '不在线'}"></i><span class="grow" title="${h.online ? '在线' : '不在线'}">${esc(who(h.id, h.name))}</span><small class="${h.current ? 'dim' : 'warn'}">${h.current ? '最新' : '未更新'}</small></li>`).join('')}</ul>${safe}${few}</section>`;
}

// lookThumb 是一套造型的卡片：一样高，宽按图片的比例。点了在下面看它的全部图位
function lookThumb(l, on) {
  const p = lookPhoto(l);
  return `<button type="button" class="look-card" style="--r:${ratioOf(p?.file, 0.75)}" data-key="${l.id}" data-act="open-look" data-id="${l.id}" aria-pressed="${on}">
    <span class="look-pic">${p ? pic(p.file, '') : ''}${cleanedTag(l.cleaned)}${p ? scoreMark(l, p.slot, p.file) : ''}</span><b title="${esc(l.name)}">${esc(l.name)}</b></button>`;
}
acts['open-look'] = (el) => {
  const l = S.lookById.get(el.dataset.id);
  history.replaceState(null, '', assetLink(S.byId.get(l.asset), { look: l.id })); // 复制地址、返回时还是这一套
  ui.route = resolveRoute(location.hash);
  render();
  document.getElementById(l.id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); // 造型多时，下面的图位在屏幕外面
};

function lookCard(a, l, image) {
  const ids = `data-id="${a.id}" data-look="${l.id}"`;
  return `<article id="${l.id}" data-key="${l.id}" class="look"><header>
      <div><h3>${esc(l.name)}${cleanedTag(l.cleaned)}</h3><p>${esc(who(l.owner, l.ownerName))} 上传于 ${when(l.created)}${l.cleaned ? `<br>${markText(l.cleaned)}` : ''}</p></div>
      <div class="look-acts">${lookScores(l)}
        ${!l.canEdit ? '' : l.cleaned ? btn('undo', '恢复', `data-act="clean-undo" data-id="${l.id}" title="取消清理这套造型"`, 'quiet') : btn('trash', '清理', `data-act="clean" ${ids} title="清理「${esc(l.name)}」这套造型"`, 'quiet')}
        ${S.me.admin ? btn('trash', '删除', `data-act="purge" ${ids} title="彻底清理「${esc(l.name)}」这套造型，不能恢复"`, 'quiet danger-text') : ''}</div></header>
    ${lookImages(a, l, image)}
    ${l.tags.length ? `<div class="extra">${tagList(l.tags)}</div>` : ''}</article>`;
}

// ---------- 声线试听 ----------

const voiceBusy = new Map(); // 正在上传音频的资产 -> 进度
function voicePanel(a) {
  const busy = voiceBusy.get(a.id);
  return `<section class="voice" aria-label="声线试听"><h2>${ico('music', 17)}声线试听</h2>
    ${a.voices.map((v) => `<div class="clip" data-key="${v.hash}"><span title="${esc(v.name)}">${esc(v.name)}</span>
      ${a.canEdit ? btn('x', '移除', `data-act="drop-voice" data-id="${a.id}" data-hash="${v.hash}"${attr(busy, 'disabled')}`, 'quiet') : ''}
      <audio controls controlslist="nodownload" preload="${a.local ? 'metadata' : 'none'}" aria-label="${esc(v.name)}" src="${fileUrl(v)}"></audio></div>`).join('')}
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
  const v = S.byId.get(x.id).voices.find((f) => f.hash === x.hash);
  confirmDo({
    title: '移除试听音频？', icon: 'x', action: '移除', danger: true, ok: '已移除音频',
    body: `<p>「${esc(v.name)}」会从这项资产里去掉。</p>`,
    run: () => { const a = S.byId.get(x.id); return saveAsset(a, { voices: a.voices.filter((f) => f.hash !== x.hash) }); },
  });
};

// ---------- 编辑资料 ----------

function editAsset(id) {
  const start = S.byId.get(id);
  const v = { gender: start.gender, style: start.style, pids: projectsOf(start) };
  const before = JSON.stringify(v);
  const typed = {}; // 用户改过的字
  const about = (a) => JSON.stringify([a.name, a.gender, a.style, a.tags, a.age, a.voice, a.owner]);
  const named = nameField({ value: start.name, self: () => id, gender: () => v.gender, paint: () => d.paint(), when: '保存' });
  const repool = () => (v.gender !== start.gender || v.style !== start.style) && S.looksOf(id).some((l) => l.head || l.mood);
  const stale = () => about(S.byId.get(id)) !== about(start); // 造型变了也会更新时间，资料没变就不要紧
  const d = openDialog({
    title: '编辑资产资料',
    view(d) {
      const a = S.byId.get(id);
      if (!a) return '';
      return `<form data-form="save" novalidate><div class="body grid">
        ${stale() && !d.busy ? '<p role="alert" class="field full error" data-key="stale">资产资料刚被别人改过，请关闭后重新编辑。</p>' : ''}
        <div class="field full" data-key="name"><div class="field"><span>资产名</span><div class="with-dice"><input name="name" value="${esc(start.name)}" maxlength="${MAX_ASSET_NAME}" autocomplete="off" aria-label="资产名" data-input="typed">${diceBtn()}</div>${named.note()}</div></div>
        ${projectSelect(v.pids)}${traits(v.gender, v.style)}
        ${repool() ? '<p class="field full warn" role="status" data-key="repool">改了性别或画风，这项资产的图片要重新评分。改回来，以前的分数还在。</p>' : ''}
        <div class="field full" data-key="tags">${field('风格标签', `<input name="tags" value="${esc(start.tags.join('，'))}" autocomplete="off" data-input="typed">`, '用逗号分隔')}</div>
        ${d.error ? `<div class="field full" data-key="wrong">${errorLine(d)}</div>` : ''}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '', { off: stale() })}</footer></form>`;
    },
    dirty: () => JSON.stringify(v) !== before || named.name !== start.name || ('tags' in typed && typed.tags !== start.tags.join('，')),
    inputs: {
      typed(el) { if (el.name === 'name') named.typed(el.value); else typed[el.name] = el.value; },
      project(el) { v.pids = toggle(v.pids, el.value, el.checked); dialogOf(el).paint(); },
    },
    acts: { ...nameActs(() => named), trait(el) { v[el.dataset.keyOf] = el.dataset.value; dialogOf(el).paint(); } },
    forms: {
      async save({ name, tags }) {
        d.error = !name.trim() ? '请填写资产名' : named.problem() ? `「${name.trim()}」已被使用，请换一个名字` : '';
        if (d.error) { d.paint(); return; }
        if (await d.run(async () => {
          const a = S.byId.get(id);
          await saveAsset(a, { ...named.body(), tags: splitTags(tags), gender: v.gender, style: v.style });
          await saveProjects(id, v.pids);
        }, '已保存')) d.close();
      },
    },
  });
}
