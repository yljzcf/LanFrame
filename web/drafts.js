'use strict';

// ---------- 草稿 ----------
// 没发布的批注和回复存在浏览器里：收起来、刷新、关掉网页都还在，再点“批注”“回复”“修改”接着写。
// 一份草稿一个键，按项目和文件分开（回复、修改按那一条分开），几个标签页各写各的，不会互相盖掉。
// 浏览器存不了时（隐私模式、存满了）留在内存里，只在这次打开网页期间有效。

const draftMem = new Map(); // 没能存进浏览器的
const draftKey = (project, kind, id) => `draft:${project}:${kind}:${id}`;

// saveDraft 返回有没有真的存进浏览器
function saveDraft(key, d) {
  const text = JSON.stringify(d);
  try {
    if (localStorage.getItem(key) !== text) localStorage.setItem(key, text);
    draftMem.delete(key);
    return true;
  } catch {
    draftMem.set(key, text);
    return false;
  }
}

function readDraft(key) {
  try {
    const text = draftMem.get(key) ?? localStorage.getItem(key);
    return text ? JSON.parse(text) : null;
  } catch {
    return null;
  }
}

function dropDraft(key) {
  draftMem.delete(key);
  draftShots.delete(key);
  replyDrafts.delete(key);
  try { localStorage.removeItem(key); } catch { /* 本来就没存进去 */ }
}

function draftKeys(prefix) {
  const keys = [...draftMem.keys()];
  try {
    for (let i = 0; i < localStorage.length; i++) keys.push(localStorage.key(i));
  } catch { /* 只有内存里的 */ }
  return keys.filter((k) => k.startsWith(prefix));
}

// 下面两样只留在内存里，各留最近的一些：
// draftShots 是打开编辑器时截好的画面，收起再打开还用原来那张；draftFiles 是附图的原文件，按上传后的名字找
const draftShots = new Map();
const draftFiles = new Map();
function remember(map, key, value, max) {
  map.delete(key);
  map.set(key, value);
  if (map.size > max) map.delete(map.keys().next().value);
}

// keepDrafts 把正在写的也存一份，浏览器突然关掉、崩溃了也不会丢。定时调用，离开网页时再存一次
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
  keepDrafts();
  leaving = true;
  location.reload();
}
