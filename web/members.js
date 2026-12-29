'use strict';

// ---------- 成员 ----------

function openPeople() {
  openModal('people', `<h2>成员</h2>
    <div class="row pp-invite"><span class="muted">把邀请链接发给同事，他点开就能加入「${esc(S.project.name)}」。也可以告诉他加入码 <code>${esc(S.project.code)}</code></span>${btn('users', '邀请', 'class="primary" id="pp-invite" title="复制邀请链接（含加入码），只发给要加入的人"')}</div>
    <div id="people-list" class="people-list"></div>
    <div id="outsiders"></div>
    <div class="section">
      <div class="section-title">按 IP 连接 <span class="hint">（同事开着程序、过一会儿还没出现时用，比如不在同一个网段）</span></div>
      <div class="add-peer"><input type="text" id="ap-addr" autocomplete="off" spellcheck="false" placeholder="对方电脑的 IP，例如 192.168.1.20" title="同事在自己的“设置”里看得到本机 IP">${btn('share', '连接', 'class="primary" id="ap-ok" title="按 IP 连上对方的电脑"')}</div>
      <p class="muted">你的地址：${myAddrs()}</p>
    </div>
    <div class="modal-actions"><span class="error" id="ap-err"></span>${btn('x', '关闭', 'id="ap-close"')}</div>`);
  $('#ap-close').onclick = closeModal;
  const project = pid;
  $('#pp-invite').onclick = () => shareProject(project);
  const input = $('#ap-addr');
  const err = $('#ap-err');
  const ok = async () => {
    err.textContent = '';
    try {
      const r = await post('/api/peers', { addr: input.value });
      input.value = '';
      lastListKey = '';
      await refresh();
      toast(connected(r), 5000);
    } catch (e) {
      showError(err, e);
    }
  };
  $('#ap-ok').onclick = ok;
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !composing(e)) ok(); });
  $('#people-list').onclick = (e) => {
    const peer = e.target.closest('[data-files]')?.dataset.files;
    if (peer) openFiles(peer, '');
  };
  renderPeopleList();
}

// connected 是按 IP 连上以后的话。连上一台电脑不等于他就在这个项目里，差哪一步要说清楚
function connected(r) {
  const who = r.name ? `「${r.name}」` : '对方';
  const odd = S.mismatch?.find((m) => m.name === r.name && m.version === r.version);
  if (odd) return `已连上${who}的电脑，但版本不能互通。${versionNote(odd, '他的文件和批注')}`;
  return (r.projects || []).some((p) => p.ref === S.project?.linkRef) ? `已连上${who}` : `已连上${who}的电脑，但他还没加入这个项目，把邀请链接发给他就行`;
}

function renderPeopleList() {
  const box = $('#people-list');
  if (!box || heldIn('#people-list')) return;
  const row = (p, me) => {
    const info = [];
    if (me) info.push('本机');
    else if (p.online) info.push(p.addr ? p.addr.replace(/:\d+$/, '') : '', '在线');
    else info.push(p.lastSeen ? `最后在线 ${fmtAgo(p.lastSeen)}` : '只在批注里出现过');
    if (p.version) info.push(p.version);
    const browse = !me && p.online && S.peers.some((peer) => peer.id === p.id && peer.files)
      ? btn('folder', '文件', `class="mini" data-files="${esc(p.id)}" title="看他共享的文件，勾选后备份到你的电脑"`) : '';
    return `<div class="person"><span class="dot ${me || p.online ? 'on' : ''}"></span>
      <b>${esc(me ? nameOf(S.me.id) : personName(p.id, p.name))}</b>${p.id === S.project.info?.lead ? '<span class="tag lead">负责人</span>' : ''}<span class="muted p-code" title="设备码，重名时用来区分">${esc(p.code)}</span>
      <span class="muted p-info">${esc(info.filter(Boolean).join(' · '))}</span>${browse}</div>`;
  };
  const html = row({ ...S.me, version: S.version }, true) + (S.people || []).map((p) => row(p, false)).join('');
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
  renderOutsiders();
}

// renderOutsiders 列出附近开着程序、却不是成员的电脑：版本不能互通的写明该谁更新；其余的是还没加入，
// 或者输错了码。同事没出现时，看得出他是没开程序，还是差哪一步
function renderOutsiders() {
  const odd = S.mismatch || [];
  const out = (S.project.outsiders || []).filter((d) => !odd.some((m) => m.name === d.name && m.version === (d.version || '')));
  const names = out.map((d) => `<span title="设备码 ${esc(d.code)}，${esc(d.addr.replace(/:\d+$/, ''))}${d.version ? `，${esc(d.version)}` : ''}">${esc(d.name || '还没起名')}</span>`);
  const near = odd.map((m) => `<p class="pk-warn">${esc(versionNote(m, '他的文件和批注'))}</p>`).join('')
    + (out.length ? `<p class="muted">附近还有 ${out.length} 台电脑开着程序，但不在这个项目里：${names.join('、')}。要让他们加入，把邀请链接发给他们。</p>` : '');
  if ($('#outsiders').innerHTML !== near) $('#outsiders').innerHTML = near;
}

$('#btn-people').onclick = () => S?.project && openPeople();
