'use strict';

// 删除、清理本机的、分配创建人和项目。
// 「删除」是从资产库里删除，创建人和管理员能做，所有人都看不到了；「清理」只清理自己电脑上存着的。界面上不能混着说

const nameList = (list) => list.map(esc).join('、');
// usage 列出一项资产哪些项目在用、谁还存着
function usage(a) {
  const projects = S.projects.filter((p) => a.projects.includes(p.ref)).map((p) => p.name);
  const people = a.holders.map((h) => who(h.id, h.name));
  return `<dl class="usage"><div><dt>在用的项目</dt><dd>${projects.length ? nameList(projects) : '没有'}</dd></div>
    <div><dt>存着的人</dt><dd>${people.length ? nameList(people) : '没有'}</dd></div></dl>`;
}

// leaveGone 在正看着的资产消失以后回到首页
function leaveGone(id) {
  if (!S.byId.has(id) && ui.route.parts[0] === 'c' && ui.route.parts[1] === id) location.hash = '#/';
}

// purgeDialog 从资产库里删除。最后一套造型不能单独删，引导去删整项资产
function purgeDialog(id, lookId = '') {
  const a = S.byId.get(id), l = S.lookById.get(lookId), w = wordsOf(a), whole = a.scene ? '整个场景' : '整项资产';
  if (l && S.looksOf(id).length === 1) {
    const can = a.canEdit && (S.me.admin || !a.projects.length);
    openDialog({
      title: `这是最后一${w.unit}`,
      view: (d) => `<div class="body request-body"><p>「${esc(a.name)}」只剩「${esc(l.name)}」这一${w.unit}，不能单独删除。</p><p class="dim">${can ? `不要的话，点「继续」，删除${whole}。` : a.canEdit ? '有项目正在用这项资产，请先从项目里移出，或者请管理员删除。' : `不要的话，请创建人或者管理员删除${whole}。`}</p></div>
        <footer>${can ? cancelBtn(d) + btn('right', '继续', 'data-act="whole" title="下一步还会再确认"', 'danger') : btn('check', '好的', 'data-act="close"', 'primary')}</footer>`,
      acts: { whole(el) { dialogOf(el).close(); purgeDialog(id); } },
    });
    return;
  }
  let sure = false;
  openDialog({
    title: l ? `删除${w.part}「${l.name}」？` : `删除「${a.name}」？`,
    view(d) {
      const now = S.byId.get(id);
      if (!now || (lookId && !S.lookById.get(lookId))) return '';
      return `<div class="body request-body"><p>${l ? w.one : a.scene ? '这个场景' : '这项资产'}会从资产库里删除，所有人都看不到了，不能恢复。</p>
        <p class="dim">你电脑上的那份会移到${S.trash}。下载过的人会收到提醒，自己决定要不要清理本机的。</p>
        ${usage(now)}
        <label class="mine-only"><input type="checkbox" data-live data-input="sure"${attr(sure, 'checked')}${attr(d.busy, 'disabled')}>我知道这样做不能恢复</label>${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'trash', '删除', 'data-act="purge" title="从资产库里删除，不能恢复"', { off: !sure, danger: true })}</footer>`;
    },
    dirty: () => false,
    inputs: { sure(el) { sure = el.checked; dialogOf(el).paint(); } },
    acts: {
      async purge(el) {
        const d = dialogOf(el);
        if (!await d.run(() => post(`/api/library/purge/${lookId || id}`), '已从资产库里删除')) return;
        d.close();
        leaveGone(id);
      },
    },
  });
}

const keepLocal = (id, body, ok) => act(`keep-${id}`, () => post(`/api/library/keep/${id}`, body), ok);
// dropLocal 清理这台电脑上存着的一项资产、或者一套造型。能重新下载，文件也在废纸篓里，不用再问一遍
function dropLocal(id) {
  const a = S.byId.get(S.lookById.get(id)?.asset ?? id);
  return keepLocal(id, { on: false }, a.mine && !a.safe ? '等管理员的电脑收全以后清理' : `已清理本机的，移到了${S.trash}`);
}

Object.assign(acts, {
  purge: ({ dataset: d }) => purgeDialog(d.id, d.look),
  'drop-local': ({ dataset: d }) => dropLocal(d.id),
  download: ({ dataset: d }) => keepLocal(d.id, { on: true }),
  'download-stop': ({ dataset: d }) => keepLocal(d.id, { stop: true }, '已取消'),
  gone: ({ dataset: d }) => act(`gone-${d.id}`, () => post(`/api/library/gone/${d.id}`, { on: !!d.clean }), d.clean ? `已清理，移到了${S.trash}` : '留在本机了，以后由你自己管'),
  'open-local': ({ dataset: d }) => act(`open-${d.id}`, () => post(`/api/library/open/${d.id}`)),
  owner: ({ dataset: d }) => assignOwner([d.id]),
});

// ---------- 选人 ----------

// pickPerson 从见过的人里选一个，能按用户名和设备码搜索。done 返回 false 时窗口留着
function pickPerson({ title, note = '', action, current = '', done }) {
  let q = '', chosen = current;
  openDialog({
    title,
    cls: 'people-dialog',
    view(d) {
      const word = q.trim().toLowerCase();
      const list = S.people.filter((p) => !word || `${p.name} ${p.code}`.toLowerCase().includes(word));
      return `<div class="body request-body">${note && `<p class="dim">${note}</p>`}
        <input type="search" data-focus placeholder="搜索用户名或设备码" aria-label="搜索用户名或设备码" autocomplete="off" data-input="find">
        <div class="people-list" role="radiogroup" aria-label="选择人">${list.map((p) => `<button type="button" role="radio" data-key="${esc(p.id)}" aria-checked="${chosen === p.id}" data-act="person" data-id="${esc(p.id)}"${attr(d.busy, 'disabled')}>
          <i class="dot${p.online ? ' on' : ''}"></i><span class="grow">${esc(p.name)}${p.id === S.me.id ? '（我）' : ''}</span><small>${p.online ? '在线' : '不在线'}</small><code title="设备码">${esc(p.code)}</code></button>`).join('') || '<p class="dim">没有找到</p>'}</div>
        ${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'check', action, 'data-act="done"', { off: !chosen || chosen === current })}</footer>`;
    },
    inputs: { find(el) { q = el.value; dialogOf(el).paint(); } },
    acts: {
      person(el) { chosen = el.dataset.id; dialogOf(el).paint(); },
      async done(el) {
        const d = dialogOf(el);
        if (await done(chosen, d) !== false) d.close();
      },
    },
  });
}

// assignOwner 是管理员分配创建人
function assignOwner(ids, then) {
  const list = ids.map((id) => S.byId.get(id)).filter(Boolean);
  if (!list.length) return;
  const one = list.length === 1 ? list[0] : null;
  pickPerson({
    title: one ? `「${one.name}」的创建人` : `给 ${list.length} 项资产分配创建人`,
    note: `${one ? `现在是${esc(who(one.owner, one.ownerName))}。` : ''}前一个创建人上传的造型一起换过去，新创建人的电脑会自动存一份。`,
    action: '分配',
    current: one?.owner,
    async done(owner, d) {
      if (!await d.run(() => post('/api/library/owner', { ids: list.map((a) => a.id), owner }), '已分配创建人')) return false;
      then?.();
      return true;
    },
  });
}

// assignProjects 是管理员把几项资产加到项目里，自己没参加的当前项目也能选
function assignProjects(ids, then) {
  const list = ids.map((id) => S.byId.get(id)).filter(Boolean);
  if (!list.length) return;
  let chosen = [];
  openDialog({
    title: `给 ${list.length} 项资产分配项目`,
    view(d) {
      const groups = [['当前项目', [...myProjects(), ...otherProjects()]], ['旧项目', oldProjects()]].filter(([, x]) => x.length);
      return `<div class="body request-body">${groups.length ? `<div class="project-options" role="group" aria-label="项目">${checkList(groups, chosen, attr(d.busy, 'disabled'))}</div>` : '<p class="dim">暂无项目</p>'}
        ${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'check', '分配', 'data-act="done"', { off: !chosen.length })}</footer>`;
    },
    dirty: () => chosen.length > 0,
    inputs: { project(el) { chosen = toggle(chosen, el.value, el.checked); dialogOf(el).paint(); } },
    acts: {
      async done(el) {
        const d = dialogOf(el);
        if (!await d.run(async () => {
          for (const project of chosen) await post('/api/library/picks', { project, add: ids, remove: [] });
        }, '已分配项目')) return;
        d.close();
        then?.();
      },
    },
  });
}
