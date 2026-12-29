'use strict';

// ---------- 草稿 ----------
// 只保留在当前标签页的会话中。切换文件、刷新后可以继续，正常关页由浏览器清理。
// 不同标签页的 sessionStorage 相互独立。存不下时只留在内存，持续显示风险。
const draftMem = new Map();
const draftKey = (project, kind, id) => `draft:${project}:${kind}:${id}`;

function storedKeys(storage, prefix) {
  const keys = [];
  for (let i = 0; i < storage.length; i++) {
    const key = storage.key(i);
    if (key?.startsWith(prefix)) keys.push(key);
  }
  return keys;
}

// 旧版草稿只迁移一次。会话存储不可用或本页已另有内容时，不能删掉原件。
function migrateDrafts() {
  let count = 0, pending = 0;
  try {
    for (const key of storedKeys(localStorage, 'draft:')) {
      const raw = localStorage.getItem(key);
      if (!raw) continue;
      try {
        const here = sessionStorage.getItem(key);
        if (!here || here === raw) {
          sessionStorage.setItem(key, raw);
          if (sessionStorage.getItem(key) === raw && localStorage.getItem(key) === raw) {
            localStorage.removeItem(key);
            count++;
            continue;
          }
        }
      } catch { /* 仍可尝试迁移下一份较小的草稿 */ }
      pending++;
    }
  } catch { /* 浏览器禁止访问旧存储 */ }
  const moved = count ? `已将 ${count} 份旧草稿转入本标签页，请在关页前发布或另存。` : '';
  return moved + (pending ? `另有 ${pending} 份旧草稿暂未转入，原件已保留。请在新标签页中重试。` : '');
}
let draftNotice = migrateDrafts();

function draftKeys(prefix) {
  const keys = [...draftMem.keys()].filter((k) => k.startsWith(prefix));
  try { keys.push(...storedKeys(sessionStorage, prefix)); } catch { /* 只有内存里的 */ }
  return [...new Set(keys)];
}

function draftRaw(key) {
  try { return draftMem.get(key) ?? sessionStorage.getItem(key); } catch { return draftMem.get(key); }
}

function readDraft(key) {
  try { return JSON.parse(draftRaw(key) || 'null'); } catch { return null; }
}

function saveDraft(key, data) {
  const raw = JSON.stringify(data);
  try {
    if (sessionStorage.getItem(key) !== raw) sessionStorage.setItem(key, raw);
    draftMem.delete(key);
  } catch { draftMem.set(key, raw); }
  $('#draft-warning').hidden = !draftMem.size;
  return !draftMem.has(key);
}

function dropDraft(key, keepImages = false) {
  if (!keepImages) {
    const d = readDraft(key);
    for (const name of d?.attachments || d?.atts || []) releaseDraftImage(name);
  }
  draftMem.delete(key);
  draftShots.delete(key);
  replyDrafts.delete(key);
  try { sessionStorage.removeItem(key); } catch { /* 没有写权限 */ }
  $('#draft-warning').hidden = !draftMem.size;
}

// 发送完成前可能已经切换到另一条回复。只清除这次提交时的内容。
function clearSentDraft(key, sent) {
  if (draftRaw(key) === sent) dropDraft(key);
}

// 附图只在提交时上传。小图可在刷新时从会话恢复，大图不转成超长字符串，避免占满存储并挤掉文字。
const draftFiles = new Map();
const localImage = (name) => name?.startsWith('draft-image:');
function fileDataURL(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.onerror = () => reject(new Error('图片读取失败，请重新添加'));
    reader.readAsDataURL(file);
  });
}

async function stageImage(file) {
  if (file.size > IMAGE_MAX) throw new Error('图片不能超过 30 MB');
  if (!/^image\/(png|jpeg|gif|webp)$/.test(file.type)) throw new Error('只支持 PNG、JPG、GIF、WebP 图片');
  const key = `draft-image:${Date.now()}-${Math.random().toString(36).slice(2)}`;
  if (file.size <= (3 << 20)) {
    const data = await fileDataURL(file);
    try { sessionStorage.setItem(key, data); return key; } catch { /* 存不下就只留在内存 */ }
  }
  const url = URL.createObjectURL(file);
  draftFiles.set(key, file);
  draftMem.set(key, url);
  $('#draft-warning').hidden = false;
  return key;
}

function draftImage(name) {
  if (draftFiles.has(name)) return draftFiles.get(name);
  const data = draftRaw(name);
  if (!data) return null;
  const [prefix, bytes] = data.split(',');
  const binary = atob(bytes);
  const raw = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) raw[i] = binary.charCodeAt(i);
  return new Blob([raw], { type: prefix.slice(5, -7) });
}

function releaseDraftImage(name) {
  if (!localImage(name)) return;
  if (draftFiles.delete(name)) URL.revokeObjectURL(draftMem.get(name));
  draftMem.delete(name);
  try { sessionStorage.removeItem(name); } catch { /* 只有内存里的 */ }
  $('#draft-warning').hidden = !draftMem.size;
}

// 截图只留在内存里。收起再打开还用原来那张，最多留最近六份。
const draftShots = new Map();
function remember(map, key, value, max) {
  map.delete(key);
  map.set(key, value);
  if (map.size > max) map.delete(map.keys().next().value);
}

// keepDrafts 把正在写的也存一份，刷新后可以接着写。定时调用，离开网页时再存一次
function keepDrafts() {
  if (editor && !editor.submitted) storeEditor(editor);
  if (replyDraft && !replyDraft.sending) storeReply(replyDraft);
}
window.addEventListener('pagehide', keepDrafts);

// 手头正写着东西、正在上传时，刷新、关网页之前让浏览器问一句。程序自己要刷新的（reloadPage）不用再问
let leaving = false;
const writing = () => !!((editor && editorWritten(editor)) || (replyDraft && draftWritten(replyDraft)) || draftMem.size);
window.addEventListener('beforeunload', (e) => {
  if (leaving || !(writing() || uploads.size)) return;
  e.preventDefault();
  e.returnValue = ''; // 有的浏览器只认这一句
});

// stashAll 把正在写的批注和回复都收成草稿。正在提交、收不了时返回 false
function stashAll() {
  if (!canLeaveEditor()) return false;
  if (replyDraft?.sending) { toast('回复正在发送，请稍候'); return false; }
  stashEditor();
  stashReply();
  renderComments();
  return true;
}

function reloadPage() {
  if (uploads.size) return;
  keepDrafts();
  leaving = true;
  location.reload();
}
