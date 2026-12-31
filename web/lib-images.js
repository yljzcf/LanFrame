'use strict';

// 详情页里一套造型的各个图位，和点开以后看大图、换图、加图、删图的窗口。点图片就打开窗口，没有权限改的人看不到修改的按钮。

const ratioOf = (f, or) => (f?.w && f.h ? Math.round((1000 * f.w) / f.h) / 1000 : or);
// lookImages 只列有图的图位，空着的不显示（用户定的），要加的点「补图」
function lookImages(a, look, selected) {
  const earlier = S.looksOf(a.id).filter((l) => l.created < look.created);
  return `<div class="strip pictures">${SLOTS.filter(({ key }) => look.files[key].length).map(({ key, name, wide }) => {
    const list = look.files[key];
    const f = list.find((x) => x.hash === selected) ?? list[0];
    const from = earlier.find((l) => l.files[key].some((x) => x.hash === f.hash));
    // 每格的宽按图片的比例分，一行就一样高，不留边
    return `<figure style="--r:${ratioOf(f, wide ? 1.5 : 0.75)}"><button type="button" class="shot" data-act="see-image" data-look="${look.id}" data-slot="${key}" data-hash="${f.hash}" title="${name}" aria-label="打开${esc(look.name)}的${name}">
      ${pic(f, name)}${list.length > 1 ? `<b>${list.length} 张</b>` : from ? `<b title="沿用自「${esc(from.name)}」">沿用</b>` : ''}</button></figure>`;
  }).join('')}</div>`;
}

const emptySlots = (l) => OPEN_SLOTS.filter(({ key }) => !l.files[key].length);
// fillDialog 给空着的图位补图：每种一格，点了选文件，也可以拖上去；拖到窗口别处的，只空一格时就算那一格的。补完一种留着，接着补别的
function fillDialog(id, only) {
  let sending = '';
  const scene = !!S.byId.get(S.lookById.get(id).asset).scene; // 场景不分图位，加多少张都行
  const slots = () => { const l = S.lookById.get(id); return !l ? [] : scene ? [{ key: 'mood', name: '图片' }] : emptySlots(l).filter((s) => !only || s.key === only); };
  const put = async (files, key) => {
    const to = await askFit(files, key, emptySlots(S.lookById.get(id)).map((s) => s.key));
    if (to && d.open && await putImages(d, id, to, files, '', (text) => { sending = text && `${to} ${text}`; }) && scene) d.close();
  };
  const d = openDialog({
    title: () => (slots().length === 1 ? `添加${slots()[0].name}` : '补哪种图？'),
    cls: 'fill-dialog',
    view(d) {
      const list = slots();
      if (!list.length) return '';
      return `<div class="body"><div class="fill-slots" style="--n:${list.length === 1 ? 1 : list.length === 3 ? 3 : 2}">${list.map(({ key, name }) => dropZone('put', { accept: IMAGE_ACCEPT, multiple: key === 'mood', label: `添加${name}`, disabled: d.busy, arg: key },
    `${ico(slotIcon(key), 22)}<b>${name}</b><span>${sending.startsWith(`${key} `) ? sending.slice(key.length + 1) : '点击或拖入'}</span>`)).join('')}</div></div>
        ${errorLine(d)}`;
    },
    painted(d) { if (slots().length === 1) Object.assign(d.el.dataset, { drop: 'put', arg: slots()[0].key }); else delete d.el.dataset.drop; },
    drops: { put },
  });
}
acts['fill-look'] = (el) => fillDialog(el.dataset.id);
acts['see-image'] = ({ dataset: d }) => imageDialog(d.look, d.hash);

// saveLook 把一套造型整个提交一遍，改了哪些在 change 里
const saveLook = (l, change) => post(`/api/library/looks/${l.id}`, { asset: l.asset, name: l.name, tags: l.tags, prompt: l.prompt, promptZh: l.promptZh, files: l.files, updated: l.updated, ...change });

// putImages 先把图都传上去，再一次改好这套造型，成功时返回最后一张的哈希。at 是图位，replace 是要换掉的那张，tell 收到进度
async function putImages(d, id, at, files, replace, tell) {
  const say = (text) => { tell(text); d.paint(); };
  const total = files.reduce((n, f) => n + f.size, 0);
  let hash = '';
  await d.run(async () => {
    for (const f of files) if (f.size > MAX_FILE_MB << 20) throw new Error(`「${f.name}」超过 ${MAX_FILE_MB} MB`);
    say('上传中…');
    const done = await stageAll(files.map((file) => ({ file, kind: 'image' })), (n) => say(`上传 ${Math.round((100 * n) / total)}%`));
    const l = S.lookById.get(id); // 传的时候别人可能改过，照最新的来
    if (!l) throw new Error('这一套已经被删除了');
    const old = l.files[at];
    if (replace && !old.some((x) => x.hash === replace)) throw new Error('这张图刚被换掉或移除了，请重新选择');
    const fresh = uniqueFiles(done).filter((f) => !old.some((x) => x.hash === f.hash));
    if (!fresh.length) throw new Error('这张图已经在里面了');
    const list = replace ? old.map((x) => (x.hash === replace ? fresh[0] : x)) : at === 'mood' ? [...old, ...fresh] : [fresh[0]];
    await saveLook(l, { files: { ...l.files, [at]: list } });
    hash = fresh.at(-1).hash;
  }, replace ? '已替换图片' : files.length > 1 ? `已添加 ${files.length} 张图片` : `已添加${S.byId.get(S.lookById.get(id)?.asset)?.scene ? '图片' : slotName(at)}`);
  say('');
  return hash;
}

// moveTargets 是一张图能挪去的另外几套造型、另外几个变体：同一项资产里的，自己能改的
const moveTargets = (l) => S.looksOf(l.asset).filter((x) => x.id !== l.id && x.canEdit);
// moveDialog 把一张图挪到别的图位，也能挪到同一项资产的另一套造型、同一个场景的另一个变体（用户定的），点一下就挪。
// 能改的人（创建人、上传人、管理员）才有。done(away) 里 away 是挪到了别的一套
function moveDialog(id, hash, done) {
  let to = id;
  const find = () => { const l = S.lookById.get(id); return { l, from: l && SLOTS.find((s) => l.files[s.key].some((f) => f.hash === hash))?.key }; };
  const tile = (d, key, icon, name, note, off, attrs) => `<div class="drop" data-key="${key}"><button type="button" class="hit" data-act="move" ${attrs}${attr(d.busy || off, 'disabled')}>${icon}<b>${esc(name)}</b><span>${esc(note)}</span></button></div>`;
  const body = (l) => ({ id: l.id, asset: l.asset, name: l.name, tags: l.tags, prompt: l.prompt, promptZh: l.promptZh, updated: l.updated });
  openDialog({
    title: () => (S.lookById.get(id)?.scene ? '挪到哪个变体？' : '挪到哪里？'),
    cls: 'fill-dialog move-dialog',
    view(d) {
      const { l, from } = find();
      if (!from || !l.canEdit) return '';
      const others = moveTargets(l);
      if (l.scene) {
        const only = l.files.mood.length === 1 ? '这个变体只有这一张，先补一张' : '';
        return `<div class="body"><div class="fill-slots" style="--n:3">${others.map((x) => {
          const why = x.files.mood.some((f) => f.hash === hash) ? '那里已经有这张图了' : only;
          return tile(d, x.id, `<span class="move-pic">${pic(lookPhoto(x).file, '')}</span>`, x.name, why || `${x.files.mood.length} 张图`, why, `data-look="${x.id}" data-slot="mood"`);
        }).join('')}</div></div>${errorLine(d)}`;
      }
      const other = others.find((x) => x.id === to), list = moveChoices(l.files, from, hash, other?.files);
      return `<div class="body">${others.length ? `<div class="move-looks" role="group" aria-label="哪套造型">${[l, ...others].map((x) => `<button type="button" data-act="pick-look" data-look="${x.id}" aria-pressed="${x.id === (other?.id ?? id)}"${attr(d.busy, 'disabled')}>${x.id === id ? '这套' : esc(x.name)}</button>`).join('')}</div>` : ''}
        <div class="fill-slots" style="--n:${list.length > 3 ? 4 : 3}">${list.map((c) => tile(d, c.key, ico(slotIcon(c.key), 22), c.name, c.note, c.why, `data-look="${other?.id ?? id}" data-slot="${c.key}"`)).join('')}</div></div>${errorLine(d)}`;
    },
    acts: {
      'pick-look'(el) { to = el.dataset.look; dialogOf(el).paint(); },
      async move(el) {
        const d = dialogOf(el), slot = el.dataset.slot, look = el.dataset.look, away = look !== id, name = S.lookById.get(look).name;
        const ok = await d.run(async () => {
          const { l, from } = find(), x = S.lookById.get(look);
          if (!from || !x) throw new Error('这张图刚被换掉或移除了');
          if (!away) { await saveLook(l, { files: moved(l.files, from, slot, hash) }); return; }
          const [mine, theirs] = movedAcross(l.files, from, hash, x.files, slot);
          await post('/api/library/looks-together', [{ ...body(x), files: theirs }, { ...body(l), files: mine }]);
        }, `已挪到「${!away ? slotName(slot) : S.lookById.get(id).scene ? name : `${name} · ${slotName(slot)}`}」`);
        if (ok) { d.close(); done(away); }
      },
    },
  });
}

const originals = new Map(); // 看大图用的原图：true 取到了，false 取不到（存着的电脑都不在线）
function loadOriginal(f, paint) {
  if (originals.has(f.hash)) return;
  originals.set(f.hash, null);
  const img = new Image();
  img.onload = () => { originals.set(f.hash, true); paint(); };
  img.onerror = () => {
    originals.set(f.hash, false);
    paint();
    setTimeout(() => { if (originals.get(f.hash) === false) originals.delete(f.hash); }, 10000); // 过一会儿再打开时重新试
  };
  img.src = fileUrl(f);
}

// zoomer 让 stage 里的图能用滚轮放大、按住拖动，双击放大或还原。换了图、关了窗口就从头来
function zoomer(el) {
  const z = { s: 1, x: 0, y: 0 };
  const parts = () => { const stage = $('.stage', el); return { stage, img: stage && $(':scope > img', stage) }; };
  const draw = () => {
    const { stage, img } = parts();
    if (!img) return;
    // 图比框大时不能拖出边，小时居中
    const keep = (at, start, size, room) => (size * z.s <= room ? (room - size * z.s) / 2 - start : Math.min(-start, Math.max(room - start - size * z.s, at)));
    if (z.s === 1) { z.x = 0; z.y = 0; } else {
      z.x = keep(z.x, img.offsetLeft, img.offsetWidth, stage.clientWidth);
      z.y = keep(z.y, img.offsetTop, img.offsetHeight, stage.clientHeight);
    }
    img.style.transform = z.s === 1 ? '' : `translate(${z.x}px, ${z.y}px) scale(${z.s})`;
    stage.classList.toggle('zoomed', z.s > 1);
  };
  // to 以鼠标所在的点为中心放大到 s 倍
  const to = (s, e) => {
    const { stage, img } = parts();
    if (!img) return;
    const box = stage.getBoundingClientRect();
    const px = e.clientX - box.left - img.offsetLeft, py = e.clientY - box.top - img.offsetTop;
    const next = Math.min(MAX_ZOOM, Math.max(1, s));
    z.x = px - ((px - z.x) * next) / z.s;
    z.y = py - ((py - z.y) * next) / z.s;
    z.s = next < 1.01 ? 1 : next;
    draw();
  };
  const onImage = (e) => e.target.closest?.('.stage') && !e.target.closest('button, .drop');
  el.addEventListener('wheel', (e) => {
    if (!onImage(e)) return;
    e.preventDefault();
    const line = e.deltaMode === 1 ? 16 : 1; // 有的鼠标按行报
    to(z.s * Math.exp(-e.deltaY * line * (e.ctrlKey ? 0.01 : 0.002)), e); // 触控板捏合时带着 ctrlKey，数值小
  }, { passive: false });
  el.addEventListener('dblclick', (e) => { if (onImage(e)) to(z.s > 1 ? 1 : 2.5, e); });
  let from = null;
  el.addEventListener('pointerdown', (e) => {
    if (z.s === 1 || e.button || !onImage(e)) return;
    from = { x: e.clientX - z.x, y: e.clientY - z.y };
    parts().stage.setPointerCapture(e.pointerId);
    e.preventDefault();
  });
  el.addEventListener('pointermove', (e) => { if (from) { z.x = e.clientX - from.x; z.y = e.clientY - from.y; draw(); } });
  for (const name of ['pointerup', 'pointercancel']) el.addEventListener(name, () => { from = null; });
  return { draw, reset() { Object.assign(z, { s: 1, x: 0, y: 0 }); draw(); } };
}
const MAX_ZOOM = 8;

// imageDialog 看一套造型的图，左右翻看全部图位；能改的人在下面替换、添加、移除现在这张，也可以把图拖进窗口
function imageDialog(id, hash) {
  let sending = '';
  const look = () => S.lookById.get(id), isScene = () => !!S.byId.get(look()?.asset)?.scene; // 场景的图不分图位，不切
  const now = () => {
    const l = look();
    const shots = SLOTS.flatMap((s) => l.files[s.key].map((file) => ({ slot: s.key, file })));
    const index = Math.max(0, shots.findIndex((x) => x.file.hash === hash));
    return { l, shots, index, shot: shots[index], at: shots[index]?.slot };
  };
  const go = (d, step) => {
    const { shots, index } = now();
    if (d.busy || shots.length < 2) return;
    hash = shots[(index + step + shots.length) % shots.length].file.hash;
    d.error = '';
    d.paint();
  };

  const send = async (files, replace) => {
    const { l, at } = now();
    const to = await askFit(files, at, emptySlots(l).map((s) => s.key));
    if (!to || !d.open) return;
    hash = await putImages(d, id, to, files, to === at ? replace : '', (text) => { sending = text; }) || hash;
    d.paint();
  };
  // remove 从图位里拿掉现在这张
  const remove = async () => {
    const { l, at, shot, shots, index } = now();
    const next = shots[index + 1] ?? shots[index - 1];
    await saveLook(l, { files: { ...l.files, [at]: l.files[at].filter((x) => x.hash !== shot.file.hash) } });
    hash = next?.file.hash ?? '';
  };

  const d = openDialog({
    cls: 'image-dialog',
    title() {
      const { l, at } = now();
      return isScene() ? `${S.byId.get(l.asset).name} · ${l.name}` : `${l.name} · ${slotName(at)}`;
    },
    note() { // 分辨率和体积
      const f = look() && now().shot?.file;
      return f ? [f.w && f.h && `${f.w} × ${f.h}`, mb(f.size)].filter(Boolean).join(' · ') : '';
    },
    view(d) {
      if (!look()) return '';
      const { l, shots, index, shot, at } = now();
      if (!shot) return '';
      const name = slotName(at), locked = attr(d.busy, 'disabled'), old = !OPEN_SLOTS.some((s) => s.key === at); // 去掉了的图位只能移除
      const step = (n, text, sign) => (shots.length > 1 ? `<button type="button" class="btn step" data-key="step${n}" data-act="step" data-step="${n}" aria-label="${text}"${locked}>${sign}</button>` : '');
      const f = shot.file, got = originals.get(f.hash);
      const status = sending || (shots.length > 1 ? `${index + 1} / ${shots.length}` : '');
      const tools = !l.canEdit ? '' : `${btn('x', '移除', `data-act="clear" title="从${wordsOf(S.byId.get(l.asset)).one}里拿掉这张图"${locked}`, 'quiet danger-text')}${isScene() && !moveTargets(l).length ? '' : btn('move', '挪到', `data-act="move" title="${isScene() ? '挪到这个场景的另一个变体' : '挪到别的图位，或者另一套造型'}"${locked}`)}
        ${old ? '' : at === 'mood' ? dropZone('add', { accept: IMAGE_ACCEPT, multiple: true, label: '添加图片', cls: 'as-btn', disabled: d.busy }, `${ico('plus', 15)}添加`) : ''}${old ? '' : dropZone('replace', { accept: IMAGE_ACCEPT, label: '替换图片，旧图不保留', cls: 'as-btn', disabled: d.busy }, `${ico('swap', 15)}替换`)}`;
      // 先放小图，原图取到了换上，大小不变
      return `<div class="stage" data-key="stage">${step(-1, '上一张', '‹')}<img data-key="${f.hash}" src="${got ? fileUrl(f) : thumbUrl(f)}" alt="${name}" draggable="false">
          ${got === false ? '<small class="stage-note" data-key="note">存着原图的电脑都不在线，现在看的是小图</small>' : ''}${step(1, '下一张', '›')}</div>
        ${status || tools ? `<footer>${l.canEdit && !isScene() ? btn('scissors', '切图', `data-act="cut" title="切成几块，分别放进这项资产的各套造型"${locked}`) : ''}${d.error ? `<span class="error grow" role="alert" title="${esc(d.error)}">${esc(d.error)}</span>` : `<span class="dim grow" role="status">${status}</span>`}${tools}</footer>` : ''}`;
    },
    painted(d) {
      const { l, shot, at } = now();
      loadOriginal(shot.file, d.paint);
      if (l.canEdit && OPEN_SLOTS.some((s) => s.key === at)) Object.assign(d.el.dataset, { drop: 'any', tip: isScene() ? '松手，添加图片' : at === 'mood' ? '松手，添加氛围图' : `松手，替换${slotName(at)}` }); else delete d.el.dataset.drop;
      d.zoom ??= zoomer(d.el);
      if (d.shownHash !== shot.file.hash) { // 窗口的大小跟着图片的比例走，见 lib.css
        d.shownHash = shot.file.hash;
        d.el.style.setProperty('--r', ratioOf(shot.file, 1.5));
        d.zoom.reset();
      } else d.zoom.draw();
    },
    key(e) {
      if (e.key === 'ArrowLeft') go(d, -1);
      if (e.key === 'ArrowRight') go(d, 1);
    },
    acts: {
      step: (el) => go(d, Number(el.dataset.step)),
      move() {
        const { shots, index } = now(), next = shots[index + 1] ?? shots[index - 1];
        moveDialog(id, hash = shots[index].file.hash, (away) => { // 挪去别的一套以后，接着看这套的下一张
          if (away && !now().shots.some((x) => x.file.hash === hash)) hash = next?.file.hash ?? '';
          if (now().shot) d.paint(); else d.close();
        });
      },
      cut() { const f = now().shot.file; cutDialog(id, f.hash, () => { if (look() && !now().shots.some((x) => x.file.hash === f.hash)) d.close(); else d.paint(); }); }, // 切完那张没了，就关掉
      clear() {
        const { l, at } = now();
        if (isScene()) {
          if (l.files.mood.length > 1) confirmDo({ title: '移除这张图？', danger: true, icon: 'x', action: '移除', run: remove, ok: '已移除图片', body: '<p>会马上同步给所有人，这张图不保留。</p>', then: d.paint });
          else openDialog({ title: '需保留一张图片', view: () => '<div class="body"><p>每个变体至少要有一张图。请先加一张，再移除这张。</p><p class="dim">不要这个变体的话，在它的名字旁边点「删除」。</p></div>' });
          return;
        }
        const rule = clearRule(l.files, at);
        const other = at === 'mood' ? 'headFront' : 'mood';
        if (rule === 'free') { // 点开图就能改，免得只是看看时碰到，先问一句
          confirmDo({ title: `移除这张${slotName(at)}？`, danger: true, icon: 'x', action: '移除', run: remove, ok: '已移除图片', body: '<p>会马上同步给所有人，这张图不保留。</p>', then: d.paint });
          return;
        }
        if (rule === 'blocked') {
          openDialog({
            title: '需保留一张图片',
            view: () => `<div class="body"><p>${MIN_LOOK_IMAGES}。请先补充${slotName(other)}，再移除当前图片。</p><p class="dim">不要这套造型的话，点「删除」删除整套。</p></div>
              <footer>${btn('trash', '删除', 'data-act="whole" title="从资产库里删除这套造型"')}${btn('plus', '补图', `data-act="fill" title="添加${slotName(other)}"`, 'primary')}</footer>`,
            acts: {
              whole(el) { dialogOf(el).close(); d.close(); purgeDialog(l.asset, id); },
              fill(el) { dialogOf(el).close(); d.close(); fillDialog(id, other); },
            },
          });
          return;
        }
        confirmDo({ title: `移除${at === 'mood' ? '最后一张氛围图' : '头部正视图'}？`, danger: true, icon: 'x', action: '移除', run: remove, ok: '已移除图片',
          body: `<p>${MIN_LOOK_IMAGES}。移除后将保留${slotName(other)}。</p>`, then: d.paint });
      },
    },
    drops: {
      add: (files) => send(files),
      replace: (files) => send(files, now().shot.file.hash),
      any(files) { // 拖到图上：氛围图是添加，别的图位只有一张，是换掉它。旧图不保留，先问一句
        const { at, shot } = now();
        if (at === 'mood') { send(files); return; }
        confirmDo({ title: `替换${slotName(at)}？`, icon: 'swap', action: '替换', body: '<p>会马上同步给所有人，旧图不保留。</p>', run: () => {}, then: () => send(files, shot.file.hash) });
      },
    },
  });
}
