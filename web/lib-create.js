'use strict';

// 新建资产、新增造型的窗口。选好的文件先留在网页里，点创建时才上传。

let stagedSeq = 0;

// makeStaged 管选好的文件。主氛围图（mood）和补充的（extraMood）分开放，提交时主图始终排第一
function makeStaged() {
  let items = []; // { key, file, slot, kind, url }
  const st = {
    error: '',
    all: () => items,
    at: (slot) => items.filter((x) => x.slot === slot),
    remove(key) {
      const x = items.find((i) => i.key === key);
      if (x) URL.revokeObjectURL(x.url);
      items = items.filter((i) => i !== x);
      st.error = '';
    },
    // add 放进一个图位，没指定图位时按文件名归位
    add(files, target) {
      const problems = [];
      let addedMood = false;
      for (const file of files) {
        let slot = target ?? guessSlot(file.name);
        if (slot === 'mood' && (addedMood || (!target && st.at('mood').length))) slot = 'extraMood';
        const single = slot !== 'extraMood' && slot !== 'voice';
        if (!slot) problems.push(`无法识别「${file.name}」，请拖到对应图位`);
        else if (file.size > MAX_FILE_MB << 20) problems.push(`「${file.name}」超过 ${MAX_FILE_MB} MB`);
        else if (slot !== 'voice' && file.type && !IMAGE_ACCEPT.split(',').includes(file.type)) problems.push('请选择 JPG、PNG、WebP 或 GIF 图片');
        else if (single && !target && st.at(slot).length) problems.push(`${slotName(slot)}只保留一张，请在对应图位更换`);
        else if (slot === 'voice' && st.at('voice').length >= MAX_VOICES) problems.push(`声线试听最多可添加 ${MAX_VOICES} 段`);
        else {
          if (single) st.at(slot).forEach((x) => st.remove(x.key));
          if (slot === 'mood') addedMood = true;
          items.push({ key: String(++stagedSeq), file, slot, kind: slot === 'voice' ? 'audio' : 'image', url: URL.createObjectURL(file) });
        }
      }
      st.error = problems[0] ?? '';
    },
    clear() { items.forEach((x) => URL.revokeObjectURL(x.url)); items = []; },
  };
  return st;
}

const must = '<i class="must" title="必填">*</i>';
// traits 是性别和画风，都要选
const traits = (gender, style) => [['性别', 'gender', gender, gender === '其他' ? [...GENDERS, '其他'] : GENDERS], ['画风', 'style', style, STYLES]]
  .map(([label, key, value, options]) => `<div class="field"><span>${label}${must}</span><div class="trait-options" role="group" aria-label="${label}">${options
    .map((v) => `<button type="button" aria-pressed="${value === v}" data-act="trait" data-key-of="${key}" data-value="${v}">${v}</button>`).join('')}</div></div>`).join('');

const newAsset = () => createDialog(null);

// createDialog 新建资产，给了 asset（编号）时是给它新增造型
function createDialog(asset) {
  const st = makeStaged();
  const v = { gender: '', style: '', projects: [], headFrom: '', expanded: false };
  const scope = scopeProject();
  if (!asset && (scope?.pid || scope?.old)) v.projects = [pidOf(scope)];
  let step = '';
  let typed = false; // 填过字
  const tags = tagBox([], () => d.paint(), () => { typed = true; });
  const named = asset ? null : nameField({ gender: () => v.gender, paint: () => d.paint() });
  const target = () => S.byId.get(asset);
  const heads = () => (asset ? existingHeads(S.looksOf(asset)) : []);
  const source = () => heads().find((l) => l.id === v.headFrom);
  const kept = (slot) => (slot === 'headFront' || slot === 'headTurn' ? source()?.files[slot][0] : undefined); // 这个图位沿用的图

  const primary = (slot, title) => {
    const chosen = st.at(slot)[0], same = kept(slot);
    if (same) {
      return `<div class="primary-file" data-key="${slot}-same"><div class="file-title">${title}</div>
        <div class="file-target reused">${pic(same, title)}<span class="replace">沿用「${esc(source().name)}」</span></div></div>`;
    }
    return `<div class="primary-file" data-key="${slot}"><div class="file-title">${title}<small>${slot === 'headFront' ? '纯色背景' : '环境背景'}</small></div>
      <div class="file-target">${dropZone('file', { accept: IMAGE_ACCEPT, label: `${chosen ? '更换' : '上传'}${title}`, cls: chosen ? 'filled' : '', multiple: slot === 'mood', arg: slot },
    chosen ? `<img src="${chosen.url}" alt="${esc(chosen.file.name)}"><span class="replace">更换图片</span>`
      : `${ico(slot === 'mood' ? 'image' : 'face', 34)}<span><b>点击上传</b> 或拖入</span>`)}
      ${chosen ? removeBtn(chosen, title, 16) : ''}</div></div>`;
  };
  const removeBtn = (x, title, size) => `<button type="button" class="remove-file" data-act="remove" data-file="${x.key}" aria-label="移除${esc(title)}">${ico('x', size)}</button>`;
  const extra = (slot, title) => {
    const list = st.at(slot), multi = slot === 'extraMood', same = kept(slot);
    if (same) {
      return `<div class="field" data-key="${slot}"><div class="file-title">${title}<small>沿用「${esc(source().name)}」</small></div>
        <div class="extra-files"><div class="file-thumb">${pic(same, title)}</div></div></div>`;
    }
    return `<div class="field${multi ? ' full' : ''}" data-key="${slot}"><div class="file-title">${title}<small>${multi ? (list.length ? `已选 ${list.length} 张` : '可多选') : '单张'}</small></div>
      <div class="extra-files">${list.map((x) => `<div class="file-thumb" data-key="${x.key}" title="${esc(x.file.name)}"><img src="${x.url}" alt="${esc(x.file.name)}" decoding="async">${removeBtn(x, x.file.name, 14)}</div>`).join('')}
      ${multi || !list.length ? dropZone('file', { accept: IMAGE_ACCEPT, multiple: multi, label: `上传${title}`, arg: slot }, `${ico('plus', 20)}${list.length ? '' : '<span>添加图片</span>'}`) : ''}</div></div>`;
  };

  function view(d) {
    if (asset && !target()) return '';
    const label = asset ? '造型名' : '资产名';
    const hs = heads(), from = source();
    const extras = st.all().filter((x) => x.slot !== 'headFront' && x.slot !== 'mood').length;
    const error = st.error || d.error;
    return `<form data-form="create" novalidate><div class="body"><fieldset${attr(d.busy, 'disabled')}>
      <div class="${asset ? '' : 'grid name-row'}">${asset ? field(`${label}${must}`, `<input name="name" data-focus maxlength="${MAX_LOOK_NAME}" autocomplete="off" placeholder="如 红色礼服" data-input="typed">`)
    : `<div class="field"><span>${label}${must}</span><div class="with-dice"><input name="name" data-focus maxlength="${MAX_ASSET_NAME}" autocomplete="off" placeholder="输入资产名" aria-label="资产名" data-input="typed">${diceBtn()}</div></div>`}${asset ? '' : `<div class="field" data-key="projects"><span>所属项目</span>${projectPicker(v.projects)}</div>${named.note()}`}</div>
      ${asset ? '' : `<div class="grid traits">${traits(v.gender, v.style)}</div>`}
      ${hs.length ? `<div class="reuse-head" data-key="heads"><div class="file-title">头部<small>没有变化时可以沿用，不用重新上传</small></div>
        ${choice('头部', 'head', from ? 'same' : 'new', [['new', '上传新的'], ['same', '沿用已有头部']])}
        ${from && hs.length > 1 ? `<div class="head-options" role="group" aria-label="选择沿用哪套造型的头部">${hs.map((l) => `<button type="button" aria-pressed="${l.id === from.id}" title="${esc(l.name)}" data-act="head-from" data-id="${l.id}">
          ${pic(l.files.headFront[0] ?? l.files.headTurn[0], '')}<span>${esc(l.name)}</span></button>`).join('')}</div>` : ''}</div>` : ''}
      <div class="main-files" data-key="main">${primary('headFront', '头部正视图')}${primary('mood', asset ? '氛围图' : '角色氛围图')}</div>
      <p class="image-hint">头部正视图和氛围图有一张就行，最好两张都有。氛围图可多选。</p>
      <div class="tags-row" data-key="tags"><div class="field"><span>标签</span>${tags.view()}</div></div>
      <button type="button" class="expand-form" aria-expanded="${v.expanded}" aria-controls="optional-fields" data-act="expand">${ico(v.expanded ? 'up' : 'down', 16)}${v.expanded ? '收起' : '更多'}<small>${extras && !v.expanded ? `已添加 ${extras} 个文件` : asset ? '三视图、全身图' : '三视图、全身图、造型名、声线'}</small></button>
      <div id="optional-fields"${attr(!v.expanded, 'hidden')}><div class="grid">
        ${extra('extraMood', '其他氛围图')}${extra('bodyTurn', '全身三视图')}${extra('headTurn', '头部三视图')}
        ${extra('bodyFront', '全身正视图')}
        ${asset ? `<div class="field full" data-key="batch">${dropZone('file', { accept: IMAGE_ACCEPT, multiple: true, label: '批量选择图片', cls: 'line batch' }, `${ico('upload', 16)}一次选多张，按文件名自动归位`)}</div>`
    : `<div class="field" data-key="voice"><div class="file-title">声线试听<small>可多选</small></div>
          <div class="extra-files">${dropZone('file', { accept: AUDIO_ACCEPT, multiple: true, label: '上传声线音频', arg: 'voice' }, `${ico('plus', 20)}<span>添加音频</span>`)}</div>
          ${st.at('voice').map((x) => `<p class="clip" data-key="${x.key}"><span>${esc(x.file.name)}</span>${btn('x', '移除', `data-act="remove" data-file="${x.key}"`, 'quiet')}</p>`).join('')}</div>
        <div class="field full" data-key="look">${field('造型名', `<input name="lookName" data-input="typed" value="${FIRST_LOOK}" maxlength="${MAX_LOOK_NAME}" autocomplete="off">`)}</div>`}</div>
      </div></fieldset></div>
      <footer>${error ? `<p class="error" role="alert" data-key="error">${esc(error)}</p>` : ''}
        <small class="destination" role="status">${step ? `<span>${step}</span>` : ''}</small>
        ${cancelBtn(d)}${submitBtn(d, 'check', '创建')}</footer></form>`;
  }

  async function submit(values) {
    const fail = (text) => { st.error = text; d.paint(); };
    const mood = [...st.at('mood'), ...st.at('extraMood')];
    if (!values.name.trim()) return fail(`请填写${asset ? '造型名' : '资产名'}`);
    if (named?.problem()) return fail(`「${values.name.trim()}」已被使用，请换一个名字`);
    if (!asset && !v.gender) return fail('请选择性别');
    if (!asset && !v.style) return fail('请选择画风');
    if (!st.at('headFront').length && !mood.length && !kept('headFront')) return fail(MIN_LOOK_IMAGES);
    st.error = '';
    let created;
    const bySlot = Object.fromEntries(SLOTS.map(({ key }) => [key, key === 'mood' ? mood : kept(key) ? [] : st.at(key)]));
    const items = [...Object.values(bySlot).flat(), ...st.at('voice')];
    const total = items.reduce((n, x) => n + x.file.size, 0);
    const ok = await d.run(async () => {
      step = '上传中…';
      d.paint();
      await stageAll(items, (n) => { step = n < total ? `上传 ${Math.round((100 * n) / total)}%` : '保存中…'; d.paint(); });
      step = '保存中…';
      const files = {};
      for (const [key, list] of Object.entries(bySlot)) files[key] = kept(key) ? [kept(key)] : uniqueFiles(list.map((x) => x.done));
      const look = { name: asset ? values.name : values.lookName ?? '', tags: asset ? tags.take(d.el) : [], files };
      if (asset) created = await post('/api/library/looks', { ...look, asset });
      else {
        created = await post('/api/library/assets', { ...named.body(), gender: v.gender, style: v.style, tags: tags.take(d.el),
          voices: uniqueFiles(st.at('voice').map((x) => x.done)), look, projects: v.projects });
      }
    });
    step = '';
    d.paint();
    if (!ok) return undefined;
    d.close();
    if (asset) {
      toast(`已为「${target()?.name ?? ''}」新增造型`);
      location.hash = assetLink(target(), { look: created.id });
      return undefined;
    }
    toast(`已创建「${S.byId.get(created.id)?.name ?? values.name.trim()}」`);
    const look = S.lookById.get(created.look);
    if (look && !look.files[ui.mode].length) ui.mode = look.files.mood.length ? 'mood' : 'headFront'; // 只传了另一类图时，切过去才看得到
    if (onGallery()) { // 平时是随机顺序，刚建好的换成最新的在前，不然找不到
      const current = ui.filters.project, used = S.byId.get(created.id)?.projects ?? [];
      setFilters({ ...blankFilters, sort: 'new', project: current && (current === 'none' ? !used.length : used.includes(current)) ? current : '' });
    } else render();
    return undefined;
  }

  const d = openDialog({
    title: asset ? '新增造型' : '新建资产',
    cls: `create-dialog ${asset ? 'new-look' : 'new-character'}`,
    view,
    tagBox: tags,
    dirty: () => typed || st.all().length > 0 || !!$('[data-input=tag]', d.el)?.value.trim(),
    forms: { create: submit },
    inputs: {
      ...tags.inputs,
      typed(el) {
        typed = true;
        if (st.error || d.error) st.error = d.error = '';
        if (named && el.name === 'name') named.typed(el.value); else d.paint();
      },
      project(el) { v.projects = toggle(v.projects, el.value, el.checked); d.paint(); },
    },
    acts: {
      ...tags.acts,
      ...nameActs((el) => { typed = true; st.error = d.error = ''; return named; }),
      trait(el) { v[el.dataset.keyOf] = el.dataset.value; st.error = ''; d.paint(); },
      head(el) { v.headFrom = el.dataset.value === 'same' ? heads()[0].id : ''; st.error = ''; d.paint(); },
      'head-from'(el) { v.headFrom = el.dataset.id; d.paint(); },
      remove(el) { st.remove(el.dataset.file); d.paint(); },
      expand(el) {
        v.expanded = !v.expanded;
        d.paint();
        if (v.expanded && (innerWidth <= 540 || innerHeight < 680)) el.scrollIntoView({ block: 'start' });
      },
    },
    drops: {
      file(files, slot) {
        d.error = '';
        st.add(files, slot || undefined);
        if (slot === 'mood' && files.length > 1) v.expanded = true;
        d.paint();
      },
    },
    closed() {
      st.clear();
      if (ui.route.parts[0] === 'new') location.replace('#/');
    },
  });
}
