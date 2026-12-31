'use strict';

// 详情页里一套造型的各个图位，和点开以后看大图、换图、加图、删图的窗口。

const ratioOf = (f, or) => (f?.w && f.h ? Math.round((1000 * f.w) / f.h) / 1000 : or);
// lookImages 只列有图的图位，空着的不显示（用户定的），要加的点「补图」
function lookImages(a, look, selected) {
  const earlier = S.looksOf(a.id).filter((l) => l.created < look.created);
  return `<div class="strip pictures">${SLOTS.filter(({ key }) => look.files[key].length).map(({ key, name, wide }) => {
    const list = look.files[key];
    const f = list.find((x) => x.hash === selected) ?? list[0];
    const from = earlier.find((l) => l.files[key].some((x) => x.hash === f.hash));
    const tool = (act, icon, text) => `<button type="button" data-act="${act}" data-look="${look.id}" data-slot="${key}" data-hash="${f.hash}" aria-label="${text}${esc(look.name)}的${name}">${ico(icon, 14)}${text}</button>`;
    // 每格的宽按图片的比例分，一行就一样高，不留边
    return `<figure style="--r:${ratioOf(f, wide ? 1.5 : 0.75)}" aria-label="${name}"><div class="shot image-slot">
      ${pic(f, name)}${list.length > 1 ? `<b>${list.length} 张</b>` : from ? `<b title="沿用自「${esc(from.name)}」">沿用</b>` : ''}
      <button type="button" class="tap-slot" data-act="tap-slot" aria-label="显示${name}操作"></button>
        <div class="shot-tools">${tool('see-image', 'search', '查看')}${look.canEdit ? tool('edit-image', 'edit', '修改') : ''}</div>
    </div></figure>`;
  }).join('')}</div>`;
}

const emptySlots = (l) => SLOTS.filter(({ key }) => !l.files[key].length);
// fillLook 给空着的图位补图：只空一个就直接去传，空几个先选一个
acts['fill-look'] = (el) => {
  const id = el.dataset.id;
  const slots = emptySlots(S.lookById.get(id));
  if (slots.length === 1) { imageDialog(id, slots[0].key, '', true); return; }
  openDialog({
    title: '补哪种图？',
    cls: 'fill-dialog',
    view: () => (S.lookById.has(id) ? `<div class="body"><div class="fill-slots" style="--n:${slots.length === 3 ? 3 : 2}">${emptySlots(S.lookById.get(id)).map(({ key, name }) => `<button type="button" data-key="${key}" data-act="fill" data-slot="${key}">${ico(key === 'mood' ? 'image' : 'face', 22)}${name}</button>`).join('')}</div></div>
      <footer>${btn('x', '取消', 'data-act="close"')}</footer>` : ''),
    acts: { fill(b) { dialogOf(b).close(); imageDialog(id, b.dataset.slot, '', true); } },
  });
};
acts['tap-slot'] = (el) => el.focus(); // Safari 点按钮不给焦点，手机上靠它显示操作
acts['see-image'] = ({ dataset: d }) => imageDialog(d.look, d.slot, d.hash, false);
acts['edit-image'] = ({ dataset: d }) => imageDialog(d.look, d.slot, d.hash, true);

// saveLook 把一套造型整个提交一遍，改了哪些在 change 里
const saveLook = (l, change) => post(`/api/library/looks/${l.id}`, { asset: l.asset, name: l.name, tags: l.tags, files: l.files, updated: l.updated, ...change });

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

// imageDialog 看一套造型的图（edit 为假时翻看全部图位），或者修改一个图位
function imageDialog(id, slot, hash, edit) {
  let sending = '';
  const look = () => S.lookById.get(id);
  const now = () => {
    const l = look();
    const editing = edit && l.canEdit;
    const shots = SLOTS.filter((s) => !editing || s.key === slot).flatMap((s) => l.files[s.key].map((file) => ({ slot: s.key, file })));
    const found = shots.findIndex((x) => (hash ? x.file.hash === hash : x.slot === slot));
    const index = Math.max(0, found);
    return { l, editing, shots, index, shot: shots[index], at: shots[index]?.slot ?? slot };
  };
  const go = (d, step) => {
    const { shots, index } = now();
    if (d.busy || shots.length < 2) return;
    hash = shots[(index + step + shots.length) % shots.length].file.hash;
    d.paint();
  };

  // send 先把图都传上去，再一次改好这套造型。replace 是要换掉的那张
  async function send(files, replace) {
    const { at } = now();
    const items = files.map((file) => ({ file, kind: 'image' }));
    const total = files.reduce((n, f) => n + f.size, 0);
    const ok = await d.run(async () => {
      for (const f of files) if (f.size > MAX_FILE_MB << 20) throw new Error(`「${f.name}」超过 ${MAX_FILE_MB} MB`);
      sending = '上传中…';
      d.paint();
      const done = await stageAll(items, (n) => { sending = `上传 ${Math.round((100 * n) / total)}%`; d.paint(); });
      const l = look(); // 传的时候别人可能改过，照最新的来
      const old = l.files[at];
      if (replace && !old.some((x) => x.hash === replace)) throw new Error('这张图刚被换掉或移除了，请重新选择');
      const fresh = uniqueFiles(done).filter((f) => !old.some((x) => x.hash === f.hash));
      if (!fresh.length) throw new Error('这张图已经在这个图位里了');
      const list = replace ? old.map((x) => (x.hash === replace ? fresh[0] : x)) : at === 'mood' ? [...old, ...fresh] : [fresh[0]];
      await saveLook(l, { files: { ...l.files, [at]: list } });
      hash = fresh.at(-1).hash;
    }, replace ? '已替换图片' : `已添加 ${files.length} 张图片`);
    sending = '';
    d.paint();
    return ok;
  }
  // remove 从图位里拿掉现在这张
  const remove = async () => {
    const { l, at, shot, shots, index } = now();
    const next = shots[index + 1] ?? shots[index - 1];
    await saveLook(l, { files: { ...l.files, [at]: l.files[at].filter((x) => x.hash !== shot.file.hash) } });
    hash = next?.file.hash ?? '';
  };

  const d = openDialog({
    cls: `wide image-dialog${edit ? ' editing' : ''}`,
    title() {
      const { l, editing, shot, at } = now();
      return editing ? `${shot ? '修改' : '添加'}${slotName(at)}` : `${l.name} · ${slotName(at)}`;
    },
    view(d) {
      if (!look()) return '';
      const { l, editing, shots, index, shot, at } = now();
      if (!shot && !editing) return '';
      const name = slotName(at), locked = attr(d.busy, 'disabled');
      const step = (n, text, sign) => (shots.length > 1 ? `<button type="button" class="btn step" data-key="step${n}" data-act="step" data-step="${n}" aria-label="${text}"${locked}>${sign}</button>` : '');
      const add = dropZone('add', { accept: IMAGE_ACCEPT, multiple: at === 'mood', label: '添加图片', cls: shot ? 'as-btn' : 'empty-upload', disabled: d.busy }, shot ? `${ico('plus', 15)}添加` : `${ico('upload', 28)}<span><b>点击上传</b> 或拖入</span>`);
      let stage = '';
      if (shot) {
        const f = shot.file, got = originals.get(f.hash);
        // 先放小图，原图取到了换上，大小不变
        stage = `<img data-key="${f.hash}" src="${got ? fileUrl(f) : thumbUrl(f)}" alt="${name}" draggable="false">
          ${got === false ? '<small class="stage-note" data-key="note">存着原图的电脑都不在线，现在看的是小图</small>' : ''}`;
      }
      const status = sending || (editing ? (at === 'mood' ? `共 ${shots.length} 张 · 支持多选` : '此图位限一张') : `${index + 1} / ${shots.length} · ${mb(shot.file.size)}`);
      return `<div class="stage${shot ? '' : ' none'}" data-key="stage">${step(-1, '上一张', '‹')}${stage || add}${step(1, '下一张', '›')}</div>
        ${editing && shots.length > 1 ? `<div class="filmstrip" data-key="film">${shots.map((x, i) => `<button type="button" data-key="${x.file.hash}" data-act="shot" data-hash="${x.file.hash}" aria-label="第 ${i + 1} 张" aria-pressed="${i === index}"${locked}>${pic(x.file, '')}</button>`).join('')}</div>` : ''}
        ${errorLine(d)}
        <footer><span class="dim grow" role="status">${status}</span>
          ${editing ? `${shot ? `${btn('x', '移除', `data-act="clear" title="从这套造型里拿掉这张图，不保留"${locked}`, 'quiet danger-text')}
            ${dropZone('replace', { accept: IMAGE_ACCEPT, label: '替换图片', cls: 'as-btn', disabled: d.busy }, `${ico('swap', 15)}替换`)}${at === 'mood' ? add : ''}` : ''}
            ${btn('check', '完成', `data-act="close"${locked}`, 'primary')}`
    : l.canEdit ? btn('edit', '修改', `data-act="edit" title="换图、加图或移除${name}"`) : ''}</footer>
        ${editing ? `<div class="editor-tip"><span class="grow">修改会马上同步给所有人，换下的图不保留。</span>
          <span>整套造型</span>${btn('trash', '删除', `data-act="purge-look" title="从资产库里删除「${esc(l.name)}」这套造型"${locked}`, 'quiet')}</div>` : ''}`;
    },
    painted(d) {
      const { shot, index } = now();
      if (shot) loadOriginal(shot.file, d.paint);
      d.zoom ??= zoomer(d.el);
      if (d.shownHash !== shot?.file.hash) { // 窗口的大小跟着图片的比例走，见 lib.css
        d.shownHash = shot?.file.hash;
        d.el.style.setProperty('--r', ratioOf(shot?.file, 1.5));
        d.el.style.setProperty('--w', `${shot?.file.w || 1200}px`);
        d.zoom.reset();
      } else d.zoom.draw();
      if (d.shownAt !== index) $('.filmstrip', d.el)?.children[index]?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      d.shownAt = index;
    },
    key(e) {
      if (e.key === 'ArrowLeft') go(d, -1);
      if (e.key === 'ArrowRight') go(d, 1);
    },
    acts: {
      step: (el) => go(d, Number(el.dataset.step)),
      shot(el) { hash = el.dataset.hash; d.paint(); },
      edit() {
        const { at, shot } = now();
        d.close();
        imageDialog(id, at, shot.file.hash, true);
      },
      clear() {
        const { l, at } = now();
        const rule = clearRule(l.files, at);
        const other = at === 'mood' ? 'headFront' : 'mood';
        if (rule === 'free') { d.run(remove, '已移除图片'); return; }
        if (rule === 'blocked') {
          openDialog({
            title: '需保留一张图片',
            view: () => `<div class="body"><p>${MIN_LOOK_IMAGES}。请先补充${slotName(other)}，再移除当前图片。</p><p class="dim">不要这套造型的话，点「删除」删除整套。</p></div>
              <footer>${btn('trash', '删除', 'data-act="whole" title="从资产库里删除这套造型"')}${btn('plus', '补图', `data-act="fill" title="添加${slotName(other)}"`, 'primary')}</footer>`,
            acts: {
              whole(el) { dialogOf(el).close(); d.close(); purgeDialog(l.asset, id); },
              fill(el) { dialogOf(el).close(); d.close(); imageDialog(id, other, '', true); },
            },
          });
          return;
        }
        confirmDo({ title: `移除${at === 'mood' ? '最后一张氛围图' : '头部正视图'}？`, danger: true, icon: 'x', action: '移除', run: remove, ok: '已移除图片',
          body: `<p>${MIN_LOOK_IMAGES}。移除后将保留${slotName(other)}。</p>`, then: d.paint });
      },
      'purge-look'() { const { l } = now(); d.close(); purgeDialog(l.asset, id); },
    },
    drops: {
      add: (files) => send(files),
      replace: (files) => send(files, now().shot.file.hash),
    },
  });
}
