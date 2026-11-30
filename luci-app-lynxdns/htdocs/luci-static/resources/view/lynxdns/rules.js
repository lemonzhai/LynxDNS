'use strict';
'require view';
'require view.lynxdns.ui as app';
'require ui';

var apiBase;

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(p) { return apiCall('GET', p, null); }
function apiPost(p, d) { return apiCall('POST', p, d); }
function apiPut(p, d) { return apiCall('PUT', p, d); }
function apiDelete(p) { return apiCall('DELETE', p, null); }

function showToast(msg) { app.toast(msg); }

var ruleTypes = {
	remote: '远程解析',
	domestic: '国内解析',
	redirect: '重定向',
	block: '拦截'
};

var domainFormats = [
	{ prefix: '', label: '精确匹配', example: 'google.com', desc: '精确域名匹配' },
	{ prefix: '.', label: '后缀匹配', example: '.google.com', desc: '匹配域名及所有子域名' },
	{ prefix: '*.', label: '通配符', example: '*.google.com', desc: '通配符匹配' },
	{ prefix: 'regexp:', label: '正则表达式', example: 'regexp:^ads.*\\.com$', desc: '正则表达式匹配' },
	{ prefix: 'keyword:', label: '关键词', example: 'keyword:google', desc: '包含关键词即匹配' }
];

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return apiGet('/rules').catch(function() { return { code: 500 }; });
	},

	render: function(data) {

		var resp = data || {};
		var rawRules = (resp.code === 0 && resp.data) ? resp.data.rules : null;
		var rules = Array.isArray(rawRules) ? rawRules : [];

		var m = E('div', { 'class': 'cbi-map lynxdns-page-rules' });


		var tableContainer = E('div', { 'id': 'rules-table' });
		m.appendChild(tableContainer);

		var addBtn = E('button', {
			'class': 'cbi-button cbi-button-add important',
			'type': 'button'
		}, '添加规则');
		addBtn.addEventListener('click', function() { showRuleModal(null, refreshTable); });
		var search = E('input', { type: 'search', 'class': 'cbi-input-text', 'aria-label': '搜索规则', placeholder: '搜索域名或目标' });
		search.addEventListener('input', renderTable);
		m.insertBefore(E('div', { 'class': 'lynxdns-toolbar' }, [search, addBtn]), tableContainer);

		function refreshTable() {
			apiGet('/rules').then(function(r) {
				if (r.code !== 0) { showToast('加载失败：' + r.message); return; }
				var raw = (r.code === 0 && r.data) ? r.data.rules : null;
				rules = Array.isArray(raw) ? raw : [];
				renderTable();
			});
		}

		function renderTable() {
			while (tableContainer.firstChild) tableContainer.removeChild(tableContainer.firstChild);

			var filtered = rules.filter(function(rule) { return (rule.domain + ' ' + (rule.target || '')).toLowerCase().indexOf(search.value.trim().toLowerCase()) >= 0; });
			if (filtered.length === 0) {
				tableContainer.appendChild(E('div', { 'class': 'lynxdns-empty', 'role': 'status' },
					'暂无规则'));
				return;
			}

			var table = E('table', { 'class': 'table', 'style': 'width:100%' });
			var thead = E('thead', {}, [
				E('tr', {}, [
					E('th', { 'style': 'width:5%' }, '#'),
					E('th', { 'style': 'width:11%' }, '类型'),
					E('th', { 'style': 'width:37%' }, '域名'),
					E('th', { 'style': 'width:21%' }, '目标'),
					E('th', { 'style': 'width:8%;text-align:center' }, '启用'),
					E('th', { 'style': 'width:18%' }, '操作')
				])
			]);
			table.appendChild(thead);

			var colWidths = ['5%', '11%', '37%', '21%', '8%', '18%'];
			thead.querySelectorAll('th').forEach(function(th, i) {
				th.style.width = colWidths[i];
			});

			var tbody = E('tbody');
			filtered.forEach(function(rule, idx) {
				var typeLabel = ruleTypes[rule.type] || rule.type;
				var editBtn = E('button', {
					'class': 'cbi-button cbi-button-edit',
					'type': 'button',
					'style': 'margin-right:4px;font-size:11px;padding:2px 6px'
				}, '编辑');
				editBtn.addEventListener('click', function() { showRuleModal(rule, refreshTable); });

				var deleteBtn = E('button', {
					'class': 'cbi-button cbi-button-remove',
					'type': 'button',
					'style': 'margin-right:4px;font-size:11px;padding:2px 6px'
				}, '删除');
				deleteBtn.addEventListener('click', function(ev) {
					ev.preventDefault();
					ev.stopPropagation();
					if (confirm('确定要删除此规则吗？')) {
						apiCall('DELETE', '/rule?id=' + rule.id).then(function(resp) { if (resp.code === 0) { refreshTable(); showToast('已删除'); } else showToast('删除失败：' + resp.message); });
					}
				});

				var tr = E('tr', {}, [
					E('td', {}, String(idx + 1)),
					E('td', { 'class': 'type-cell' }, E('span', {
						'style': 'background:' + getTypeColor(rule.type) + ';color:#fff'
					}, typeLabel)),
					E('td', { 'class': 'word-break' }, rule.domain),
					E('td', {}, rule.target || '-'),
					E('td', { 'class': 'center' }, createInlineToggle(rule)),
					E('td', {}, [editBtn, deleteBtn])
				]);
				tbody.appendChild(tr);
			});
			table.appendChild(tbody);
			tableContainer.appendChild(table);
		}

		function createInlineToggle(rule) {
			var cb = E('input', { 'type': 'checkbox', 'class': 'cbi-input-checkbox', 'aria-label': '启用规则 ' + rule.domain });
			if (rule.enabled) cb.checked = true;
			cb.addEventListener('change', function() {
				var previousEnabled = rule.enabled;
				rule.enabled = cb.checked;
				cb.disabled = true;
				apiPut('/rule?id=' + rule.id, { enabled: cb.checked }).then(function(r) {
					cb.disabled = false;
					if (r.code !== 0) {
						rule.enabled = previousEnabled; cb.checked = previousEnabled;
						showToast('切换失败：' + (r.message || ''));
					}
				});
			});
			return cb;
		}

		function getTypeColor(type) {
			switch (type) {
				case 'remote': return '#2196F3';
				case 'domestic': return '#4CAF50';
				case 'redirect': return '#FF9800';
				case 'block': return '#f44336';
				default: return '#999';
			}
		}

		function showRuleModal(rule, onSave) {
			var isEdit = !!rule;
			var modal = E('div', { 'class': 'lynxdns-modal-overlay' });

			var form = E('div', { 'class': 'lynxdns-modal-content' }, [
				E('h3', { 'class': 'lynxdns-modal-title' }, isEdit ? '编辑规则' : '添加规则')
			]);

			var typeSelect = E('select', { 'class': 'cbi-input-select', 'style': 'width:100%' });
			Object.keys(ruleTypes).forEach(function(t) {
				var opt = E('option', { 'value': t }, ruleTypes[t]);
				if (rule && rule.type === t) opt.selected = true;
				typeSelect.appendChild(opt);
			});
			form.appendChild(E('div', { 'class': 'cbi-value' }, [
				E('label', { 'class': 'cbi-value-title' }, '规则类型'),
				E('div', { 'class': 'cbi-value-field' }, [typeSelect])
			]));

			var domainRow = E('div', { 'class': 'cbi-value' });
			domainRow.appendChild(E('label', { 'class': 'cbi-value-title' }, '域名'));

			var domainFieldDiv = E('div', { 'class': 'cbi-value-field' });

			var formatSelect = E('select', {
				'class': 'cbi-input-select', 'aria-label': '匹配方式',
				'style': 'width:100%;margin-bottom:8px'
			});
			domainFormats.forEach(function(f) {
				var opt = E('option', { 'value': f.prefix }, f.label);
				if (rule && rule.domain && rule.domain.indexOf(f.prefix) === 0 && f.prefix) {
					opt.selected = true;
				} else if (rule && rule.domain && !rule.domain.startsWith('.') && !rule.domain.startsWith('*.') &&
						   !rule.domain.startsWith('regexp:') && !rule.domain.startsWith('keyword:') && f.prefix === '') {
					opt.selected = true;
				}
				formatSelect.appendChild(opt);
			});
			domainFieldDiv.appendChild(formatSelect);

			var domainInput = E('input', {
				'type': 'text', 'class': 'cbi-input-text',
				'value': rule ? rule.domain : '', 'required': true, 'aria-label': '域名',
				'placeholder': '例如 google.com',
				'style': 'width:100%'
			});
			domainFieldDiv.appendChild(domainInput);


			domainRow.appendChild(domainFieldDiv);
			form.appendChild(domainRow);

			formatSelect.addEventListener('change', function() {
				var prefix = formatSelect.value;
				var example = '';
				domainFormats.forEach(function(f) {
					if (f.prefix === prefix) example = f.example;
				});
				domainInput.placeholder = '例如 ' + example;
			});

			var targetInput = E('input', {
				'type': 'text', 'class': 'cbi-input-text',
				'value': rule ? rule.target : '',
				'placeholder': '192.0.2.1',
				'style': 'width:100%'
			});
			var targetRow = E('div', { 'class': 'cbi-value', 'id': 'target-row' }, [
				E('label', { 'class': 'cbi-value-title' }, '目标地址'),
				E('div', { 'class': 'cbi-value-field' }, [targetInput])
			]);
			targetRow.style.display = (rule && rule.type === 'redirect') ? '' : 'none';
			targetInput.disabled = !(rule && rule.type === 'redirect');
			targetInput.required = true;
			form.appendChild(targetRow);

			typeSelect.addEventListener('change', function() {
				targetRow.style.display = (typeSelect.value === 'redirect') ? '' : 'none';
				targetInput.disabled = typeSelect.value !== 'redirect';
			});

			var enabledCb = E('input', { 'type': 'checkbox', 'class': 'cbi-input-checkbox' });
			if (!rule || rule.enabled) enabledCb.checked = true;
			form.appendChild(E('div', { 'class': 'cbi-value' }, [
				E('label', { 'class': 'cbi-value-title' }, '启用'),
				E('div', { 'class': 'cbi-value-field' }, [enabledCb])
			]));

			var btnRow = E('div', { 'class': 'lynxdns-modal-btn-row' });

			var cancelBtn = E('button', { 'class': 'cbi-button lynxdns-modal-btn-cancel', 'type': 'button' }, '取消');
			cancelBtn.addEventListener('click', function() { close(); });
			btnRow.appendChild(cancelBtn);

			var saveBtn = E('button', { 'class': 'cbi-button cbi-button-save', 'type': 'button' }, '保存');
			saveBtn.addEventListener('click', function() {
				if (!app.validate(form)) return;
				var rawDomain = domainInput.value.trim();
				if (!rawDomain) {
					showToast('域名不能为空。');
					return;
				}
				var prefix = formatSelect.value;
				var finalDomain = rawDomain;
				if (prefix && rawDomain.indexOf(prefix) !== 0) {
					finalDomain = prefix + rawDomain;
				}
				var ruleData = {
					type: typeSelect.value,
					domain: finalDomain,
					target: typeSelect.value === 'redirect' ? targetInput.value.trim() : '',
					enabled: enabledCb.checked
				};

				var promise;
				if (isEdit) {
					promise = apiPut('/rule?id=' + rule.id, ruleData);
				} else {
					promise = apiPost('/rules', ruleData);
				}

				promise.then(function(r) {
					if (r.code === 0) {
						close();
						onSave();
						showToast(isEdit ? '规则已更新。' : '规则已添加。');
					} else {
						showToast('操作失败：' + (r.message || '未知错误'));
					}
				});
			});
			btnRow.appendChild(saveBtn);
			form.appendChild(btnRow);
			modal.appendChild(form);
			document.body.appendChild(modal);
			var close = app.dialog(modal, form);
			form.addEventListener('keydown', function(ev) { if (ev.key === 'Enter' && ev.target.tagName === 'INPUT') { ev.preventDefault(); if (!saveBtn.disabled) saveBtn.click(); } });
		}

		renderTable();
		if (resp.code !== 0) app.block(m, '无法加载规则，请刷新后重试');
		return app.mount(m, '自定义规则');
	},
	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
