'use strict';
'require view';
'require view.lynxdns.ui as app';

var apiBase;
var domesticList, remoteList, defaultSelect, bootstrapList;

function showToast(msg) { app.toast(msg); }

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(p) { return apiCall('GET', p, null); }
function apiPatch(p, d) { return apiCall('PATCH', p, d); }

var protocols = ['DoH', 'DoT', 'UDP', 'TCP'];
var presets = {
	domestic: [
		['阿里公共 DNS', 'https://dns.alidns.com/dns-query', 'tls://dns.alidns.com:853', 'udp://223.5.5.5:53', 'tcp://223.5.5.5:53'],
		['腾讯 DNSPod', 'https://doh.pub/dns-query', 'tls://dot.pub:853', 'udp://119.29.29.29:53', 'tcp://119.29.29.29:53']
	],
	remote: [
		['Cloudflare', 'https://cloudflare-dns.com/dns-query', 'tls://one.one.one.one:853', 'udp://1.1.1.1:53', 'tcp://1.1.1.1:53'],
		['Google DNS', 'https://dns.google/dns-query', 'tls://dns.google:853', 'udp://8.8.8.8:53', 'tcp://8.8.8.8:53']
	]
};

function addressInfo(value, udpOnly) {
	var explicit = value.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\//);
	var protocol = explicit ? explicit[1] : 'udp';
	var labels = { https: 'DoH', tls: 'DoT', udp: 'UDP', tcp: 'TCP' };
	if (!Object.prototype.hasOwnProperty.call(labels, protocol) || (udpOnly && protocol !== 'udp'))
		return { message: udpOnly ? '引导 DNS 仅支持 UDP 地址' : '仅支持 UDP、TCP、DoT（tls://）或 DoH（https://）' };

	try {
		var u = new URL(explicit ? value : 'udp://' + value);
		if (/\s|\\|#/.test(value) || !u.hostname || u.username || u.password || u.port === '0' ||
			(protocol !== 'https' && (u.pathname || u.search))) throw new Error('address');
		var key = protocol === 'https' ? u.href : protocol + '://' + u.hostname.toLowerCase() + ':' + (u.port || (protocol === 'tls' ? '853' : '53'));
		return { key: key, label: labels[protocol] };
	} catch (err) {
		return { message: '请输入有效的服务器地址和端口' };
	}
}

function createDnsList(items, group, name) {
	var providers = presets[group];
	var rows = E('div', { 'class': 'lynxdns-dns-rows' });
	var notice = E('div', { 'class': 'lynxdns-dns-notice', role: 'status' });
	var picker;
	if (providers) {
		var options = [E('option', { value: '', disabled: '', selected: '' }, '选择模板或自定义'), E('option', { value: 'custom' }, '自定义')];
		protocols.forEach(function(protocol, i) {
			options.push(E('optgroup', { label: protocol }, providers.map(function(provider) {
				return E('option', { value: provider[i + 1] }, provider[0] + ' · ' + protocol);
			})));
		});
		picker = E('select', { 'class': 'cbi-input-select', 'aria-label': name + ' 模板' }, options);
	}

	var addBtn = E('button', {
		'class': 'cbi-button cbi-button-add', type: 'button', 'aria-label': '添加' + name
	}, '添加');
	var toolbar = E('div', { 'class': 'lynxdns-dns-tools' }, picker ? [picker, addBtn] : [addBtn]);
	var container = E('div', { 'class': 'lynxdns-dns-list' }, [rows, toolbar, notice]);
	function allInputs() { return Array.from(rows.querySelectorAll('input')); }
	function labelRows() {
		Array.from(rows.children).forEach(function(row, i) {
			row.querySelector('input').setAttribute('aria-label', name + ' 地址 ' + (i + 1));
			row.querySelector('button').setAttribute('aria-label', '移除' + name + ' 地址 ' + (i + 1));
		});
	}
	function renderItem(addr, focus) {
		var input = E('input', {
			type: 'text', 'class': 'cbi-input-text', value: addr, required: '',
			placeholder: group === 'bootstrap' ? 'udp://223.5.5.5:53' : '例如 https://dns.example.com/dns-query',
			spellcheck: 'false', autocapitalize: 'off', autocomplete: 'off'
		});
		var protocol = E('span', { 'class': 'lynxdns-dns-protocol', 'aria-hidden': 'true' });
		function updateProtocol() {
			protocol.textContent = addressInfo(input.value.trim(), group === 'bootstrap').label || '—';
		}
		input.addEventListener('input', function() {
			allInputs().forEach(function(field) { field.setCustomValidity(''); });
			notice.textContent = '';
			updateProtocol();
		});
		var remove = E('button', {
			'class': 'cbi-button cbi-button-remove', type: 'button', title: '移除'
		}, '×');
		var row = E('div', { 'class': 'lynxdns-dns-row' }, [protocol, input, remove]);
		remove.addEventListener('click', function() {
			var next = row.nextElementSibling || row.previousElementSibling;
			row.remove();
			allInputs().forEach(function(field) { field.setCustomValidity(''); });
			labelRows();
			notice.textContent = '';
			(next ? next.querySelector('input') : picker || addBtn).focus();
		});
		rows.appendChild(row);
		updateProtocol();
		if (focus) { labelRows(); input.focus(); }
	}

	(Array.isArray(items) ? items : []).forEach(function(addr) { if (addr) renderItem(addr, false); });
	labelRows();
	if (picker) {
		addBtn.disabled = !picker.value;
		picker.addEventListener('change', function() { addBtn.disabled = !picker.value; notice.textContent = ''; });
	}
	addBtn.addEventListener('click', function() {
		var value = picker ? picker.value : 'custom';
		if (!value) return;
		if (value !== 'custom') {
			var key = addressInfo(value, false).key;
			var existing = allInputs().find(function(input) { return addressInfo(input.value.trim(), false).key === key; });
			if (existing) {
				notice.textContent = '此服务器已在列表中';
				existing.focus();
				return;
			}
		}
		notice.textContent = '';
		renderItem(value === 'custom' ? '' : value, true);
		if (picker) { picker.value = ''; addBtn.disabled = true; }
	});

	container.validate = function() {
		var seen = new Set();
		allInputs().forEach(function(input) {
			var value = input.value.trim();
			var info = addressInfo(value, group === 'bootstrap');
			input.setCustomValidity(!value ? '请输入服务器地址，或移除空白项' : info.message || (seen.has(info.key) ? '此服务器已在列表中' : ''));
			if (info.key) seen.add(info.key);
		});
	};
	container.getValues = function() { return allInputs().map(function(input) { return input.value.trim(); }); };
	return container;
}

function listSection(items, group, name, title) {
	var list = createDnsList(items, group, name);
	var section = E('fieldset', { 'class': 'cbi-section lynxdns-dns-section' }, [E('legend', {}, title), list]);
	return { list: list, section: section };
}

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return apiGet('/config').catch(function() { return { code: 500 }; });
	},

	render: function(data) {

		var config = (data && data.code === 0) ? (data.data || {}) : {};
		var dns = config.dns || {};

		var m = E('div', { 'class': 'cbi-map lynxdns-page-dns' });

		var domestic = listSection(dns.domestic, 'domestic', '国内 DNS', '国内 DNS 服务器');
		var remote = listSection(dns.remote, 'remote', '远程 DNS', '远程 DNS 服务器');
		domesticList = domestic.list;
		remoteList = remote.list;
		m.append(domestic.section, remote.section);

		defaultSelect = E('select', { 'class': 'cbi-input-select', 'aria-label': '默认 DNS 服务器' }, [
			E('option', { 'value': 'domestic' }, '国内 DNS'),
			E('option', { 'value': 'remote' }, '远程 DNS')
		]);
		defaultSelect.value = (dns.default === 'remote') ? 'remote' : 'domestic';
		var defaultSection = E('fieldset', { 'class': 'cbi-section lynxdns-dns-section' }, [
			E('legend', {}, '默认 DNS'), E('div', { 'class': 'lynxdns-dns-default' }, defaultSelect)
		]);
		m.appendChild(defaultSection);

		var bootstrap = listSection(dns.bootstrap, 'bootstrap', '引导 DNS', '引导 DNS（UDP）');
		bootstrapList = bootstrap.list;
		var bootstrapNote = E('p', {
			id: 'lynxdns-bootstrap-note', 'class': 'lynxdns-dns-description'
		}, '用于查询上游 DNS 服务器的 IP。当前版本未使用此设置，可留空。');
		bootstrap.section.setAttribute('aria-describedby', bootstrapNote.id);
		bootstrapList.before(bootstrapNote);
		m.appendChild(bootstrap.section);

		if (!data || data.code !== 0) app.block(m);
		m.lynxdnsSave = this.saveSettings.bind(this);
		return app.mount(m, 'DNS 服务器');
	},

	saveSettings: function(ev) {
		[domesticList, remoteList, bootstrapList].forEach(function(list) { list.validate(); });
		if (!app.validate()) return Promise.resolve();
		var patchData = {
			dns: {
				domestic: domesticList.getValues(),
				remote: remoteList.getValues(),
				default: defaultSelect.value,
				bootstrap: bootstrapList.getValues()
			}
		};
		return apiPatch('/config', patchData).then(function(resp) {
			if (resp.code === 0) {
				showToast('已保存');
			} else {
				showToast('保存失败：' + (resp.message || '未知错误'));
			}
		});
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
