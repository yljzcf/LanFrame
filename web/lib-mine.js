'use strict';

// 我的资产：我创建的、我上传过造型的，和我下载的。用来看哪些主图可以再补、存了几份、清理到哪一步。

const SUGGEST_SHOWN = 3;

function minePage() {
  const all = myAssets(S), toAdd = all.filter((x) => x.suggest.length);
  const shown = ui.mineOnly ? toAdd : all;
  const saved = savedAssets(S);
  return `<main class="page"><div class="row mine-head"><h1>我的资产</h1><span class="grow dim">${all.length} 项</span>
      ${all.length ? choice('显示范围', 'mine-only', ui.mineOnly, [['', '全部'], ['add', `建议补图 ${toAdd.length}`]]) : ''}${newAssetBtn()}</div>
    <p class="dim">你创建的资产，以及你在同事的资产里上传过的造型。</p>
    ${shown.length ? `<ul class="mine-list" data-key="mine">${shown.map(mineCard).join('')}</ul>` : `<div class="empty" data-key="none"><p>${ui.mineOnly ? '头部正视图和氛围图都有了。' : '还没有和你有关的资产。'}</p></div>`}
    ${saved.length ? `<section class="saved" data-key="saved"><h2>${S.me.admin ? '创建人已清理的' : '我下载的'}<small class="dim">${saved.length} 项</small></h2>
      <p class="dim">${S.me.admin ? '你的电脑还存着这些。你也清理以后，没有别人存着的就会从资产库里消失。' : '存在这台电脑上的同事的资产。创建人已清理的排在前面，不用了可以清理。'}</p>
      <ul class="mine-list">${saved.map(savedCard).join('')}</ul></section>` : ''}</main>`;
}
acts['mine-only'] = (el) => { ui.mineOnly = el.dataset.value; render(); };

const cardTop = (a, link) => `<a href="${link}" tabindex="-1" aria-hidden="true">${cover(photoOf(S.looksOf(a.id))?.file, '')}</a>`;
const copies = (a) => `${a.holders.length} 份${a.safe ? '' : '，管理员的电脑还没收到'}`;
function usedIn(a) {
  const projects = S.projects.filter((p) => a.projects.includes(p.ref));
  return projects.length ? `用于 ${projects.map((p) => `<a href="${projectLink(p)}">${esc(p.name)}</a>`).join('、')}` : '未关联项目';
}

function mineCard({ a, owner, looks, suggest }) {
  const link = assetLink(a, owner ? null : { look: looks[0].id });
  return `<li data-key="${a.id}">${cardTop(a, link)}<div>
    <h2><a href="${link}">${esc(a.name)}</a>${cleanedTag(a.cleaned)}</h2>
    <p class="dim">${owner ? `${looks.length} 套造型` : `${esc(who(a.owner, a.ownerName))} 创建 · 我上传了 ${looks.length} 套造型`} · <span class="${a.cleaned || (a.safe && a.holders.length > 1) ? '' : 'warn'}">${copies(a)}</span></p>
    <p class="dim">${usedIn(a)}</p>
    ${a.cleaned ? `<p class="mine-foot dim">${markText(a.cleaned)}</p>`
    : suggest.length ? `<ul class="suggest">${suggest.slice(0, SUGGEST_SHOWN).map(({ look, slots }) => `<li><a href="${assetLink(a, { look: look.id })}">${esc(look.name)}</a> 建议补 ${slots.map(slotName).join('、')}</li>`).join('')}
      ${suggest.length > SUGGEST_SHOWN ? `<li>还有 ${suggest.length - SUGGEST_SHOWN} 套建议补图</li>` : ''}</ul>` : '<p class="complete">主图齐全</p>'}</div></li>`;
}

function savedCard(a) {
  const link = assetLink(a), state = keepState(a), id = `data-id="${a.id}"`;
  const text = { saved: '已下载', old: '创建人换过图片，可以更新', leaving: '等管理员的电脑收到后自动删除', busy: '正在下载', error: '还没下载好，会自动重试', soon: '会自动下载' }[state];
  return `<li data-key="${a.id}">${cardTop(a, link)}<div>
    <h2><a href="${link}">${esc(a.name)}</a>${cleanedTag(a.cleaned)}</h2>
    <p class="dim">${esc(who(a.owner, a.ownerName))} 创建 · ${copies(a)} · ${mb(a.size)}</p>
    <p class="dim">${usedIn(a)}</p>
    ${a.cleaned ? `<p class="dim">${markText(a.cleaned)}</p>` : ''}
    <div class="mine-foot row"><span class="grow dim">${text}</span>
      ${state === 'old' ? btn('download', '更新', `data-act="download" ${id} title="更新到最新的"`) : ''}
      ${a.local && state !== 'leaving' ? btn('folder', '打开', `data-act="open-local" ${id} title="打开本机的文件夹"`) : ''}
      ${canDropLocal(a, S.me.admin) ? btn('trash', '清理', `data-act="drop-local" ${id} title="只清理这台电脑上存着的，移到${S.trash}"`) : ''}</div></div></li>`;
}
