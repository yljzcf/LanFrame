'use strict';

// 场景（用户定的）：和角色一样，一个场景一个页面，下面是一个个变体（光线、布置不同，比如白天、夜晚）；变体里能放很多张图，不分图位，第一张是封面。
// 场景页就是资产页（assetPage），图都存在造型的氛围图里，所以上传、下载、看大图、选用这些都和角色走同一条路。不参加评分，不认放没放错。
// 和角色分开看，切换在首页筛选里「只看我的」的右边。上传时自动识别，写出来的是草稿，由人改过再保存。

const FIRST_VARIANT = '默认'; // 第一个变体没起名时叫什么，和程序里的 FirstVariant 一样
const TIMES = ['清晨', '早晨', '上午', '白天', '中午', '下午', '傍晚', '黄昏', '日出', '日落', '夜晚', '深夜', '晴天', '晴朗', '阴天', '多云', '雨天', '雨夜', '雪天', '雾天'];
const sceneNamed = (name) => S.assets.find((a) => a.scene && nameKey(a.name) === nameKey(name));

// ---------- 识别 ----------

const cannotSee = () => (S.me.admin ? '这台 Mac 认不了图：要 macOS 27，并且打开 Apple 智能' : '认不了图：管理员的电脑不在线');
// describe 请程序看一张图写标签，见 app/describe.go。source 是新选的文件，或者库里已有的图
async function describe(kind, source) {
  const blob = source instanceof File ? await smallJpeg(source, 1024) : await (await fetch(thumbUrl(source))).blob();
  return api(`/api/library/describe/${kind}`, { method: 'POST', body: blob });
}
const SEEN_TAGS = ['site', 'time', 'mood', 'things'];
// seenScene 把识别的结果变成场景的资料。light 是时间和光线，跟着变体走，其他标签是整个场景的
const seenScene = (r) => ({ name: (r.name?.[0] ?? '').replace(/的?(场景图?|画面|背景|布置)$/, ''), gender: PLACES.includes(r.place?.[0]) ? r.place[0] : '', style: STYLES.includes(r.style?.[0]) ? r.style[0] : '',
  tags: [...new Set(SEEN_TAGS.flatMap((k) => r[k] ?? []))].filter((t) => !PLACES.includes(t)), variant: r.time?.[0] ?? '', light: [...r.time ?? [], ...r.mood ?? []] });
// partTags 把标签分成变体的（时间、光线）和整个场景的
const partTags = (tags, light = []) => { const mine = (t) => TIMES.includes(t) || light.includes(t); return { own: tags.filter(mine), all: tags.filter((t) => !mine(t)) }; };
const seenRole = (r) => [...new Set(['hair', 'wear', 'extra', 'feel'].flatMap((k) => r[k] ?? []))];

// seeBtn 是角色标签旁边的「识别」。run 返回要看的图；没有图、认不了时按不了
const seeBtn = (busy, off, why) => btn(busy ? 'spinner' : 'search', busy ? '等待' : '识别', `data-act="see" title="${esc(why || '看图写出发型、衣服、配饰和气质，当作草稿，写错的自己去掉')}"${attr(busy || off || !S.describe, 'disabled')}`, 'quiet mini');
// roleSeer 管「识别」：点了看 pick() 给的那张图，把认出来的加进标签框
function roleSeer(tags, pick, paint) {
  const s = { busy: false, error: '' };
  return Object.assign(s, {
    view: () => { const none = !pick(); return `${seeBtn(s.busy, none, !S.describe ? cannotSee() : none ? '先放一张图' : '')}${s.error ? `<small class="error" role="alert">${esc(s.error)}</small>` : ''}`; },
    async see() {
      const f = pick();
      if (!f || s.busy) return;
      Object.assign(s, { busy: true, error: '' });
      paint();
      try { const list = seenRole(await describe('role', f)); if (list.length) tags.add(list.join(',')); else s.error = '没认出来，请手动填写'; } catch (e) { s.error = e.message; }
      s.busy = false;
      paint();
    },
  });
}

// ---------- 上传 ----------

let sceneRow = 0;
// sceneDialog 上传场景：一次能选很多张，每张一行，一行是一个变体。只是角度不同的点「并到上面」，放在同一行；
// 光线、布置不同的另起一行，场景名一样就归到同一个场景，资产库里已经有的也一样。into 是在场景页里新增变体，那时场景已经定了
function sceneDialog(first = [], into = '') {
  const scope = scopeProject(), pids = !into && (scope?.pid || scope?.old) ? [pidOf(scope)] : [];
  let rows = [], error = '', step = '', seeing = false;
  const rowOf = (el) => rows.find((x) => x.key === el.closest('[data-row]').dataset.row);
  const bare = (file) => file.name.replace(/\.[^.]*$/, '');
  const keyOf = (x) => into || nameKey(x.name);
  // homeOf 是这一行归到哪里：资产库里已有的场景，或者上面同名的一行；都没有就是新场景
  const homeOf = (x) => (into ? S.byId.get(into) : !x.name.trim() ? null : sceneNamed(x.name) ?? rows.slice(0, rows.indexOf(x)).find((r) => keyOf(r) === keyOf(x)));

  // shot 是一张图，类型不对、太大的不收
  const shot = (file) => {
    if (file.type && !IMAGE_ACCEPT.split(',').includes(file.type)) error = '请选择 JPG、PNG、WebP 或 GIF 图片';
    else if (file.size > MAX_FILE_MB << 20) error = `「${file.name}」超过 ${MAX_FILE_MB} MB`;
    else return { key: `p${++sceneRow}`, file, kind: 'image', url: URL.createObjectURL(file) };
    return null;
  };
  function add(files, key) {
    error = '';
    const same = rows.find((x) => x.key === key); // 加到这一行里
    for (const file of files) {
      const p = shot(file);
      if (!p) continue;
      if (same) { same.pics.push(p); continue; }
      const x = { key: `s${++sceneRow}`, pics: [p], name: S.describe ? '' : bare(file), variant: '', gender: '', style: '', light: [], state: S.describe ? 'wait' : 'none', why: S.describe ? '' : cannotSee(), typed: {} };
      x.tags = tagBox([], () => d.paint());
      rows.push(x);
    }
    d.paint();
    look();
  }
  // look 一张张认。用户已经填了的不改
  async function look() {
    if (seeing) return;
    seeing = true;
    for (let x; d.open && (x = rows.find((r) => r.state === 'wait'));) {
      x.state = 'busy';
      d.paint();
      try {
        const got = seenScene(await describe('scene', x.pics[0].file));
        if (!x.typed.name) x.name = got.name || bare(x.pics[0].file);
        if (!x.typed.variant) x.variant = got.variant;
        x.gender ||= got.gender;
        x.style ||= got.style;
        x.light = got.light;
        x.state = 'done';
        if (got.tags.length) x.tags.add(got.tags.join(','));
      } catch (e) {
        Object.assign(x, { state: 'none', why: e.message });
        if (!x.typed.name) x.name = bare(x.pics[0].file);
      }
      if (d.open) d.paint();
    }
    seeing = false;
  }

  const drop = (x) => x.pics.forEach((p) => URL.revokeObjectURL(p.url));
  const pickOne = (x, key, options, label) => `<div class="trait-options" role="group" aria-label="${label}">${options.map((v) => `<button type="button" aria-pressed="${x[key] === v}" data-act="row-set" data-key-of="${key}" data-value="${v}">${v}</button>`).join('')}</div>`;
  const text = (x, key, label, hint, max) => `<label class="scene-text"><span>${label}</span><input type="text" data-live data-input="row-text" data-key-of="${key}" value="${esc(x[key])}" maxlength="${max}" autocomplete="off" placeholder="${x.state === 'wait' || x.state === 'busy' ? '识别中…' : hint}"></label>`;
  const row = (x, i) => {
    const home = homeOf(x);
    return `<li data-key="${x.key}" data-row="${x.key}"><div class="scene-pics">${x.pics.map((p, n) => `<div class="scene-thumb${n ? '' : ' first'}" data-key="${p.key}"><img src="${p.url}" alt="${esc(p.file.name)}">${!n && x.pics.length > 1 ? '<b>封面</b>' : ''}<button type="button" class="remove-file" data-act="pic-x" data-pic="${p.key}" aria-label="不传${esc(p.file.name)}">${ico('x', 14)}</button></div>`).join('')}
        ${dropZone('file', { accept: IMAGE_ACCEPT, multiple: true, label: '这个变体再加几张图', arg: x.key }, `${ico('plus', 15)}<span>加图</span>`)}</div>
      <div class="scene-fields"><div class="scene-line">${into ? '' : text(x, 'name', '场景名', '如 医院走廊', MAX_ASSET_NAME)}${text(x, 'variant', '变体名', `${FIRST_VARIANT}，如 白天、夜晚`, MAX_LOOK_NAME)}${i ? btn('layers', '并到上面', 'data-act="row-up" title="只是角度不同，和上面一行放在一起"', 'quiet mini') : ''}</div>
        ${into ? '' : `<div class="scene-line" data-key="traits">${home ? `<small class="home" role="status">${ico('layers', 14)}归到${home.id ? '已有的' : '上面的'}「${esc(home.name)}」，算一个变体</small>` : pickOne(x, 'gender', PLACES, '室内外') + pickOne(x, 'style', STYLES, '画风')}</div>`}
        ${x.tags.view()}${x.state === 'busy' || x.state === 'wait' ? `<small class="dim" role="status">${x.state === 'busy' ? '正在识别…' : '排队识别'}</small>` : x.state === 'none' ? `<small class="dim" role="status">${esc(x.why)}</small>` : ''}</div></li>`;
  };

  // wrongOf 是一行还差什么
  const nameOf = (x) => x.variant.trim() || FIRST_VARIANT;
  function wrongOf(x) {
    if (!into && !x.name.trim()) return '还没填场景名';
    const home = homeOf(x), twin = rows.slice(0, rows.indexOf(x)).some((r) => keyOf(r) === keyOf(x) && nameKey(nameOf(r)) === nameKey(nameOf(x)));
    if (!home && !x.gender) return '还没选室内或室外';
    if (!home && !x.style) return '还没选画风';
    if (twin || home?.id && S.looksOf(home.id).some((l) => nameKey(l.name) === nameKey(nameOf(x)))) return `的变体名「${nameOf(x)}」和${twin ? '上面的' : `「${home.name}」里已有的`}一样，请换一个${twin ? '，只是角度不同就点「并到上面」' : '，或者到场景页里加图'}`;
    return '';
  }

  async function submit() {
    for (const x of rows) { const el = $(`[data-row="${x.key}"]`, d.el); if (el) x.tags.take(el); }
    const bad = rows.find(wrongOf);
    error = !rows.length ? '请上传图片' : bad ? `第 ${rows.indexOf(bad) + 1} 行${wrongOf(bad)}` : '';
    if (error) { d.paint(); if (bad) $(`[data-row="${bad.key}"]`, d.el)?.scrollIntoView({ block: 'nearest' }); return; }
    const all = rows.length;
    const made = new Map(); // 场景名 -> 刚传到的场景。刚建好的，资料还没刷新到网页上
    let last = into;
    const ok = await d.run(async () => {
      for (const x of [...rows]) {
        step = `上传第 ${all - rows.length + 1} / ${all} 行`;
        d.paint();
        await stageAll(x.pics);
        const home = into ? S.byId.get(into) : made.get(keyOf(x)) ?? sceneNamed(x.name), { own, all: shared } = partTags(x.tags.list, x.light);
        const look = { name: nameOf(x), files: { mood: uniqueFiles(x.pics.map((p) => p.done)) } };
        if (home) { // 场景的资料不改，它没有的标签跟着变体走
          last = home.id;
          await post('/api/library/looks', { asset: home.id, ...look, tags: x.tags.list.filter((t) => !home.tags.includes(t)) });
          made.set(keyOf(x), home);
        } else { // 后面还有同名的，标签先合起来
          const more = rows.filter((k) => k !== x && keyOf(k) === keyOf(x)).flatMap((k) => partTags(k.tags.list, k.light).all);
          const tags = [...new Set([...shared, ...more])];
          last = (await post('/api/library/assets', { scene: true, name: x.name, gender: x.gender, style: x.style, tags, look: { ...look, tags: own }, projects: pids })).id;
          made.set(keyOf(x), { id: last, tags });
        }
        drop(x);
        rows = rows.filter((k) => k !== x); // 传好的不再传第二遍
      }
    });
    step = '';
    d.paint();
    if (!ok) return;
    d.close();
    toast(into ? `已新增 ${all} 个变体` : made.size > 1 ? `已上传 ${made.size} 个场景` : `已上传「${S.byId.get(last)?.name ?? '场景'}」`);
    if (onGallery()) setFilters({ ...blankFilters, scene: true, sort: 'new', project: ui.filters.project && ui.filters.project !== 'none' ? ui.filters.project : '' }); else render(); // 最新的在前，不然找不到
  }

  const title = into ? `「${esc(S.byId.get(into).name)}」新增变体` : '上传场景';
  const d = openDialog({
    title: into ? '新增变体' : '上传场景',
    bare: true,
    cls: 'create-dialog new-scene',
    tagBox: (el) => rowOf(el)?.tags,
    view(d) {
      if (into && !S.byId.has(into)) return '';
      const off = attr(d.busy, 'disabled'), wrong = error || d.error;
      return `<form data-form="create" novalidate data-key="form"><section class="pane main-pane" data-key="main-pane"><header><h2>${title}</h2><button type="button" class="icon-btn" data-act="close" aria-label="关闭"${off}>${ico('x', 20)}</button></header>
        <div class="body"><fieldset${off}>${rows.length ? `<ul class="scene-rows">${rows.map(row).join('')}</ul>` : ''}
          <div class="scene-add${rows.length ? '' : ' big'}" data-key="add">${dropZone('file', { accept: IMAGE_ACCEPT, multiple: true, label: '添加图片' }, `${ico(rows.length ? 'plus' : 'image', rows.length ? 18 : 34)}<span>${rows.length ? '再加一行' : '<b>点击上传</b> 或拖入，可以多选'}</span>`)}</div>
          <p class="image-hint">每行是一个变体。只是角度不同，点「并到上面」放在一起；光线、布置不同就分开${into ? '' : '，场景名一样会归到同一个场景'}。${S.describe ? '名称和标签是自动识别的，请看过再创建。' : ''}${pids.length ? `创建后加入项目「${esc(scope.name)}」。` : ''}</p></fieldset></div>
        <footer>${wrong ? `<p class="error" role="alert" data-key="error">${esc(wrong)}</p>` : ''}<small class="destination" role="status">${step ? `<span>${step}</span>` : ''}</small>
          ${cancelBtn(d)}${submitBtn(d, 'check', '创建', '', { off: !rows.length })}</footer></section></form>`;
    },
    dirty: () => rows.length > 0,
    forms: { create: submit },
    inputs: { 'row-text'(el) { const x = rowOf(el), key = el.dataset.keyOf; x[key] = el.value; x.typed[key] = true; error = ''; d.paint(); }, tag: (el, e) => rowOf(el).tags.inputs.tag(el, e) },
    acts: {
      'tag-x': (el) => rowOf(el).tags.acts['tag-x'](el),
      'row-set'(el) { rowOf(el)[el.dataset.keyOf] = el.dataset.value; error = ''; d.paint(); },
      'pic-x'(el) {
        const x = rowOf(el), p = x.pics.find((k) => k.key === el.dataset.pic);
        URL.revokeObjectURL(p.url);
        x.pics = x.pics.filter((k) => k !== p);
        if (!x.pics.length) rows = rows.filter((k) => k !== x);
        d.paint();
      },
      'row-up'(el) { // 图和标签都并过去，名字听上面的
        const x = rowOf(el), up = rows[rows.indexOf(x) - 1];
        up.pics.push(...x.pics);
        up.light = [...up.light, ...x.light];
        rows = rows.filter((k) => k !== x);
        error = '';
        if (x.tags.list.length) up.tags.add(x.tags.list.join(',')); else d.paint();
      },
    },
    drops: { file: add },
    closed() { rows.forEach(drop); rows = []; },
  });
  if (first.length) add(first);
}
acts['new-scene'] = () => sceneDialog();

// ---------- 场景页里和角色不一样的 ----------

const scenePics = (a) => S.looksOf(a.id).flatMap((l) => l.files.mood);
const sameScenes = (a) => S.assets.filter((x) => x.scene && x.id !== a.id && nameKey(x.name) === nameKey(a.name)).sort((x, y) => x.created - y.created);

// variantCard 是点开的那个变体：名字、按钮和标签，全部图片，提示词
function variantCard(a, l) {
  const copy = (text, name) => (text ? btn('copy', name, `data-act="copy-text" data-text="${esc(text)}" title="复制${name}提示词"`, 'quiet mini') : '');
  return `<article id="${l.id}" data-key="${l.id}" class="look variant"><header><div class="look-info"><div class="look-name"><h3>${esc(l.name)}</h3>
        ${l.canEdit ? btn('edit', '编辑', `data-act="edit-variant" data-id="${l.id}" title="改这个变体的名字、标签和提示词"`, 'quiet mini') + btn('plus', '加图', `data-act="fill-look" data-id="${l.id}" title="给「${esc(l.name)}」再加几张图，比如别的角度"`, 'quiet mini') : ''}
        ${lookLocalBtn(a, l)}
        ${l.canEdit ? btn('trash', '删除', `data-act="purge" data-id="${a.id}" data-look="${l.id}" title="从资产库里删除这个变体，所有人都看不到了，不能恢复"`, 'quiet mini danger-text') : ''}</div>
        ${tagList(l.tags)}</div></header>
    <div class="scene-shots">${l.files.mood.map((f, i) => `<figure data-key="${f.hash}" style="--r:${ratioOf(f, 1.5)}"><button type="button" class="shot" data-act="see-image" data-look="${l.id}" data-slot="mood" data-hash="${f.hash}" aria-label="打开${esc(l.name)}的第 ${i + 1} 张图">${pic(f, '')}${i || l.files.mood.length < 2 ? '' : '<b>封面</b>'}</button></figure>`).join('')}</div>
    ${l.prompt || l.promptZh ? `<section class="scene-words" data-key="prompt"><h4>提示词${copy(l.prompt, '英文')}${copy(l.promptZh, '中文')}</h4><p>${esc(l.promptZh || l.prompt)}</p></section>` : ''}</article>`;
}
// samePart 列出同名的场景：试用版分开建的，或者两台电脑同时建的，能并成一个
function samePart(a) {
  const same = sameScenes(a);
  if (!same.length) return '';
  return `<div class="bar scene-more"><h2>同名的场景</h2>${a.canEdit && same.some((x) => x.canEdit) ? btn('layers', '合并', `data-act="merge-scenes" data-id="${a.id}" title="其实是同一个场景，并到这里来"`) : ''}</div>
    <div class="scene-same">${same.map((x) => `<a href="${assetLink(x)}" data-key="${x.id}" title="${esc(x.tags.join('、') || x.name)}">${pic(scenePics(x)[0], x.name)}<small>${esc(x.tags.filter((t) => !a.tags.includes(t)).slice(0, 3).join('、') || `${S.looksOf(x.id).length} 个变体`)}</small></a>`).join('')}</div>`;
}
acts['copy-text'] = async (el) => { try { await navigator.clipboard.writeText(el.dataset.text); toast('已复制提示词'); } catch { toast('复制不了，请手动选中复制', true); } };
acts['edit-variant'] = (el) => variantEdit(el.dataset.id);
// setCover 把一张图换到最前面
const setCover = (l, hash) => saveLook(l, { files: { ...l.files, mood: [...l.files.mood].sort((x, y) => (y.hash === hash) - (x.hash === hash)) } });

// mergeDialog 把同名的场景并进来，图不用重传，并完的那几个删掉
acts['merge-scenes'] = ({ dataset: { id } }) => {
  const others = () => sameScenes(S.byId.get(id)).filter((x) => x.canEdit);
  const looks = S.looksOf(id), open = looks.find((l) => l.id === ui.route.query.get('look')) ?? looks[0];
  let chosen = others().map((x) => x.id), together = true;
  openDialog({
    title: '合并成一个场景',
    cls: 'merge-dialog',
    view(d) {
      const a = S.byId.get(id), list = a ? others() : [];
      if (!list.length || !S.lookById.has(open.id)) return '';
      return `<div class="body"><p>选中的会并进「${esc(a.name)}」，图不用重传，标签合在一起。</p>
        <div class="merge-list">${list.map((x) => `<button type="button" class="card" data-key="${x.id}" data-act="pick" data-id="${x.id}" aria-pressed="${chosen.includes(x.id)}"${attr(d.busy, 'disabled')}><div class="gallery-image">${pic(scenePics(x)[0], '')}${chosen.includes(x.id) ? pickedMark : ''}</div><small>${esc(x.tags.slice(0, 4).join('、') || '没有标签')}</small></button>`).join('')}</div>
        <div class="field"><span>并进来以后</span>${choice('并进来以后', 'together', together ? '1' : '', [['1', `只是角度不同，放进「${esc(open.name)}」`], ['', '光线、布置不同，各算一个变体']])}</div>${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'layers', '合并', 'data-act="merge"', { off: !chosen.length })}</footer>`;
    },
    dirty: () => false,
    acts: {
      pick(el) { chosen = toggle(chosen, el.dataset.id, !chosen.includes(el.dataset.id)); dialogOf(el).paint(); },
      together(el) { together = !!el.dataset.value; dialogOf(el).paint(); },
      async merge(el) { const d = dialogOf(el); if (await d.run(() => post(`/api/library/merge/${id}`, { ids: chosen, look: open.id, together }), '已合并')) d.close(); },
    },
  });
};

// sceneSeer 是编辑时的「识别」和「生成」：看 pick() 给的图，结果交给 fn
function sceneSeer(pick, paint) {
  const s = { busy: '', error: '' };
  return Object.assign(s, {
    view: (d, what, act, icon, text, tip) => btn(s.busy === what ? 'spinner' : icon, s.busy === what ? '等待' : text, `data-act="${act}" title="${S.describe ? tip : esc(cannotSee())}"${attr(s.busy || d.busy || !S.describe, 'disabled')}`, 'quiet mini'),
    async see(what, fn) {
      if (s.busy) return;
      Object.assign(s, { busy: what, error: '' });
      paint();
      try { fn(await describe(what, pick())); } catch (e) { s.error = e.message; }
      s.busy = '';
      paint();
    },
  });
}
const NOT_SEEN = '没认出来，请手动填写';

// sceneEdit 编辑整个场景的资料
function sceneEdit(id) {
  const start = S.byId.get(id);
  const v = { gender: start.gender, style: start.style, pids: projectsOf(start), name: start.name };
  const before = JSON.stringify(v);
  const tags = tagBox(start.tags, () => d.paint());
  const seer = sceneSeer(() => scenePics(S.byId.get(id))[0], () => { if (d.open) d.paint(); });
  const changed = (at = d) => JSON.stringify(v) !== before || tags.changed() || !!$('[data-input=tag]', at.el)?.value.trim(); // 第一次画的时候 d 还没有，由 view 传进来
  const d = openDialog({
    title: `编辑「${start.name}」`,
    cls: 'edit-dialog scene-edit',
    tagBox: tags,
    view(d) {
      if (!S.byId.get(id)) return '';
      const wrong = seer.error || d.error;
      return `<form data-form="save" novalidate><div class="body grid">
        <div class="field full"><span>场景名</span><input name="name" value="${esc(start.name)}" maxlength="${MAX_ASSET_NAME}" autocomplete="off" data-input="name" data-focus></div>
        ${traits(v.gender, v.style, true)}
        <div class="field full" data-key="tags"><span class="with-see">标签${seer.view(d, 'scene', 'see', 'search', '识别', '看封面写出地点和元素，加进标签')}</span>${tags.view(attr(d.busy, 'disabled'))}</div>
        <div class="field full" data-key="projects"><span>所属项目</span>${projectPicker(v.pids, d.busy)}</div>
        ${wrong ? `<p class="field full error" role="alert" data-key="wrong">${esc(wrong)}</p>` : ''}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '', { off: !changed(d) })}</footer></form>`;
    },
    dirty: () => changed(),
    inputs: { ...tags.inputs, name(el) { v.name = el.value; d.paint(); }, project(el) { v.pids = toggle(v.pids, el.value, el.checked); d.paint(); } },
    acts: {
      ...tags.acts,
      trait(el) { v[el.dataset.keyOf] = el.dataset.value; d.paint(); },
      see: () => seer.see('scene', (r) => { const got = seenScene(r), list = partTags(got.tags, got.light).all; if (list.length) tags.add(list.join(',')); else seer.error = NOT_SEEN; }),
    },
    forms: {
      async save() {
        const words = tags.take(d.el);
        if (!v.name.trim()) { d.error = '请填写场景名'; d.paint(); return; }
        if (await d.run(async () => {
          await saveAsset(S.byId.get(id), { name: v.name, gender: v.gender, style: v.style, tags: words });
          await saveProjects(id, v.pids);
        }, '已保存')) d.close();
      },
    },
  });
}

// variantEdit 编辑一个变体：名字、标签，看图生成提示词
function variantEdit(id) {
  const start = S.lookById.get(id);
  const v = { name: start.name, prompt: start.prompt ?? '', promptZh: start.promptZh ?? '' };
  const before = JSON.stringify(v);
  let zh = false;
  const tags = tagBox(start.tags, () => d.paint());
  const seer = sceneSeer(() => S.lookById.get(id).files.mood[0], () => { if (d.open) d.paint(); });
  const changed = (at = d) => JSON.stringify(v) !== before || tags.changed() || !!$('[data-input=tag]', at.el)?.value.trim();
  const d = openDialog({
    title: `编辑变体「${start.name}」`,
    cls: 'edit-dialog scene-edit',
    tagBox: tags,
    view(d) {
      if (!S.lookById.has(id)) return '';
      const wrong = seer.error || d.error;
      return `<form data-form="save" novalidate><div class="body grid">
        <div class="field full"><span>变体名</span><input name="name" value="${esc(start.name)}" maxlength="${MAX_LOOK_NAME}" autocomplete="off" data-input="name" data-focus placeholder="如 白天、夜晚"></div>
        <div class="field full" data-key="tags"><span class="with-see">标签${seer.view(d, 'scene', 'see', 'search', '识别', '看封面写出时间和光线，加进标签')}</span>${tags.view(attr(d.busy, 'disabled'))}</div>
        <div class="field full" data-key="prompt"><span class="with-see">提示词${seer.view(d, 'prompt', 'write', 'dice', '生成', '看封面写一段，会盖掉现在的')}<span class="grow"></span>${choice('提示词的语言', 'lang', zh ? 'zh' : 'en', [['en', '英文'], ['zh', '中文']])}</span>
          <textarea rows="5" data-live data-input="prompt" aria-label="提示词" placeholder="点「生成」，看图写出能重画这个场景的提示词">${esc(v[zh ? 'promptZh' : 'prompt'])}</textarea></div>
        ${wrong ? `<p class="field full error" role="alert" data-key="wrong">${esc(wrong)}</p>` : ''}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '', { off: !changed(d) })}</footer></form>`;
    },
    dirty: () => changed(),
    inputs: { ...tags.inputs, name(el) { v.name = el.value; d.paint(); }, prompt(el) { v[zh ? 'promptZh' : 'prompt'] = el.value; d.paint(); } },
    acts: {
      ...tags.acts,
      lang(el) { zh = el.dataset.value === 'zh'; d.paint(); },
      see: () => seer.see('scene', (r) => { const { light } = seenScene(r); if (light.length) tags.add(light.join(',')); else seer.error = NOT_SEEN; }),
      write: () => seer.see('prompt', (r) => { v.prompt = r.en?.[0] ?? ''; v.promptZh = r.zh?.[0] ?? ''; }),
    },
    forms: {
      async save() {
        const words = tags.take(d.el), oneLine = (t) => t.replace(/\s+/g, ' ').trim();
        if (!v.name.trim()) { d.error = '请填写变体名'; d.paint(); return; }
        if (await d.run(() => saveLook(S.lookById.get(id), { name: v.name, tags: words, prompt: oneLine(v.prompt), promptZh: oneLine(v.promptZh) }), '已保存')) d.close();
      },
    },
  });
}
