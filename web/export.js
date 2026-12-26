'use strict';

// ---------- 导出批注 ----------
// 在网页里把截图和画面标注合成好，生成一个独立的 .html 文件（图片都嵌在里面），浏览器打开就能看，也能打印成 PDF。

// 图片缩到最宽 960 像素、存成 JPEG，导出文件不会太大
async function imageDataURL(project, name, strokes) {
  const img = await loadImg(name, project);
  const w = Math.min(960, img.width);
  const h = Math.round((w * img.height) / img.width);
  const c = document.createElement('canvas');
  c.width = w;
  c.height = h;
  const ctx = c.getContext('2d');
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, w, h);
  ctx.drawImage(img, 0, 0, w, h);
  if (strokes) drawStrokes(ctx, strokes, w, h);
  return c.toDataURL('image/jpeg', 0.85);
}

async function exportImgs(project, names) {
  const out = [];
  for (const n of names || []) {
    try {
      out.push(`<img src="${await imageDataURL(project, n)}">`);
    } catch {
      out.push('<span class="muted">（图片还没同步过来）</span>');
    }
  }
  return out.length ? `<div class="atts">${out.join('')}</div>` : '';
}

async function exportReplies(snapshot, rs) {
  const out = [];
  for (const r of rs || []) {
    const { to, author } = snapshot.byID.get(r.id);
    out.push(`<div class="reply"><b>${esc(author)}</b> <span class="muted">${fmtTime(r.created)}</span>
      <div class="text">${to ? `<span class="muted">${esc(to.lead)}</span>` : ''}${esc(r.content.text)}</div>${await exportImgs(snapshot.project, r.content.attachments)}</div>`);
  }
  return out.join('');
}

let exporting = false;

async function exportAnnotations() {
  if (!cur || exporting) return;
  const { roots, replies, orphans } = threads();
  if (!roots.length && !orphans.size) {
    toast('这个版本还没有批注');
    return;
  }
  // 在等待任何截图前固定项目、帧率和署名，切换标签页不影响这次导出。
  // 导出的网页是给别人看的，自己的名字后面不带“（我）”
  const snapshot = {
    project: pid, media: { ...cur }, rate: fps(), me: S.me.name,
    byID: new Map(anns.items.map((a) => [a.id, {
      author: personName(a.author, a.authorName), to: a.replyTo ? repliedTo(a, personName) : null,
    }])),
  };
  const { media, project } = snapshot;
  exporting = true;
  toast('正在生成导出文件…');
  try {
    // 列：视频有时间码和截图；图片只有截图（画着标注的原图），没有时间；音频只有时间，没有截图
    const hasTC = media.kind !== 'image';
    const hasShot = media.kind !== 'audio';
    const tcCell = (f) => (!hasTC ? '' : `<td class="tc">${tc(f, media.kind, snapshot.rate)}${media.kind === 'video' ? `<div class="muted">帧 ${f}</div>` : ''}</td>`);
    const rows = [];
    for (const [i, a] of roots.entries()) {
      let shot = '<span class="muted">没有截图</span>';
      if (a.content.shot) {
        try {
          shot = `<img src="${await imageDataURL(project, a.content.shot, a.content.strokes)}">`;
        } catch {
          shot = '<span class="muted">（截图还没同步过来）</span>';
        }
      }
      rows.push(`<tr><td>${i + 1}</td>
        ${tcCell(a.content.frame)}
        ${hasShot ? `<td class="shot">${shot}</td>` : ''}
        <td><div class="text">${esc(a.content.text)}</div>${await exportImgs(project, a.content.attachments)}</td>
        <td>${esc(snapshot.byID.get(a.id).author)}<div class="muted">${fmtTime(a.created)}${a.history.length > 1 ? ' 已修改' : ''}</div></td>
        <td>${await exportReplies(snapshot, replies.get(a.id))}</td></tr>`);
    }
    // 只保留回复本身。旧版本同步过来的 quote 也不得作为原文导出。
    for (const rs of orphans.values()) {
      rows.push(`<tr><td>—</td>${tcCell(rs[0].content.frame)}${hasShot ? '<td class="shot">—</td>' : ''}
        <td class="muted">原批注已删除</td><td>—</td><td>${await exportReplies(snapshot, rs)}</td></tr>`);
    }
    const title = `${versionedName(media)} 批注`;
    const now = new Date();
    const html = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>${esc(title)}</title>
<style>
  body { font: 14px/1.5 -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif; color: #222; margin: 24px; }
  h1 { font-size: 20px; margin: 0 0 4px; }
  .meta, .muted { color: #888; font-size: 12px; }
  .meta { margin-bottom: 16px; }
  table { border-collapse: collapse; width: 100%; }
  th, td { border: 1px solid #d0d0d0; padding: 8px; vertical-align: top; text-align: left; }
  th { background: #f3f4f6; white-space: nowrap; }
  tr { page-break-inside: avoid; }
  .tc { font-family: Menlo, Consolas, monospace; white-space: nowrap; }
  .shot img { max-width: 320px; max-height: 360px; display: block; }
  .text { white-space: pre-wrap; word-break: break-word; }
  .atts img { max-width: 200px; max-height: 200px; margin: 6px 6px 0 0; vertical-align: top; }
  .reply + .reply { margin-top: 8px; padding-top: 8px; border-top: 1px dashed #ddd; }
  @media print { body { margin: 0; } }
</style></head><body>
<h1>${esc(title)}</h1>
<div class="meta">本地文件：${esc(media.name)} · 分享者：${esc(media.ownerName)} · 共 ${roots.length} 条批注 · ${esc(snapshot.me)} 导出于 ${now.getFullYear()}-${fmtTime(now.getTime())}</div>
<table><thead><tr><th>#</th>${hasTC ? `<th>${media.kind === 'audio' ? '时间' : '时间码'}</th>` : ''}${hasShot ? `<th>${media.kind === 'image' ? '标注' : '截图'}</th>` : ''}<th>批注</th><th>批注人</th><th>回复</th></tr></thead>
<tbody>${rows.join('\n')}</tbody></table>
</body></html>`;
    const stamp = `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}-${pad2(now.getHours())}${pad2(now.getMinutes())}`;
    const filename = `${versionedName(media)}_批注_${stamp}.html`;
    const url = URL.createObjectURL(new Blob([html], { type: 'text/html' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
    toast(`已导出：${filename}`);
  } catch (err) {
    tell(`没有导出成功：${err.message}`);
  } finally {
    exporting = false;
  }
}
