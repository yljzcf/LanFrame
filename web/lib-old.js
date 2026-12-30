'use strict';

// 批量管理里的旧项目（管理员）：没在审片里建过、或者早就做完的项目，只有名字，给资产归类用。不出现在「当前项目」里。

function oldPage() {
  const count = (p) => S.assets.filter((a) => a.projects.includes(p.ref)).length;
  const list = oldProjects();
  return `<main class="page" data-key="old">${batchHead('')}
    <form class="row old-new" data-form="old-new"><input name="name" maxlength="40" placeholder="旧项目的名字" aria-label="旧项目的名字" autocomplete="off">${btn('plus', '新建', 'title="新建一个旧项目"', 'primary').replace('type="button"', 'type="submit"')}</form>
    ${list.length ? `<ul class="rows">${list.map((p) => `<li class="member" data-key="${p.ref}"><div class="row"><b class="grow"><a class="project-name" href="${projectLink(p)}">${esc(p.name)}</a></b>
      <span class="dim">${count(p)} 项资产</span>${btn('edit', '改名', `data-act="old-name" data-ref="${p.ref}" title="改「${esc(p.name)}」的名字"`)}${btn('trash', '删除', `data-act="old-drop" data-ref="${p.ref}" title="删掉这个旧项目，里面的资产都还在"`)}</div></li>`).join('')}</ul>`
    : '<div class="empty"><p>还没有旧项目</p></div>'}</main>`;
}
forms['old-new'] = async ({ name }, form) => {
  if (!name.trim()) { toast('请填写项目名', true); return; }
  if (await act('old-new', () => post('/api/library/old', { name }), `已新建「${name.trim()}」`)) form.reset();
};
acts['old-name'] = ({ dataset: { ref } }) => {
  const p = S.projects.find((x) => x.ref === ref);
  openDialog({
    title: '旧项目改名',
    view: (d) => `<form data-form="save"><div class="body request-body">${field('项目名', `<input name="name" data-focus value="${esc(p.name)}" maxlength="40" autocomplete="off">`)}${errorLine(d)}</div>
      <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '')}</footer></form>`,
    forms: { async save({ name }, form) { const d = dialogOf(form); if (await d.run(() => post(`/api/library/old/${ref}`, { name }), '已改名')) d.close(); } },
  });
};
acts['old-drop'] = ({ dataset: { ref } }) => {
  const p = S.projects.find((x) => x.ref === ref);
  const n = S.assets.filter((a) => a.projects.includes(ref)).length;
  confirmDo({ title: `删除旧项目「${p.name}」？`, icon: 'trash', action: '删除', danger: true, ok: '已删除旧项目',
    body: `<p>${n ? `${n} 项资产都还在，只是不再属于这个项目。` : '里面没有资产。'}</p>`, run: () => post(`/api/library/old/${ref}`, { gone: true }) });
};
