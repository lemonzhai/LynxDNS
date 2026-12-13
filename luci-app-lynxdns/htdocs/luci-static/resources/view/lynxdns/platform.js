'use strict';
'require view';
'require ui';
'require view.lynxdns.ui as app';

function platformURL() {
 return L.url('admin', 'services', 'lynxdns', 'api');
}

function section(title, children) {
 return E('section', { 'class': 'cbi-section' }, [
  E('div', { 'class': 'lynxdns-platform-heading' }, E('h3', {}, title)),
  E('div', { 'class': 'lynxdns-platform-content' }, Array.isArray(children) ? children.filter(Boolean) : children)
 ]);
}

function footer(button) {
 return E('div', { 'class': 'lynxdns-platform-actions lynxdns-platform-end' }, button);
}

function statusItem(label) {
 return E('div', { 'class': 'lynxdns-platform-status-item' }, [
  E('dt', {}, label), E('dd')
 ]);
}

function consoleEntry(data, settings) {
 if (!settings) return { hint: _('无法读取控制台监听设置。') };
 var web = settings.web, addr = web.interface ? (data.web_listen_ip || web.addr) : web.addr;
 var host = addr.includes(':') ? '[' + addr + ']' : addr;
 var secure = !!(web.tls_cert && web.tls_key);
 var initial = settings.console_password_state === 'initial';
 var url = new URL((secure ? 'https://' : 'http://') + host + ':' + web.port + '/');
 host = url.hostname;
 if (!data.running) return { hint: _('启动服务后可打开控制台。') };
 if (!data.web_ready) return { hint: _('控制台尚未就绪，请检查监听设置。') };
 var loopback = host === '[::1]' || host.startsWith('127.') || /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]+\]$/.test(host);
 if (loopback || (initial && web.proxy_https)) {
  if (data.web_bridge_ready && (!(secure || web.proxy_https) || window.location.protocol === 'https:')) return { href: L.url('admin', 'services', 'lynxdns', 'console'),
   unencrypted: window.location.protocol === 'http:',
   hint: web.interface && loopback
    ? _('管理接口暂无私有 IPv4 地址，当前通过 LuCI 打开。')
    : '' };
  if (secure || web.proxy_https) return { hint: initial
   ? _('请通过 HTTPS 打开本页进行首次登录，或在下方设置控制台密码。')
   : _('当前配置请通过现有 HTTPS 入口打开控制台。') };
  return { hint: _('LuCI 控制台入口未就绪，请检查运行日志。') };
 }
 if (host === '0.0.0.0' || host === '[::]' || host === '[::ffff:0:0]')
  return { hint: _('请指定控制台的管理网 IP 或本机地址。') };
 if (initial && secure && window.location.protocol !== 'https:')
  return { hint: _('请通过 HTTPS 打开本页进行首次设置，或在下方设置控制台密码。') };
 if (initial && !data.web_bridge_ready) return { hint: _('首次设置入口未就绪，请检查 LynxDNS 服务状态。') };
 return { href: url.href, setup: initial, unencrypted: url.protocol === 'http:' };
}

function input(label, value, type, required) {
 var ctl = E('input', { 'class': 'cbi-input-text', 'type': type || 'text', 'value': value });
 ctl.required = !!required;
 if (type === 'number') { ctl.min = 1; ctl.max = 65535; }
 return { el: ctl, row: E('label', { 'class': 'lynxdns-platform-field' }, [E('span', {}, label), ctl]) };
}

return view.extend({
 load: function () { return app.request(platformURL(), 'GET', '/platform'); },
 render: function (result) {
  if (!result || result.code !== 0 || !result.data)
   return E('div', { 'class': 'alert-message error', 'role': 'alert' }, result && result.message || _('无法读取服务状态'));
  if (!document.getElementById('lynxdns-platform-style')) {
   document.head.appendChild(E('link', { 'id': 'lynxdns-platform-style', 'rel': 'stylesheet', 'href': '/luci-static/lynxdns.css' }));
  }

  var d = result.data, cfg = d.settings;
  var actions = [], fields = [], pending = false, fetching = false;
  var save, listenNote, passwordNote, initialNote, root, previousRunning;
  var modeSelect, accessStatus;
  var watch = 0, retryTimer, serviceMessage = '';
  var progress = { start: _('正在启动服务…'), stop: _('正在停止服务…'), restart: _('正在重启服务…') };

  function notify(message, error) {
   ui.addNotification(null, E('p', {}, message), error ? 'error' : 'info');
  }

  async function watchService(name, id, deadline) {
   var seen = false;
   while (root.isConnected && id === watch) {
    // Keep a previous action's in-flight status request out of the new watch.
    var r = await app.request(platformURL(), 'GET', '/platform?status_only=1&watch=' + id);
    if (!root.isConnected || id !== watch) return;
    if (r && (r.code === 401 || r.code === 403)) {
     serviceMessage = r.message || _('登录已失效或无权查看服务状态。');
     return;
    }
    if (r && r.code === 0 && r.data) {
     seen = true;
     fetching = false;
     Object.assign(d, r.data);
     d.web_bridge_ready = r.data.web_bridge_ready === true;
     var dnsDisabled = cfg && cfg.server.enabled === false;
     var settled = name === 'stop' ? !d.running && !d.boot && !d.dns_ready && !d.web_ready
      : d.running && (dnsDisabled || d.dns_ready) && d.web_ready && (name !== 'start' || d.boot);
     if (settled) serviceMessage = '';
     syncRuntime();
     if (settled) return;
    }
    if (!deadline || Date.now() >= deadline) {
     if (deadline) serviceMessage = !seen ? _('暂时无法读取服务状态，正在重试。')
      : name === 'stop' ? _('服务尚未完全停止，仍在检查。') : _('服务尚未完全就绪，仍在检查。');
     retryTimer = window.setTimeout(function retry() {
      if (!root.isConnected || id !== watch) return;
      if (document.hidden) { retryTimer = window.setTimeout(retry, 5000); return; }
      watchService(name, id).finally(syncRuntime);
     }, 5000);
     return;
    }
    await new Promise(function (resolve) { window.setTimeout(resolve, 750); });
   }
  }

  async function act(button, action, data, refresh) {
   if (pending || button.disabled) return;
   var restoreFocus = document.activeElement === button;
   pending = true;
   var id = ++watch;
   window.clearTimeout(retryTimer);
   fetching = !!progress[action];
   serviceMessage = progress[action] || '';
   syncRuntime();
   button.dataset.lynxdnsSaving = 'true';
   button.setAttribute('aria-busy', 'true');
   try {
    var r = await app.request(platformURL(), 'POST', '/platform', Object.assign({ action: action }, data || {}));
    if (!r || r.code !== 0) {
     serviceMessage = '';
     notify(r && r.message || _('操作失败'), true);
     return;
    }
    if (progress[action]) await watchService(action, id, Date.now() + 12000);
    else if (refresh) window.location.reload();
    else notify(_('已提交回滚'));
   } catch (err) {
    serviceMessage = '';
    notify(err.message || _('操作失败'), true);
   } finally {
    pending = fetching = false;
    delete button.dataset.lynxdnsSaving;
    button.removeAttribute('aria-busy');
    syncRuntime();
    if (restoreFocus && (document.activeElement === button || document.activeElement === document.body)) {
     (button.isConnected ? button : d.running ? restart : start).focus({ preventScroll: true });
    }
   }
  }
  function button(label, kind, type) {
   var control = E('button', { 'class': 'btn cbi-button cbi-button-' + kind, 'type': type || 'button' }, label);
   actions.push(control);
   return control;
  }
  function action(label, name, kind, confirm, refresh) {
   var control = button(label, kind);
   control.addEventListener('click', function () {
    if (!pending && (!confirm || window.confirm(confirm))) act(control, name, null, refresh !== false);
   });
   return control;
  }

  var restart = action(_('重启服务'), 'restart', 'neutral', _('重启期间 DNS 会短暂中断。继续？'));
  var stop = action(_('停止服务'), 'stop', 'negative', _('停止后 LynxDNS 将不再提供 DNS 解析，也不会在设备开机时自动启动。继续？'));
  var start = action(_('启动服务'), 'start', 'apply');
  var lifecycle = E('div', { 'class': 'lynxdns-platform-actions' });
  var consoleLink = E('a', { 'class': 'btn cbi-button cbi-button-action', 'target': '_blank', 'rel': 'noopener noreferrer',
   'aria-label': _('打开 LynxDNS 控制台（在新标签页打开）') }, _('打开 LynxDNS 控制台'));
  var setup = button(_('初始化控制台'), 'action');
  var setupHref, setupPending = false;
  setup.addEventListener('click', async function () {
   if (!setupHref || setupPending) return;
   var href = setupHref;
   var tab = window.open('about:blank', '_blank');
   if (!tab) { notify(_('无法打开新标签页，请允许弹出窗口后重试。'), true); return; }
   tab.opener = null;
   setupPending = true;
   setup.disabled = true;
   setup.setAttribute('aria-busy', 'true');
   try {
    var result = await app.request(platformURL(), 'POST', '/platform', { action: 'console_setup' });
    var ticket = result && result.code === 0 && result.data && result.data.ticket;
    if (typeof ticket !== 'string' || !/^[a-f0-9]{64}$/.test(ticket))
     throw new Error(result && result.message || _('无法建立首次设置会话。'));
    var url = new URL(href);
    // Fragments do not travel in HTTP requests or referrers; the console
    // removes this one immediately and redeems it with a same-origin POST.
    url.hash = 'setup=' + ticket;
    if (!tab.closed) tab.location.replace(url.href);
   } catch (err) {
    if (!tab.closed) tab.close();
    notify(err.message || _('无法建立首次设置会话。'), true);
   } finally {
    setupPending = false;
    setup.removeAttribute('aria-busy');
    syncRuntime();
   }
  });
  var toolbar = E('div', { 'class': 'lynxdns-platform-toolbar' }, lifecycle);
  var statusNote = E('p', { 'class': 'lynxdns-platform-note', 'role': 'status' });
  var statuses = E('dl', { 'class': 'lynxdns-platform-status', 'aria-live': 'polite' }, [
   statusItem(_('服务进程')), statusItem(_('DNS')), statusItem(_('控制台')), statusItem(_('开机启动'))
  ]);
  var values = statuses.querySelectorAll('dd');
  var nodes = [section(_('服务状态'), [statusNote, statuses, toolbar])];

  function syncRuntime() {
   var dnsDisabled = cfg && cfg.server.enabled === false;
   var readiness = d.running ? 'warning' : 'inactive';
   var states = [
    [d.running ? _('运行中') : _('已停止'), d.running ? 'ready' : 'inactive'],
    [dnsDisabled ? _('已禁用') : d.dns_ready ? _('已就绪') : _('未就绪'), dnsDisabled ? 'inactive' : d.dns_ready ? 'ready' : readiness],
    [d.web_ready ? _('已就绪') : _('未就绪'), d.web_ready ? 'ready' : readiness],
    [d.boot ? _('已启用') : _('已禁用'), d.boot ? 'ready' : 'inactive']
   ];
   states.forEach(function (state, index) {
    var dd = values[index];
    if (dd.textContent !== state[0]) dd.textContent = state[0];
    dd.dataset.state = state[1];
   });
   if (previousRunning !== d.running) {
    lifecycle.replaceChildren.apply(lifecycle, d.running ? [restart, stop] : [start]);
    previousRunning = d.running;
   }
   var entry = consoleEntry(d, cfg);
   var message = serviceMessage || entry.hint || '';
   statusNote.hidden = !message;
   if (statusNote.textContent !== message) statusNote.textContent = message;
   setupHref = entry.setup && !fetching ? entry.href : null;
   if (setupHref) {
    if (entry.unencrypted) setup.title = _('HTTP 连接未加密，请仅在可信管理网内使用。');
    else setup.removeAttribute('title');
    if (!toolbar.contains(setup)) toolbar.appendChild(setup);
   } else setup.remove();
   if (entry.href && !entry.setup && !fetching) {
    consoleLink.href = entry.href;
    if (entry.unencrypted) consoleLink.title = _('HTTP 连接未加密，请仅在可信管理网内使用。');
    else consoleLink.removeAttribute('title');
    if (!toolbar.contains(consoleLink)) toolbar.appendChild(consoleLink);
   } else consoleLink.remove();
   actions.forEach(function (control) { control.disabled = pending || (control === save && d.running) || (control === setup && setupPending); });
   fields.forEach(function (item) { item.el.disabled = pending || d.running; });
   if (listenNote) listenNote.hidden = !d.running;
   passwordNote.hidden = !d.running;
   initialNote.hidden = !cfg || cfg.console_password_state !== 'initial';
   if (modeSelect) {
    modeSelect.disabled = pending;
    var access = d.dns_access;
    accessStatus.textContent = access.error || (access.mode !== 'off' && access.active !== access.mode
     ? _('已保存，等待 LynxDNS 和接入规则就绪。') : '');
    accessStatus.hidden = !accessStatus.textContent;
   }
  }

  if (cfg) {
   var dnsAddr = input(_('DNS 地址'), cfg.server.listen_addr, 'text', true);
   var dnsPort = input(_('DNS 端口'), cfg.server.listen_port, 'number', true);
   var webPort = input(_('控制台端口'), cfg.web.port, 'number', true);
   save = button(_('保存监听设置'), 'apply', 'submit');
   fields = [dnsAddr, dnsPort, webPort];
   listenNote = E('p', { 'class': 'lynxdns-platform-note' }, _('编辑监听设置前请先停止服务。'));
   var form = E('form', { 'class': 'lynxdns-platform-form' }, [
    listenNote,
    E('div', { 'class': 'lynxdns-platform-fields' }, fields.map(function (item) { return item.row; })),
    footer(save)
   ].filter(Boolean));
   form.addEventListener('submit', function (ev) {
    ev.preventDefault();
    act(save, 'save', { settings: {
     server: { enabled: cfg.server.enabled, listen_addr: dnsAddr.el.value, listen_port: Number(dnsPort.el.value) },
     web_port: Number(webPort.el.value)
    } }, true);
   });
   nodes.push(section(_('监听设置'), form));
  } else if (d.settings_error) {
   nodes.push(E('p', { 'class': 'alert-message error', 'role': 'alert' }, d.settings_error));
  }

  if (d.dns_access) {
   var modes = [
    ['off', _('关闭（默认）'), _('使用路由器现有的 DNS 接入方式。')],
    ['dnsmasq', _('作为 dnsmasq 的上游'), _('由 dnsmasq 接收请求并处理内网域名，其余查询转给 LynxDNS。')],
    ['redirect', _('重定向 LAN 的 53 端口'), _('将经过路由器的 LAN UDP 和 TCP 53 端口请求直接交给 LynxDNS。')]
   ];
   modeSelect = E('select', { 'class': 'cbi-input-select', 'aria-describedby': 'lynxdns-dns-access-hint' },
    modes.map(function (mode) { return E('option', { 'value': mode[0] }, mode[1]); }));
   modeSelect.value = d.dns_access.mode || 'off';
   if (!modeSelect.value) modeSelect.value = 'off';
   var accessHint = E('p', { 'id': 'lynxdns-dns-access-hint', 'class': 'lynxdns-platform-note' });
   function updateAccessHint() { accessHint.textContent = modes[modeSelect.selectedIndex][2]; }
   modeSelect.addEventListener('change', updateAccessHint);
   updateAccessHint();
   accessStatus = E('p', { 'class': 'lynxdns-platform-note', 'role': 'status' });
   var accessSave = button(_('应用 DNS 接入方式'), 'apply', 'submit');
   var accessForm = E('form', { 'class': 'lynxdns-platform-form' }, [
    E('label', { 'class': 'lynxdns-platform-field' }, [E('span', {}, _('接入方式')), modeSelect]),
    accessHint, accessStatus, footer(accessSave)
   ]);
   accessForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    act(accessSave, 'dns_access', { mode: modeSelect.value }, true);
   });
   nodes.push(section(_('DNS 接入方式'), accessForm));
  }

  var password = E('input', {
   'id': 'lynxdns-platform-password', 'class': 'cbi-input-text', 'type': 'password',
   'required': '', 'autocomplete': 'new-password', 'maxlength': '128',
   'aria-describedby': 'lynxdns-platform-password-default'
  });
  var passwordField = E('div', { 'class': 'lynxdns-platform-field' }, [
   E('div', { 'class': 'lynxdns-platform-field-heading' }, [
    E('label', { 'for': 'lynxdns-platform-password' }, _('控制台管理员密码')),
    E('span', { 'id': 'lynxdns-platform-password-default' }, [
     _('默认账号：'), E('code', {}, 'root'), ' · ', _('初始密码：'), E('code', {}, 'admin'), ' ', _('（仅首次设置时有效）')
    ])
   ]),
   password
  ]);
  var setPw = button(_('设置密码'), 'apply', 'submit');
  passwordNote = E('p', { 'class': 'lynxdns-platform-note' }, _('设置密码会重启 LynxDNS 并注销现有会话。'));
  initialNote = E('p', { 'class': 'lynxdns-platform-note' }, _('首次使用须设置控制台密码。'));
  var credentialError = cfg && cfg.console_password_state === 'unavailable'
   ? E('p', { 'class': 'lynxdns-platform-note', 'role': 'alert' }, _('控制台凭据无法读取，请重设密码。')) : null;
  var pwForm = E('form', { 'class': 'lynxdns-platform-form' }, [
   E('div', { 'class': 'lynxdns-platform-fields' }, passwordField),
   initialNote,
   passwordNote,
   footer(setPw)
  ].filter(Boolean));
  pwForm.addEventListener('submit', function (ev) {
   ev.preventDefault();
   if (pending || setPw.disabled) return;
   var value = password.value; password.value = '';
   act(setPw, 'password', { password: value }, true);
  });
  nodes.push(section(_('控制台登录'), [credentialError, pwForm]));

  if (d.update) {
   var phases = {
    queued: _('等待执行'), downloading: _('下载并验签'), validating: _('预检配置'), backing_up: _('备份旧版本'),
    switching: _('切换并重启'), checking: _('健康检查'), restoring: _('正在回滚'), success: _('完成'),
    failed: _('失败'), rolled_back: _('旧版本已恢复'), recovery_failed: _('回滚未成功')
   };
   var rollback = action(_('回滚到旧版'), 'rollback', 'negative', _('回滚会重启 LynxDNS，DNS 可能短暂中断。继续？'), false);
   nodes.push(section(_('内核升级恢复'), [
    E('p', { 'class': 'lynxdns-platform-note' }, [d.update.version, phases[d.update.phase] || d.update.phase, d.update.message].filter(Boolean).join(' · ')),
    footer(rollback)
   ]));
  }
  root = E('div', { 'class': 'cbi-map lynxdns-platform' }, nodes);
  syncRuntime();
  if (cfg && cfg.console_password_state === 'initial') {
   async function refreshCredential() {
    if (!root.isConnected) { window.removeEventListener('focus', refreshCredential); return; }
    if (pending) return;
    try {
     var result = await app.request(platformURL(), 'GET', '/platform');
     var settings = result && result.data && result.data.settings;
     if (!root.isConnected || !settings || !settings.console_password_state) return;
     cfg.console_password_state = settings.console_password_state;
     syncRuntime();
     if (cfg.console_password_state !== 'initial') window.removeEventListener('focus', refreshCredential);
    } catch (err) { /* The next focus or page reload can retry. */ }
   }
   window.addEventListener('focus', refreshCredential);
  }
  return root;
 },
 handleSaveApply: null, handleSave: null, handleReset: null
});
