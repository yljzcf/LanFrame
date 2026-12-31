'use strict';

$('#btn-help').onclick = () => S?.project && openHelp();
$('#btn-bug').onclick = () => S?.me && openBug();
$('#btn-settings').onclick = () => S?.project && openSetup();

$('#tour').addEventListener('click', onTourClick);
$('#help').addEventListener('click', onHelpClick);

// 按 Esc 一次只收起一层，从最上面的开始。每一项是：开着没有，怎么收。
// 焦点在回复框、搜索框里时先收它们，不连带收起正在写的批注
const escapeLayers = [
  [() => dialog, () => closeDialog()],
  [() => modalKind, dismissModal],
  [() => !$('#help').hidden, closeHelp],
  [() => tabMenuFor, () => { const from = $('#tabs .open'); closeTabMenu(); from?.focus(); }],
  [() => tour?.topic, closeTour],
  [() => !mentionPop.el.hidden, closeMention],
  [() => textInput, removeTextInput],
  [() => document.activeElement === searchBox, () => { resetSearch(); renderVideos(); }],
  [() => document.activeElement?.closest?.('.reply-box'), closeReply],
  [() => editor, () => stashEditor()],
  [() => replyDraft, closeReply],
];
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || composing(e)) return;
  const layer = escapeLayers.find(([open]) => open());
  if (!layer) return;
  e.preventDefault();
  e.stopPropagation(); // 下面那层自己的按键处理不再收到，免得一次关掉两层
  layer[1]();
}, true);

parseLink();
refresh();
setInterval(() => { keepDrafts(); refresh(); }, 2000);
