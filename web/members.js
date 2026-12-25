'use strict';

// ---------- 成员 ----------

function openPeople() {
  openModal('people', `<h2>成员</h2>
    <p class="muted">项目「${esc(S.project.name)}」里的人，一台电脑就是一个人，绿点表示在线。同事打开程序、加入这个项目后会自动出现。</p>
    <div id="people-list" class="people-list"></div>
    <div id="outsiders"></div>
    <div class="section">
      <div class="section-title">按 IP 添加电脑 <span class="hint">（同事过一会儿还没出现，比如不在同一网段）</span></div>
      <div class="add-peer"><input type="text" id="ap-addr" placeholder="对方电脑的 IP，例如 192.168.1.20">${btn('plus', '添加', 'class="primary" id="ap-ok" title="按 IP 添加电脑"')}</div>
      <p class="muted">你的地址：${myAddrs()}</p>
    </div>
    <div class="modal-actions"><span class="error" id="ap-err"></span>${btn('x', '关闭', 'id="ap-close"')}</div>`);
  $('#ap-close').onclick = closeModal;
  const ok = async () => {
    try {
      const r = await post('/api/peers', { addr: $('#ap-addr').value });
      $('#ap-addr').value = '';
      $('#ap-err').textContent = '';
      lastListKey = '';
      await refresh();
      toast(`已添加：${r.name}`);
    } catch (e) {
      $('#ap-err').textContent = e.message;
    }
  };
  $('#ap-ok').onclick = ok;
  $('#ap-addr').addEventListener('keydown', (e) => { if (e.key === 'Enter') ok(); });
  $('#people-list').onclick = (e) => {
    const peer = e.target.closest('[data-files]')?.dataset.files;
    if (peer) { openFiles(peer, ''); return; }
    const id = e.target.closest('[data-rm]')?.dataset.rm;
    if (id) removePerson(id);
  };
  renderPeopleList();
}

// removePerson 把离线的人从成员列表里移除。确认窗口会盖住成员窗口，确认或取消后再打开成员窗口。
async function removePerson(id) {
  const name = personName(id);
  const ok = await askConfirm('移除成员', `从成员列表里移除「${name}」？\n\n写过的批注不受影响。对方再上线时，会自动回到列表里。`, '移除', 'x');
  let err = '';
  if (ok) {
    try {
      await post(inP('/people/remove'), { id });
      lastListKey = '';
      await refresh();
    } catch (e) {
      err = e.message;
    }
  }
  openPeople();
  if (err) $('#ap-err').textContent = err;
  else if (ok) toast(`已移除「${name}」`);
}

function renderPeopleList() {
  const box = $('#people-list');
  if (!box) return;
  const row = (p, me) => {
    const info = [];
    if (me) info.push('本机');
    else if (p.online) info.push(p.addr ? p.addr.replace(/:\d+$/, '') : '', '在线');
    else info.push(p.lastSeen ? `最后在线 ${fmtAgo(p.lastSeen)}` : '只在批注里出现过');
    if (p.version) info.push(p.version);
    const browse = !me && p.online && S.peers.some((peer) => peer.id === p.id && peer.files)
      ? btn('folder', '浏览文件', `class="mini" data-files="${esc(p.id)}" title="浏览和备份此成员共享目录里的文件"`) : '';
    const rm = me || p.online ? '' : btn('x', '移除', `class="mini" data-rm="${esc(p.id)}" title="从成员列表里移除，比如离职的同事、不再用的电脑；对方再上线时会自动回来"`);
    return `<div class="person"><span class="dot ${me || p.online ? 'on' : ''}"></span>
      <b>${esc(me ? nameOf(S.me.id) : personName(p.id, p.name))}</b>${p.id === S.project.info?.lead ? '<span class="tag lead">负责人</span>' : ''}<span class="muted p-code">${esc(p.code)}</span>
      <span class="muted p-info">${esc(info.filter(Boolean).join(' · '))}</span>${browse}${rm}</div>`;
  };
  const html = row({ ...S.me, version: S.version }, true) + (S.people || []).map((p) => row(p, false)).join('');
  if (box.dataset.html !== html) {
    box.innerHTML = html;
    box.dataset.html = html;
  }
  // 附近开着程序、不在这个项目里的：同事没出现时，看得出他是没开程序，还是没加入（或者输错了码）
  const out = S.project.outsiders || [];
  const near = out.length ? `<p class="muted">附近还有 ${out.length} 台电脑开着程序，但不在这个项目里：${out.map((d) => `<span title="设备码 ${esc(d.code)}，${esc(d.addr.replace(/:\d+$/, ''))}${d.version ? `，${esc(d.version)}` : ''}">${esc(d.name || '还没起名')}</span>`).join('、')}。是同事的话，请他用这个项目的验证码加入。</p>` : '';
  if ($('#outsiders').innerHTML !== near) $('#outsiders').innerHTML = near;
}

$('#btn-people').onclick = () => S?.project && openPeople();
