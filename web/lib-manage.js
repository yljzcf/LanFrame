'use strict';

// 清理、彻底清理、清理本机的、分配创建人和项目。

const nameList = (list) => list.map(esc).join('、');
// usage 列出一项资产哪些项目在用、谁还存着
function usage(a) {
  const projects = S.projects.filter((p) => a.projects.includes(p.ref)).map((p) => p.name);
  const people = a.holders.map((h) => who(h.id, h.name));
  return `<dl class="usage"><div><dt>在用的项目</dt><dd>${projects.length ? nameList(projects) : '没有'}</dd></div>
    <div><dt>存着的人</dt><dd>${people.length ? nameList(people) : '没有'}</dd></div></dl>`;
}

// lastCopy：没有别人存着。管理员这时清理，资产马上就没了（见 state.go 的 Gone）；创建人清理时还要等管理员的电脑
const lastCopy = (a) => !a.holders.some((h) => h.id !== S.me.id);
// leaveGone 在正看着的资产消失以后回到首页
function leaveGone(id) {
  if (!S.byId.has(id) && ui.route.parts[0] === 'c' && ui.route.parts[1] === id) location.hash = '#/';
}

// cleanDialog 是创建人和管理员的清理，只做标记。lookId 是从哪套造型点进来的，可以改成清理整项资产
function cleanDialog(id, lookId = '') {
  const canWhole = S.byId.get(id).canEdit && !S.byId.get(id).cleaned;
  let whole = !lookId || (canWhole && S.looksOf(id).length === 1);
  openDialog({
    title: '清理',
    view(d) {
      const a = S.byId.get(id), l = S.lookById.get(lookId);
      if (!a || (lookId && !l)) return '';
      const word = cleanedWord(S.me.admin && a.owner !== S.me.id);
      const local = !['saved', 'old'].includes(a.local) ? ''
        : !a.safe && !S.me.admin ? `你电脑上的那份会等管理员的电脑收全以后，再移到${S.trash}。` : `你电脑上的那份会移到${S.trash}。`;
      return `<form data-form="clean"><div class="body request-body">
        ${lookId && canWhole ? field('范围', `<select data-live data-input="scope"${attr(d.busy, 'disabled')}><option value="look"${attr(!whole, 'selected')}>只清理这套造型 · ${esc(l.name)}</option><option value="asset"${attr(whole, 'selected')}>整项资产 · ${esc(a.name)}</option></select>`)
    : `<p><b>${esc(whole ? a.name : `${a.name} · ${l.name}`)}</b></p>`}
        ${whole && S.me.admin && lastCopy(a) ? `<p class="error">没有别人存着这项资产，清理以后会马上从所有人的资产库里消失。</p><p class="dim">${local}</p>`
    : whole ? `<p>资产不会马上消失：它会带上「${word}」标记，正在用它的项目不受影响。${local}</p><p class="dim">存着的人都清理以后，它才从资产库里消失。</p>`
    : '<p>这套造型会带上标记，图片都保留，正在用它的项目不受影响。</p><p class="dim">要让它消失，请管理员彻底清理。</p>'}
        ${usage(a)}
        ${field('原因（选填）', `<textarea name="reason" maxlength="300" rows="3"${attr(d.busy, 'disabled')}></textarea>`)}
        ${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'trash', '清理', '', { danger: true })}</footer></form>`;
    },
    inputs: { scope(el) { whole = el.value === 'asset'; dialogOf(el).paint(); } },
    forms: {
      async clean({ reason }, form) {
        const d = dialogOf(form);
        if (!await d.run(() => post(`/api/library/clean/${whole ? id : lookId}`, { on: true, reason }))) return;
        d.close();
        toast(S.byId.has(id) ? '已清理，带上了标记' : '已清理，资产已经从资产库里消失');
        leaveGone(id);
      },
    },
  });
}

// purgeDialog 是管理员的彻底清理。最后一套造型不能单独清理，引导去清理整项资产
function purgeDialog(id, lookId = '') {
  const a = S.byId.get(id), l = S.lookById.get(lookId);
  if (l && S.looksOf(id).length === 1) {
    openDialog({
      title: '这是最后一套造型',
      view: (d) => `<div class="body request-body"><p>「${esc(a.name)}」只剩「${esc(l.name)}」这一套造型，不能单独彻底清理。</p><p class="dim">不要的话，点「继续」，彻底清理整项资产。</p></div>
        <footer>${cancelBtn(d)}${btn('right', '继续', 'data-act="whole" title="彻底清理整项资产，下一步还会再确认"', 'danger')}</footer>`,
      acts: { whole(el) { dialogOf(el).close(); purgeDialog(id); } },
    });
    return;
  }
  let sure = false;
  openDialog({
    title: l ? `彻底清理造型「${l.name}」？` : `彻底清理「${a.name}」？`,
    view(d) {
      const now = S.byId.get(id);
      if (!now || (lookId && !S.lookById.get(lookId))) return '';
      return `<div class="body request-body"><p>${l ? '这套造型' : '这项资产'}会马上从所有人的资产库里消失，正在用它的项目里也看不到了。别人已经下载的文件不会删。</p>
        ${usage(now)}
        <label class="mine-only"><input type="checkbox" data-live data-input="sure"${attr(sure, 'checked')}${attr(d.busy, 'disabled')}>我知道这样做不能恢复</label>${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${okBtn(d, 'trash', '删除', 'data-act="purge" title="从所有人的资产库里彻底清理，不能恢复"', { off: !sure, danger: true })}</footer>`;
    },
    dirty: () => false,
    inputs: { sure(el) { sure = el.checked; dialogOf(el).paint(); } },
    acts: {
      async purge(el) {
        const d = dialogOf(el);
        if (!await d.run(() => post(`/api/library/purge/${lookId || id}`), '已彻底清理')) return;
        d.close();
        leaveGone(id);
      },
    },
  });
}

// dropLocal 只清理这台电脑上存着的
function dropLocal(id) {
  const a = S.byId.get(id);
  const alone = a.cleaned && lastCopy(a);
  confirmDo({
    title: `清理本机的「${a.name}」？`, icon: 'trash', action: '清理', danger: true, ok: a.mine && !a.safe ? '等管理员的电脑收全后清理' : '已清理本机资产',
    body: `<p>只清理这台电脑上存着的：文件夹会移到${S.trash}，你自己放进去的其他文件不会动。${a.mine && !a.safe ? '管理员的电脑还没收全原图，会等收全以后再移。' : ''}</p>
      <p class="${alone ? 'error' : 'dim'}">${alone ? `没有别人存着了，清理以后，这项资产${S.me.admin ? '会' : '可能会'}从所有人的资产库里消失。` : '资产还在资产库里，需要时可以再下载。'}</p>`,
    run: () => post(`/api/library/keep/${id}`, { on: false }),
    then: () => leaveGone(id),
  });
}
const keepLocal = (id, on, ok) => act(`keep-${id}`, () => post(`/api/library/keep/${id}`, { on }), ok);

Object.assign(acts, {
  clean: ({ dataset: d }) => cleanDialog(d.id, d.look),
  'clean-undo': ({ dataset: d }) => act(`clean-${d.id}`, () => post(`/api/library/clean/${d.id}`, { on: false }), '已恢复，去掉了标记'),
  purge: ({ dataset: d }) => purgeDialog(d.id, d.look),
  'drop-local': ({ dataset: d }) => dropLocal(d.id),
  download: ({ dataset: d }) => keepLocal(d.id, true),
  'download-stop': ({ dataset: d }) => keepLocal(d.id, false, '已取消'),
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
