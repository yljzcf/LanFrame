'use strict';

// ---------- 上传 ----------
// “我的分享”旁边的“上传”：选好的文件由程序复制一份到“分享”文件夹，和自己放进去的一样（见 share_upload.go）。
// 一个项目里一次传一个，传的时候再选的接在后面。进度写在“我的分享”下面，换到别的项目也接着传。

const uploads = new Map(); // 项目 -> 正在传的 { files, at, sent, xhr, stopped }

function pickUpload() {
  const input = $('#upload-file');
  input.accept = Object.values(S.formats).flat().map((ext) => `.${ext}`).join(',');
  input.dataset.project = pid;
  input.value = ''; // 不清空的话，再选同一个文件没有反应
  input.click();
}
$('#upload-file').addEventListener('change', (e) => startUpload(e.target.dataset.project, [...e.target.files]));

function uploadText(project = pid) {
  const job = uploads.get(project);
  const file = job?.files[job.at];
  if (!file) return '';
  const many = job.files.length > 1 ? `（${job.at + 1} / ${job.files.length}）` : '';
  return `正在上传 ${file.name} ${file.size ? Math.floor((job.sent / file.size) * 100) : 0}%${many}`;
}
// showUpload 只改进度那几个字。整个列表跟着重画的话，正用键盘选着的那一行会丢掉焦点
function showUpload() {
  const el = $('#up-text');
  if (el) el.textContent = uploadText();
}

async function startUpload(project, files) {
  if (!files.length) return;
  const running = uploads.get(project);
  if (running) {
    running.files.push(...files);
    showUpload();
    return;
  }
  const name = projectName(project) || (S.project?.id === project ? S.project.name : project);
  const job = { files, at: 0, sent: 0, xhr: null, stopped: false };
  const notes = [];
  let saved = 0;
  uploads.set(project, job);
  for (; job.at < job.files.length && !job.stopped; job.at++) {
    const file = job.files[job.at];
    job.sent = 0;
    if (project === pid) { renderVideos(); showUpload(); }
    try {
      const r = await sendFile(project, file, job);
      if (r.had) notes.push(`${file.name}：已经有了${r.name === file.name ? '' : `，就是 ${r.name}`}，没有再存一份`);
      else saved++;
      if (!r.had && r.name !== file.name) notes.push(`${file.name}：存成了 ${r.name}`);
    } catch (e) {
      if (!job.stopped) notes.push(`${file.name}：${e.message}`);
    }
  }
  uploads.delete(project);
  if (project === pid) renderVideos();
  const done = saved ? `已上传 ${saved} 个文件到「${name}」的“分享”文件夹` : '';
  if (job.stopped) toast(done ? `「${name}」已取消上传，已传好的 ${saved} 个文件保留` : `已取消向「${name}」上传`);
  else if (!notes.length) toast(done);
  if (notes.length) {
    const more = notes.length > 6 ? `\n…… 另外还有 ${notes.length - 6} 个` : '';
    tell(`${done ? `${done}。\n\n` : `项目「${name}」\n`}${notes.slice(0, 6).join('\n')}${more}`);
  }
  await refresh();
}

// sendFile 用 XMLHttpRequest：fetch 不报告发送的进度
function sendFile(project, file, job) {
  return new Promise((resolve, reject) => {
    const xhr = job.xhr = new XMLHttpRequest();
    xhr.upload.onprogress = (e) => {
      job.sent = Math.min(e.loaded, file.size);
      if (project === pid) showUpload();
    };
    xhr.onload = () => {
      if (xhr.status === 200) resolve(JSON.parse(xhr.responseText));
      else reject(new Error(readable(xhr.status, xhr.responseText.trim())));
    };
    xhr.onerror = () => reject(new Error('没有传成。可能是原文件刚被改动或移走，也可能是“资产与审片”退出了'));
    xhr.onabort = () => reject(new Error('已取消'));
    xhr.open('POST', inP(`/upload?name=${encodeURIComponent(file.name)}&mtime=${file.lastModified}`, project));
    xhr.setRequestHeader('X-LanFrame', '1');
    xhr.send(file);
  });
}

function stopUpload(project) {
  const job = uploads.get(project);
  if (!job) return;
  job.stopped = true;
  job.xhr?.abort();
}
