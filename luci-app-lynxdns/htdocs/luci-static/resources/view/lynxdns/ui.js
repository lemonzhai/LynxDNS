'use strict';
'require baseclass';

var serial = 0;
var pending = {};
var themeCleanup;
var currentTheme = 'light';

function labelFields(root) {
	root.querySelectorAll('.cbi-value').forEach(function(row) {
		var label = row.querySelector('.cbi-value-title');
		if (!label) return;
		var fields = row.querySelectorAll('input:not([type="hidden"]), select, textarea');
		fields.forEach(function(field, index) {
			if (!field.id) field.id = 'lynxdns-field-' + (++serial);
			if (index === 0) label.htmlFor = field.id;
			if (!field.getAttribute('aria-label') && !field.labels.length)
				field.setAttribute('aria-label', label.textContent.trim() + (fields.length > 1 ? ' ' + (index + 1) : ''));
		});
	});
}

function notify(message, error) {
	document.querySelectorAll('.lynxdns-toast').forEach(function(el) { el.remove(); });
	var failed = error === true || /失败|无法|无效|错误|不能为空|无权限|超时|拒绝/.test(message);
	var toast = E('div', { 'class': 'lynxdns-toast' + (failed ? ' is-error' : ''),
		'role': failed ? 'alert' : 'status', 'aria-live': failed ? 'assertive' : 'polite' }, [
		E('span', {}, message), E('button', { 'type': 'button', 'aria-label': '关闭提示',
			'click': function() { toast.remove(); } }, '×')
	]);
	toast.dataset.lynxdnsTheme = currentTheme;
	document.body.appendChild(toast);
	if (!failed) window.setTimeout(function() { toast.remove(); }, 4500);
}

function clearInvalid(ev) {
	if (!ev.target.matches('input, select, textarea')) return;
	ev.target.removeAttribute('aria-invalid');
	ev.target.classList.remove('cbi-input-invalid');
}

return baseclass.extend({
	recordBadge: function(label, state) {
		return E('span', { 'class': 'lynxdns-record-badge', 'data-state': state || 'neutral' }, label);
	},

	toast: notify,

	request: function(base, method, path, data) {
		var key = method + path + JSON.stringify(data || null);
		if (pending[key]) return pending[key];
		var button = document.activeElement;
		if (!button || button.tagName !== 'BUTTON') button = null;
		if (button && button.dataset.lynxdnsSaving) button = null;
		if (button && method !== 'GET') { button.disabled = true; button.setAttribute('aria-busy', 'true'); }
		var request = new Promise(function(resolve) {
			var xhr = new XMLHttpRequest();
			if (method !== 'GET') path += (path.indexOf('?') >= 0 ? '&' : '?') + 'token=' + encodeURIComponent(L.env.token);
			xhr.open(method, base + path, true);
			xhr.timeout = 15000;
			if (method !== 'GET') xhr.setRequestHeader('X-CSRF-Token', L.env.token);
			if (data) xhr.setRequestHeader('Content-Type', 'application/json');
			xhr.onload = function() {
				var result;
				try { result = JSON.parse(xhr.responseText); } catch (e) {
					result = { code: xhr.status || 502, message: xhr.status === 403 ? '登录已失效或无操作权限' : '服务响应无效' };
				}
				resolve(result && typeof result.code === 'number' ? result : { code: 502, message: '服务响应无效' });
			};
			xhr.onerror = function() { resolve({ code: 503, message: '无法连接服务' }); };
			xhr.ontimeout = function() { resolve({ code: 408, message: '请求超时，请重试' }); };
			xhr.onabort = function() { resolve({ code: 499, message: '请求已取消' }); };
			xhr.send(data ? JSON.stringify(data) : null);
		});
		pending[key] = request.then(function(result) {
			delete pending[key];
			if (button && button.isConnected) { button.disabled = false; button.removeAttribute('aria-busy'); }
			return result;
		});
		return pending[key];
	},

	mount: function(root, title) {
		var stylesheet = document.getElementById('lynxdns-style');
		if (!stylesheet) {
			stylesheet = E('link', { 'id': 'lynxdns-style', 'rel': 'stylesheet', 'href': '/luci-static/lynxdns.css' });
			document.head.appendChild(stylesheet);
		}
		root.classList.add('lynxdns-app');
		root.setAttribute('role', 'region');
		root.setAttribute('aria-label', title);

		var media = window.matchMedia('(prefers-color-scheme: dark)');
		// Read the host's rendered surface first: Argon may force light mode
		// while the browser/OS prefers dark. Never change host classes or styles.
		function applyTheme() {
			var host = [document.body, document.documentElement, document.getElementById('mainmenu')];
			var mode = document.body.getAttribute('theme');
			var detected = mode === 'light' || mode === 'dark' ? mode : null;
			for (var i = 0; i < host.length; i++) {
				if (detected) break;
				if (!host[i]) continue;
				var color = getComputedStyle(host[i]).backgroundColor.match(/[\d.]+/g);
				if (!color || color.length < 3 || (color.length > 3 && +color[3] < 0.5)) continue;
				detected = (+color[0] * 299 + +color[1] * 587 + +color[2] * 114) / 1000 < 128 ? 'dark' : 'light';
				break;
			}
			currentTheme = detected || (/dark/.test(document.documentElement.className + ' ' + document.body.className) || media.matches ? 'dark' : 'light');
			root.dataset.lynxdnsTheme = currentTheme;
			document.querySelectorAll('.lynxdns-modal-overlay,.lynxdns-toast').forEach(function(el) { el.dataset.lynxdnsTheme = currentTheme; });
		}
		function scheduleTheme() { window.requestAnimationFrame(applyTheme); }
		if (themeCleanup) themeCleanup();
		media.addEventListener('change', scheduleTheme);
		var hostObserver = new MutationObserver(scheduleTheme);
		[document.documentElement, document.body].forEach(function(el) {
			hostObserver.observe(el, { attributes: true, attributeFilter: ['class', 'style', 'theme', 'data-theme', 'data-bs-theme', 'data-darkmode'] });
		});
		hostObserver.observe(document.head, { childList: true, subtree: true, attributes: true, attributeFilter: ['href', 'media', 'disabled'] });
		window.addEventListener('load', scheduleTheme);
		window.addEventListener('pageshow', scheduleTheme);
		themeCleanup = function() { media.removeEventListener('change', scheduleTheme); hostObserver.disconnect(); window.removeEventListener('load', scheduleTheme); window.removeEventListener('pageshow', scheduleTheme); };
		applyTheme();
		if (root.lynxdnsSave) {
			var save = E('button', { type: 'button', 'class': 'cbi-button cbi-button-apply', click: function(ev) {
				if (save.disabled || root.dataset.blocked) return;
				save.disabled = true; save.dataset.lynxdnsSaving = 'true'; save.setAttribute('aria-busy', 'true');
				Promise.resolve().then(function() { return root.lynxdnsSave(ev); })
					.catch(function(err) { notify('保存失败：' + err.message, true); })
					.finally(function() { save.disabled = false; delete save.dataset.lynxdnsSaving; save.removeAttribute('aria-busy'); });
			} }, '保存并应用');
			if (root.dataset.blocked) save.disabled = true;
			root.appendChild(E('div', { 'class': 'lynxdns-actions' }, [save, E('button', { type: 'button', 'class': 'cbi-button', click: function() { window.location.reload(); } }, '重置')]));
		}
		labelFields(root);
		root.querySelectorAll('input[type="number"]').forEach(function(field) { field.required = true; });
		var labels = new MutationObserver(function() { labelFields(root); });
		labels.observe(root, { childList: true, subtree: true });
		root.addEventListener('input', clearInvalid);
		return root;
	},

	validate: function(root) {
		root = root || document.querySelector('.lynxdns-app');
		if (!root || root.dataset.blocked) return false;
		var invalid = Array.prototype.find.call(root.querySelectorAll('input, select, textarea'), function(field) {
			return !field.disabled && field.type !== 'hidden' && !field.checkValidity();
		});
		if (invalid) {
			invalid.setAttribute('aria-invalid', 'true');
			invalid.classList.add('cbi-input-invalid');
			invalid.reportValidity();
			invalid.focus();
			return false;
		}
		return true;
	},

	block: function(root, message) {
		root.dataset.blocked = 'true';
		root.appendChild(E('div', { 'class': 'lynxdns-notice is-error', 'role': 'alert' }, message || '无法加载配置，请刷新后重试'));
		root.querySelectorAll('input, select, button').forEach(function(el) { el.disabled = true; });
	},

	dialog: function(modal, form) {
		modal.dataset.lynxdnsTheme = currentTheme;
		var previous = document.activeElement;
		form.setAttribute('role', 'dialog'); form.setAttribute('aria-modal', 'true');
		var title = form.querySelector('h3'); title.id = 'lynxdns-dialog-title'; form.setAttribute('aria-labelledby', title.id);
		labelFields(form);
		form.addEventListener('input', clearInvalid);
		function close() { modal.remove(); if (previous && previous.isConnected) previous.focus(); }
		modal.addEventListener('keydown', function(ev) {
			if (ev.key === 'Escape') { ev.preventDefault(); close(); }
			if (ev.key !== 'Tab') return;
			var fields = form.querySelectorAll('input:not([disabled]),select:not([disabled]),button:not([disabled])');
			var visible = Array.prototype.filter.call(fields, function(el) { return el.getClientRects().length; });
			var first = visible[0], last = visible[visible.length - 1];
			if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); last.focus(); }
			else if (!ev.shiftKey && document.activeElement === last) { ev.preventDefault(); first.focus(); }
		});
		window.requestAnimationFrame(function() { var input = form.querySelector('input[type="text"]'); if (input) input.focus(); });
		return close;
	}
});
