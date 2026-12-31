'use strict';

// 认图：头部正视图、多视图和全身图这几个图位，选进来的图不像时提醒一句；氛围图只在检查全库、批量上传时看是不是拼图。由本机的程序认（sight.go），只有 Mac 能认；
// 只提醒，不拦着，会有看错的时候。管理员在「批量管理 → 检查」里能看全库的。

const SLOT_KINDS = { headFront: ['head'], headTurn: ['headTurn'], bodyFront: ['body'], bodyTurn: ['bodyTurn', 'body'] };
const KIND_TEXT = { head: '单人头像', headTurn: '头部多视图', body: '全身图', bodyTurn: '全身图' };
const CHECKED = [...Object.keys(SLOT_KINDS), 'mood']; // 检查全库、批量上传时看的图位

// misfit 说一张图放在这个图位对不对：对的、认不准的返回空的；不对的返回 { text, to }，to 是该放的图位，拼图没有合适的
function misfit(slot, kind) {
  if (kind === 'collage' && CHECKED.includes(slot)) return { text: '像是几张图拼在一起，请切开分别上传', to: '' };
  const want = SLOT_KINDS[slot];
  if (!want || !kind || want.includes(kind)) return null;
  const to = OPEN_SLOTS.find((s) => SLOT_KINDS[s.key]?.includes(kind))?.key ?? '';
  return { text: `像是${KIND_TEXT[kind]}`, to };
}

// leftover 是还放在去掉了的图位（全身正视图）里的：全身图空着就能挪过去，有图的话看着办
const leftover = (l) => (l.files.bodyTurn.length ? { text: '这个图位已经去掉，全身图里有图了，不需要就点开移除', to: '' } : { text: '这个图位已经去掉', to: 'bodyTurn' });

// moveText 是挪过去的按钮：写清楚挪到哪。那边已经有图时是对调
const moveText = (to, swap = false) => (swap ? `和${slotName(to)}对调` : `挪到${slotName(to)}`);

// smallJpeg 把图缩小到长边不超过 max，送给程序认
async function smallJpeg(file, max) {
  const img = await createImageBitmap(file);
  const k = Math.min(1, max / Math.max(img.width, img.height));
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.round(img.width * k));
  c.height = Math.max(1, Math.round(img.height * k));
  c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
  img.close();
  return new Promise((ok) => { c.toBlob(ok, 'image/jpeg', 0.9); });
}

// sightOf 问程序一张图是哪一种，缩小了再送。认不了、出错时是空的
async function sightOf(file) {
  if (!S?.sight) return '';
  try { return (await api('/api/library/sight', { method: 'POST', body: await smallJpeg(file, 1280) })).kind; } catch { return ''; }
}

// askFit 在补图、换图以前问一句，返回要放进哪个图位，不放了是空的。free 是还空着、能挪过去的图位
async function askFit(files, slot, free) {
  const m = SLOT_KINDS[slot] && files.length === 1 ? misfit(slot, await sightOf(files[0])) : null;
  if (!m) return slot;
  const to = free.includes(m.to) ? m.to : '';
  return new Promise((done) => {
    let pick = '';
    const url = URL.createObjectURL(files[0]);
    openDialog({
      title: '是不是放错了？',
      cls: 'fit-dialog',
      view: () => `<div class="body"><img src="${url}" alt=""><p>这张${m.text}，要放进「${slotName(slot)}」吗？</p></div>
        <footer>${to ? btn('swap', moveText(to), `data-act="fit" data-slot="${to}" title="放进「${slotName(to)}」"`, 'primary') : ''}${btn('check', '没错', `data-act="fit" data-slot="${slot}" title="就放进「${slotName(slot)}」"`)}</footer>`,
      acts: { fit(el) { pick = el.dataset.slot; dialogOf(el).close(); } },
      closed() { URL.revokeObjectURL(url); done(pick); },
    });
  });
}

// ---------- 检查全库 ----------

const check = { data: null, error: '', busy: false };
async function loadCheck() {
  if (check.busy) return;
  check.busy = true;
  try { Object.assign(check, { data: await api('/api/library/check'), error: '' }); } catch (e) { check.error = e.message; }
  check.busy = false;
  render();
  if (check.data?.left && ui.route.parts[0] === 'batch' && ui.batchTab === 'check') setTimeout(loadCheck, 1000); // 还在认
}

// doubts 列出全库放得不像的：{ a, l, slot, file, m }，按上传人、资产名排
function doubts({ kinds, fine }) {
  const ok = new Set(fine);
  return S.looks.flatMap((l) => {
    const a = S.byId.get(l.asset);
    if (!a || a.gender === '非人') return [];
    return CHECKED.flatMap((slot) => l.files[slot].flatMap((file) => {
      const m = ok.has(`${slot}/${file.hash}`) ? null : misfit(slot, kinds[file.hash]) ?? (OPEN_SLOTS.some((s) => s.key === slot) ? null : leftover(l));
      return m ? [{ a, l, slot, file, m }] : [];
    }));
  }).sort((x, y) => byName(x.l.ownerName, y.l.ownerName) || byName(x.a.name, y.a.name) || x.l.created - y.l.created);
}

function checkPage() {
  const { data, error } = check;
  const head = batchHead(btn('retry', '刷新', 'data-act="check-load" title="重新检查"'));
  if (!data) return `<main class="page" data-key="check">${head}<p class="${error ? 'error' : 'dim'}">${esc(error || '正在读取…')}</p></main>`;
  if (!data.can) return `<main class="page" data-key="check">${head}<p class="dim">这台电脑认不了图，要用 Mac 检查。</p></main>`;
  const list = doubts(data), { kinds } = data;
  return `<main class="page" data-key="check">${head}
    <p class="dim">检查了 ${data.total - data.left} 张图${data.left ? `，还有 ${data.left} 张正在看` : ''}。认图会有看错的时候，请看过再改。</p>
    ${list.length ? `<ul class="checks">${list.map(({ a, l, slot, file, m }) => {
    const id = `data-look="${l.id}" data-slot="${slot}" data-hash="${file.hash}"`;
    const swap = m.to && l.files[m.to].length > 0, after = m.to && moved(l.files, slot, m.to);
    const bare = after && !after.headFront.length && !after.mood.length;
    return `<li data-key="${l.id}-${slot}-${file.hash}"><button type="button" class="shot" style="--r:${ratioOf(file, 1)}" data-act="see-image" ${id} title="看大图">${pic(file, slotName(slot))}</button>
      <div class="check-info"><b><a href="${assetLink(a, { look: l.id, image: file.hash })}">${esc(a.name)}</a> · ${esc(l.name)}</b><span class="dim">${esc(l.ownerName)} 上传</span>
        <p>放在「${slotName(slot)}」，${m.text}</p>
        <div class="row">${m.to ? btn('swap', moveText(m.to, swap), `data-act="check-move" ${id} data-to="${m.to}" title="${bare ? `这套造型只有这一张主图，先补一张头部正视图或氛围图` : swap ? `和「${slotName(m.to)}」里的对换` : `挪到「${slotName(m.to)}」`}"${attr(bare, 'disabled')}`, 'primary') : ''}
          ${kinds[file.hash] === 'collage' ? btn('scissors', '切图', `data-act="cut-image" ${id} title="切成几块，分别放进这项资产的各套造型"`, 'primary') : ''}${btn('check', '没错', `data-act="check-ok" ${id} title="没有放错，以后不再提醒"`)}</div></div></li>`;
  }).join('')}</ul>` : data.left ? '' : '<div class="empty"><p>没有发现放错的图</p></div>'}</main>`;
}
acts['check-load'] = loadCheck;
acts['check-move'] = ({ dataset: d }) => act('check', async () => {
  const l = S.lookById.get(d.look);
  if (!l?.files[d.slot].some((f) => f.hash === d.hash)) throw new Error('这张图刚被换掉了，请刷新');
  await saveLook(l, { files: moved(l.files, d.slot, d.to) });
}, `已放进「${slotName(d.to)}」`);
acts['check-ok'] = ({ dataset: d }) => act('check', async () => {
  await post('/api/library/check/ok', { id: `${d.slot}/${d.hash}` });
  await loadCheck();
}, '好的，不再提醒');
