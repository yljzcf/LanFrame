'use strict';

// 只在浏览器中选择系统。Mac 压缩包包含两种架构，不能用 UA 里的 Intel 判断芯片。
function guidePlatform(nav) {
  const ua = nav.userAgent || '';
  const platform = nav.userAgentData?.platform || nav.platform || '';
  if (nav.userAgentData?.mobile || /Android|iPhone|iPad|iPod|Windows Phone/i.test(ua)
    || (/Mac/i.test(platform + ua) && nav.maxTouchPoints > 1)) return 'mobile';
  if (/^Win/i.test(platform) || /Windows NT/i.test(ua)) return 'windows';
  if (/^Mac/i.test(platform) || /Macintosh/i.test(ua)) return 'mac';
  return '';
}

function showSystem(os) {
  const mobile = os === 'mobile';
  document.getElementById('install').hidden = mobile;
  document.getElementById('resume').hidden = mobile;
  document.getElementById('mobile').hidden = !mobile;
  for (const system of ['mac', 'windows']) {
    const hide = !!os && os !== system;
    document.getElementById(system).hidden = hide;
    document.getElementById(system + '-help').hidden = hide;
  }
  const swap = document.getElementById('switch-os');
  swap.hidden = !os || mobile;
  swap.textContent = os === 'mac' ? '改选 Windows 版' : '改选 Mac 版';
  swap.onclick = () => showSystem(os === 'mac' ? 'windows' : 'mac');
}

async function copyInstallPrompt() {
  const input = document.getElementById('prompt');
  const status = document.getElementById('copy-status');
  let copied = false;
  try {
    await navigator.clipboard.writeText(input.value);
    copied = true;
  } catch {
    // 局域网 HTTP 页面通常没有 Clipboard API。选中输入框，保留手动复制的退路。
    input.focus();
    input.select();
    try { copied = document.execCommand('copy'); } catch { /* 保持选中 */ }
  }
  status.hidden = false;
  status.textContent = copied ? '已复制，粘贴给电脑上的 AI 助手即可。' : '已选中提示词，请用系统的复制命令复制。';
}

// 分享数据只经片段转到接收方的 localhost。安装提示词和状态查询都不包含这些内容。
function showGuide() {
  const get = (id) => document.getElementById(id);
  const os = guidePlatform(navigator);
  const p = new URLSearchParams(location.hash.slice(1));
  const invite = p.get('c');
  const shared = p.get('v');
  const project = (p.get('n') || '').slice(0, 40);
  const sender = get('sender').textContent || '同事';
  const { appPort, port } = get('guide').dataset;
  const fragment = invite ? { c: invite, n: project } : shared
    ? { v: shared, o: p.get('o') || '', n: project, p: p.get('p') || '' } : null;
  const localURL = (number) => `http://localhost:${number}/${fragment ? '#' + new URLSearchParams(fragment) : ''}`;
  const open = get('open-app');
  open.href = localURL(Number(appPort) || port);
  if (invite) {
    get('headline').textContent = `${sender} 邀请你加入${project ? '「' + project + '」' : '审片项目'}`;
    get('context').textContent = '打开应用后会自动填入验证码。核对项目和本机共享文件夹后再加入。';
    open.textContent = '加入项目';
  } else if (shared) {
    const kind = p.get('k') === 'image' ? '一张图片' : p.get('k') === 'audio' ? '一段音频' : '一个视频';
    get('headline').textContent = `${sender} 分享了${kind}`;
    get('context').textContent = `${project ? '来自项目「' + project + '」。' : ''}还没加入项目时，请向分享者索取邀请链接。`;
    open.textContent = '打开文件';
  }
  showSystem(os);
  get('prompt-full').textContent = get('prompt').value;
  get('copy').onclick = copyInstallPrompt;
  get('prompt').onclick = (e) => e.target.select();
  if (!fragment || os === 'mobile') return;

  // 原页面保留邀请，首次启动应用并允许本地网络后转回相同的项目或文件。
  if (Number(appPort)) {
    location.replace(open.href);
    return;
  }
  const next = get('next');
  next.textContent = '启动应用后回到本页。10 分钟内检测到应用会自动跳转，也可以手动打开。';
  const deadline = Date.now() + 10 * 60 * 1000;
  let busy = false;
  const check = async () => {
    if (busy) return;
    if (Date.now() >= deadline) {
      stop();
      next.textContent = `自动检测已结束。请先启动应用，再点“${open.textContent}”。`;
      return;
    }
    if (document.hidden) return;
    busy = true;
    const controller = globalThis.AbortController ? new AbortController() : null;
    const timeout = controller && setTimeout(() => controller.abort(), 5000);
    try {
      const result = await fetch('/guide/status', { cache: 'no-store', referrerPolicy: 'no-referrer', signal: controller?.signal });
      if (!result.ok) return;
      const { port } = await result.json();
      if (!document.hidden && Date.now() < deadline && Number.isInteger(port) && port > 0 && port <= 65535) {
        stop();
        open.href = localURL(port);
        location.replace(open.href);
      }
    } catch { /* 分享者暂时离线，保留手动入口 */ }
    finally { if (timeout) clearTimeout(timeout); busy = false; }
  };
  const timer = setInterval(check, 3000);
  function stop() {
    clearInterval(timer);
    document.removeEventListener('visibilitychange', check);
  }
  document.addEventListener('visibilitychange', check);
}

showGuide();
