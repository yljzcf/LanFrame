'use strict';

// 项目管理。项目就是内部审片里的项目，在审片里新建、加入，这里只管选用哪些资产。
// S.projects 里有 pid 的是自己参加的；没有的是别人的，只知道名称，不能改。

const myProjects = () => S.projects.filter((p) => p.pid);
const otherProjects = () => S.projects.filter((p) => !p.pid && p.active); // 没人在做的不列，在资产仓库的筛选里能找到
// 旧项目只有名字，由管理员在批量管理里建，见 lib-old.js
const oldProjects = () => S.projects.filter((p) => p.old);
// 选项目时用的编号：自己参加的用 pid，别人的和旧项目用标记
const pidOf = (p) => p.pid || p.ref;
// projectGroups 是能选的项目，分成几组
const projectGroups = (old = true) => [['当前项目', myProjects()], ['旧项目', old ? oldProjects() : []]].filter(([, list]) => list.length);
const projectLink = (p) => (S.readonly || p.old ? `#/?project=${p.ref}` : `#/projects/${p.ref}`);
// refOf 认地址里的项目：审片那边只知道自己这台电脑上的编号（pid）
const refOf = (key = '') => S.projects.find((p) => p.pid && p.pid === key)?.ref ?? key;
const toggle = (list, value, on) => (on ? [...new Set([...list, value])] : list.filter((x) => x !== value));
const pickBtn = (p) => `<button type="button" class="btn" data-act="pick-assets" data-ref="${p.ref}" title="给「${esc(p.name)}」选用资产，也能移出">选用资产</button>`;

// projectNav 是「当前项目」页左侧的项目列表
const projectNav = (current) => `<section class="project-nav" aria-label="我的项目"><h2>我的项目</h2>
  ${myProjects().length ? `<nav>${myProjects().map((p) => `<a href="#/projects/${p.ref}" title="${esc(p.name)}"${p.ref === current ? ' aria-current="page"' : ''}><span>${esc(p.name)}</span></a>`).join('')}</nav>` : '<p>暂无关联项目</p>'}</section>`;

function projectsPage() {
  const mine = myProjects(), others = S.me.admin ? otherProjects() : [];
  const row = (p) => `<li class="member" data-key="${p.ref}">
    <div class="row"><b class="grow"><a class="project-name" href="#/projects/${p.ref}">${esc(p.name)}</a></b><a class="count" href="#/projects/${p.ref}">${S.assets.filter((a) => a.projects.includes(p.ref)).length} 项资产</a>${p.pid ? pickBtn(p) : ''}</div>
    ${p.pid ? `<p class="device dim">成员：${nameList([...new Set(p.people)])}</p>` : ''}</li>`;
  return `<main class="page"><h1>当前项目</h1><p class="dim">和内部审片里正在进行的项目一致。</p>
    <section class="invite"><div class="row"><span class="grow">新建、加入项目，改项目名，都在内部审片里做，做好后这里会自动出现。</span><a class="btn" href="/review" title="去内部审片新建或加入项目">${ico('open', 15)}<span>前往</span></a></div></section>
    ${mine.length ? `<ul class="rows">${mine.map(row).join('')}</ul>` : '<div class="empty"><p>暂无关联项目</p></div>'}
    ${others.length ? `<details class="other-projects"><summary>其他项目（${others.length}），仅管理员可见，只能看</summary><ul class="rows">${others.map(row).join('')}</ul></details>` : ''}</main>`;
}

// projectPage 是一个项目的资产：每项一张卡，有代表图、名称和造型数
function projectPage(p) {
  if (!p) return `<main class="page"><div class="empty"><h1>找不到这个项目</h1><p>可能已经退出了，或者它还没有选用资产。</p><a class="btn" href="#/projects" title="返回当前项目">${ico('undo', 15)}返回</a></div></main>`;
  const list = S.assets.filter((a) => a.projects.includes(p.ref));
  const part = (scene, name) => { // 角色和场景分成两块（用户定的）
    const some = list.filter((a) => !!a.scene === scene);
    return `<section class="project-part" data-key="${scene ? 'scene' : 'role'}"><div class="bar"><h2>${name} <small class="dim">${some.length}</small></h2>${p.pid ? newAssetBtn(scene) : ''}</div>
      ${some.length ? `<ul class="cards">${some.map(assetCard).join('')}</ul>` : `<p class="dim">还没有${name}</p>`}</section>`;
  };
  return `<main class="library"><header class="library-header">
      <div class="library-title"><h1 title="${esc(p.name)}">${esc(p.name)}</h1><span aria-live="polite">${list.length} 项资产</span></div>
      ${p.pid ? `<div class="library-actions">${pickBtn(p)}</div>` : ''}</header>
    ${p.pid ? '' : '<p class="dim">你没有参加这个项目，只能看。</p>'}${part(false, '角色')}${part(true, '场景')}</main>`;
}
function assetCard(a) {
  const looks = S.looksOf(a.id), photo = photoOf(looks);
  return `<li data-key="${a.id}"><a class="card info" href="${assetLink(a)}">
    <div class="gallery-image ${photo?.slot ?? ''}">${photo ? pic(photo.file, a.name, true) : '<span class="no-pic">还没有图片</span>'}</div>
    <div class="card-info"><b title="${esc(a.name)}">${esc(a.name)}</b><small>${looks.length} ${wordsOf(a).unit}</small></div></a></li>`;
}

// checkList 是一组组的勾选框，只有一组时不写组名。value 是选中的编号
const checkList = (groups, value, off = '') => groups.map(([name, list]) => `${groups.length > 1 ? `<small class="group" data-key="g-${name}">${name}</small>` : ''}${list
  .map((p) => `<label data-key="${pidOf(p)}"><input type="checkbox" data-live data-input="project" value="${pidOf(p)}"${attr(value.includes(pidOf(p)), 'checked')}${off}>${esc(p.name)}</label>`).join('')}`).join('');

// projectSelect 是摊开勾选的一栏，专门调整项目的窗口用。old 是能不能选旧项目
function projectSelect(value, old = true) {
  const groups = projectGroups(old);
  if (!groups.length) return '';
  return `<div class="field full" data-key="projects"><span>所属项目 <small>可多选</small></span><div class="project-options" role="group" aria-label="所属项目">${checkList(groups, value)}</div></div>`;
}
// projectPicker 是下拉的一栏，点开勾选，能选几个。新建、编辑资产和批量上传时用
function projectPicker(value, off = false) {
  const groups = projectGroups(), chosen = groups.flatMap(([, list]) => list).filter((p) => value.includes(pidOf(p)));
  return !groups.length ? '<span class="multi-none">暂无项目</span>' : `<details class="multi${off ? ' off' : ''}"><summary aria-label="所属项目"><span>${chosen.length ? nameList(chosen.map((p) => p.name)) : '选填'}</span>${ico('down', 15)}</summary>
    <div class="multi-list" role="group" aria-label="所属项目">${checkList(groups, value, attr(off, 'disabled'))}</div></details>`;
}
document.addEventListener('pointerdown', (e) => { // 点别处就收起
  for (const el of document.querySelectorAll('.multi[open]')) if (!el.contains(e.target)) el.open = false;
});
const projectsOf = (a) => projectGroups().flatMap(([, list]) => list).filter((p) => a.projects.includes(p.ref)).map(pidOf);
// saveProjects 把一项资产改成用在 pids 这几个项目里，别人的项目不动
async function saveProjects(id, pids) {
  const now = projectsOf(S.byId.get(id));
  for (const project of minus(pids, now)) await post('/api/library/picks', { project, add: [id], remove: [] });
  for (const project of minus(now, pids)) await post('/api/library/picks', { project, add: [], remove: [id] });
}

// projectsDialog 从资产这边选用在哪些项目
function projectsDialog(id) {
  const before = projectsOf(S.byId.get(id));
  let pids = before;
  openDialog({
    title: () => `为「${S.byId.get(id).name}」选择项目`,
    view(d) {
      const a = S.byId.get(id);
      if (!a) return '';
      const others = otherProjects().filter((p) => a.projects.includes(p.ref));
      return `<div class="body grid">${projectSelect(pids, a.canEdit)}
        <p class="field full dim">取消勾选只会移出对应项目，资产始终保留在公共库。${others.length ? `还用在你没参加的项目里：${nameList(others.map((p) => p.name))}。` : ''}</p>
        ${d.error ? `<div class="field full">${errorLine(d)}</div>` : ''}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'save', '保存', 'data-act="save"')}</footer>`;
    },
    dirty: () => minus(pids, before).length + minus(before, pids).length > 0,
    inputs: { project(el) { pids = toggle(pids, el.value, el.checked); dialogOf(el).paint(); } },
    acts: { async save(el) { const d = dialogOf(el); if (await d.run(() => saveProjects(id, pids), '已更新所属项目')) d.close(); } },
  });
}

// pickAssets 看脸挑选：每项资产一张图，优先头部正视图。点选只是标记，按「保存」才一次生效
function pickAssets(ref) {
  const marks = new Map();
  let q = '', scene = false;
  const project = () => S.projects.find((p) => p.ref === ref);
  const state = () => {
    const used = (a) => a.projects.includes(ref);
    const picked = (a) => marks.get(a.id) ?? used(a);
    const all = [...S.assets].sort((x, y) => y.created - x.created);
    // 对照最新数据算差异，挑选期间别人改过也不会重复提交
    return { all, picked, add: all.filter((a) => picked(a) && !used(a)).map((a) => a.id), remove: all.filter((a) => !picked(a) && used(a)).map((a) => a.id) };
  };
  openDialog({
    title: () => `为「${project().name}」选用资产`,
    cls: 'pick-dialog',
    view(d) {
      if (!project()?.pid) return '';
      const { all, picked, add, remove } = state();
      const words = q.toLowerCase().split(/\s+/).filter(Boolean);
      const shown = all.filter((a) => {
        if (!!a.scene !== scene) return false;
        const text = [a.name, a.ownerName, ...a.tags, ...S.looksOf(a.id).flatMap((l) => [l.name, ...l.tags])].join(' ').toLowerCase();
        return words.every((w) => text.includes(w));
      });
      const card = (a) => {
        const looks = S.looksOf(a.id), photo = photoOf(looks), on = picked(a);
        // 没有图可看时才写名字，否则认不出是谁
        return `<li data-key="${a.id}"><button type="button" class="card" data-act="mark" data-id="${a.id}" aria-pressed="${on}" aria-label="${esc(a.name)}"${attr(d.busy, 'disabled')}>
          ${photo && !broken.has(photo.file.thumb) ? `<div class="gallery-image ${photo.slot}">${pic(photo.file, '', true)}` : `<div class="gallery-image no-photo"><span>${esc(a.name)}</span>`}${on ? pickedMark : photo ? scoreMark(looks.find((l) => l.files[photo.slot].includes(photo.file)), photo.slot, photo.file) : ''}</div></button></li>`;
      };
      const changes = [add.length && `新选 ${add.length}`, remove.length && `移出 ${remove.length}`].filter(Boolean).join('，');
      return `<div class="pick-search">${kindSwitch('pick-kind', scene)}<input type="search" data-focus aria-label="搜索公共资产" placeholder="搜索资产名、造型、标签或上传人" autocomplete="off" data-input="find"></div>
        <div class="body">${shown.length ? `<ul class="cards">${shown.map(card).join('')}</ul>` : `<p class="dim">没有找到${scene ? '场景' : '角色'}</p>`}</div>
        <footer>${errorLine(d)}<span class="grow dim" aria-live="polite">已选 ${all.filter(picked).length} 项${changes && `（${changes}）`}</span>
          ${cancelBtn(d)}${okBtn(d, 'save', '保存', 'data-act="save"', { off: !changes })}</footer>`;
    },
    painted: watchCards,
    dirty() { const { add, remove } = state(); return add.length + remove.length > 0; },
    inputs: { find(el) { q = el.value; dialogOf(el).paint(); } },
    acts: {
      'pick-kind'(el) { scene = !!el.dataset.value; dialogOf(el).paint(); $('.body', dialogOf(el).el).scrollTop = 0; },
      mark(el) {
        const a = S.byId.get(el.dataset.id), d = dialogOf(el);
        marks.set(a.id, !state().picked(a));
        d.error = '';
        d.paint();
      },
      async save(el) {
        const d = dialogOf(el), { name, pid } = project(), { add, remove } = state();
        if (await d.run(() => post('/api/library/picks', { project: pid, add, remove }), `已更新「${name}」的资产`)) d.close();
      },
    },
  });
}
acts['pick-assets'] = (el) => pickAssets(el.dataset.ref);
acts['asset-projects'] = (el) => projectsDialog(el.dataset.id);
