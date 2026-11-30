'use strict';
'require view';
'require view.lynxdns.ui as app';
'require ui';
'require uci';

var apiBase;
var concurrencyInput, idleTimeoutInput, cacheSizeInput, leakModeSelect, logLevelSelect, logFileInput, retentionSelect, queryLevelSelect, cacheLogIntervalInput, logMaxSizeInput;
var savedLeakMode;
var listenAddrInput, listenPortInput, apiAddrInput, apiPortInput, apiSecretInput;

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(p) { return apiCall('GET', p, null); }
function apiPost(p, d) { return apiCall('POST', p, d); }
function apiPatch(p, d) { return apiCall('PATCH', p, d); }
function apiDelete(p) { return apiCall('DELETE', p, null); }

function fieldRow(label, content, description) {
	var children = (typeof content === 'string') ? [E('span', {}, content)] : [content];
	if (description) children.push(E('div', { 'class': 'cbi-value-description' }, description));
	return E('div', { 'class': 'cbi-value' }, [
		E('label', { 'class': 'cbi-value-title' }, label),
		E('div', { 'class': 'cbi-value-field' }, children)
	]);
}

function showToast(msg) { app.toast(msg); }

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return Promise.all([
			uci.load('lynxdns'),
			apiGet('/config').catch(function() { return { code: 500 }; }),
			apiGet('/ws_config').catch(function() { return { code: 500 }; }),
			apiGet('/log_retention').catch(function() { return { code: 500 }; })
		]);
	},

	render: function(data) {

		var config = (data[1] && data[1].code === 0) ? data[1].data : {};
		var wsCfg = (data[2] && data[2].code === 0) ? data[2].data : {};
		var retentionResp = data[3] || {};
		var retention = (retentionResp.code === 0) ? retentionResp.data : null;
		var adv = config.advanced || {};
		var cache = adv.cache || {};
		var leak = adv.leak_protection || {};
		var adFilter = adv.ad_filter || {};
		var log = config.log || {};

		var m = E('div', { 'class': 'cbi-map lynxdns-page-advanced' });

		var section = E('fieldset', { 'class': 'cbi-section' }, [
			E('legend', {}, '性能与防护')
		]);

		var serverConfig = config.server || {};
		var serverFieldset = E('fieldset', { 'class': 'cbi-section', 'style': 'margin-bottom:16px' }, [
			E('legend', {}, 'DNS 服务设置')
		]);
		listenAddrInput = E('input', {
			'type': 'text', 'class': 'cbi-input-text',
			'value': serverConfig.listen_addr || '0.0.0.0'
		});
		serverFieldset.appendChild(fieldRow('监听地址', listenAddrInput));
		listenPortInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': serverConfig.listen_port || 5334,
			'min': '1', 'max': '65535'
		});
		serverFieldset.appendChild(fieldRow('监听端口', listenPortInput));
		m.appendChild(serverFieldset);

		section.appendChild(E('h3', {}, '性能调优'));
		concurrencyInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': adv.concurrency || 3, 'min': '1', 'max': '64'
		});
		section.appendChild(fieldRow('DNS 并发数', concurrencyInput));

		idleTimeoutInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': adv.idle_timeout || 30, 'min': '1', 'max': '300'
		});
		section.appendChild(fieldRow('空闲超时 (秒)', idleTimeoutInput));

		section.appendChild(E('h3', {}, 'DNS 缓存'));
		var cacheEnabledSwitch = E('input', { 'type': 'checkbox', 'id': 'cb-cache' });
		if (cache.enabled !== false) cacheEnabledSwitch.checked = true;
		section.appendChild(fieldRow('启用缓存', cacheEnabledSwitch));

		cacheSizeInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': cache.size || 4096, 'min': '1', 'max': '1000000'
		});
		section.appendChild(fieldRow('缓存容量', cacheSizeInput));

		var lazySwitch = E('input', { 'type': 'checkbox', 'id': 'cb-lazy' });
		if (cache.lazy !== false) lazySwitch.checked = true;
		section.appendChild(fieldRow('惰性缓存', lazySwitch, '可能返回过期数据。'));

		var clearCacheBtn = E('button', {
			'class': 'cbi-button cbi-button-remove',
			'type': 'button'
		}, '清除缓存');
		clearCacheBtn.addEventListener('click', function() {
			if (confirm('确定要清除所有 DNS 缓存吗？')) {
				apiDelete('/dns_cache').then(function(resp) {
					if (resp.code !== 0) { showToast('清除失败：' + resp.message); return; }
					var cleared = (resp.code === 0 && resp.data)
						? resp.data.cleared_entries || 0
						: 0;
					showToast('缓存已清除，共移除 ' + cleared + ' 条记录。');
				});
			}
		});
		section.appendChild(fieldRow('DNS 缓存', clearCacheBtn));

		section.appendChild(E('h3', {}, '广告拦截'));
		var adFilterEnabledSwitch = E('input', { 'type': 'checkbox', 'id': 'cb-adfilter' });
		if (adFilter.enabled !== false) adFilterEnabledSwitch.checked = true;
		section.appendChild(fieldRow('启用广告拦截', adFilterEnabledSwitch));

		section.appendChild(E('h3', {}, 'DNS 防泄漏'));
		savedLeakMode = ['standard', 'strict', 'loose'].indexOf(leak.mode) !== -1 ? leak.mode : 'loose';
		leakModeSelect = E('select', {
			'class': 'cbi-input-select', id: 'lynxdns-leak-mode', 'aria-describedby': 'lynxdns-leak-note'
		}, [
			E('option', { value: 'off' }, '关闭'),
			E('option', { value: 'loose' }, '宽松模式'),
			E('option', { value: 'standard' }, '标准模式'),
			E('option', { value: 'strict' }, '严格模式')
		]);
		leakModeSelect.value = leak.enabled === false ? 'off' : savedLeakMode;
		var modeNotes = {
			off: '不拦截未匹配的域名；这些域名使用默认 DNS。',
			standard: '同时匹配国内和远程分类时优先远程。未匹配规则的公网域名使用远程 DNS。',
			strict: '同时匹配国内和远程分类时优先远程。未匹配规则的公网域名会被拦截（NXDOMAIN），可能导致部分网站打不开。',
			loose: '同时匹配国内和远程分类时优先国内。未匹配规则的域名使用默认 DNS。'
		};
		var modeNote = E('p');
		var modeCondition = E('p');
		var leakDesc = E('div', {
			id: 'lynxdns-leak-note', 'class': 'lynxdns-leak-note', 'aria-live': 'polite', 'aria-atomic': 'true'
		}, [modeNote, modeCondition]);
		function updateLeakNote() {
			var mode = leakModeSelect.value;
			modeNote.textContent = modeNotes[mode];
			modeNote.toggleAttribute('data-warning', mode === 'strict');
			modeCondition.textContent = (mode === 'standard' || mode === 'strict')
				? '国内和远程两组 GeoSite 分类都要有数据，否则未匹配的域名仍用默认 DNS。' : '';
		}
		leakModeSelect.addEventListener('change', updateLeakNote);
		updateLeakNote();
		section.appendChild(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title', 'for': leakModeSelect.id }, '防护模式'),
			E('div', { 'class': 'cbi-value-field' }, [leakModeSelect, leakDesc])
		]));

		var apiFieldset = E('fieldset', { 'class': 'cbi-section', 'style': 'margin-bottom:16px' }, [
			E('legend', {}, 'API 接口设置')
		]);
		var apiCfg = config.api || {};
		apiAddrInput = E('input', {
			'type': 'text', 'class': 'cbi-input-text',
			'value': apiCfg.addr || wsCfg.host || '127.0.0.1'
		});
		apiFieldset.appendChild(fieldRow('API 地址', apiAddrInput));
		apiPortInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': apiCfg.port || wsCfg.port || '5335', 'min': '1', 'max': '65535'
		});
		apiFieldset.appendChild(fieldRow('API 端口', apiPortInput));
		apiSecretInput = E('input', {
			'type': 'password', 'class': 'cbi-input-text',
			'value': ''
		});
		apiFieldset.appendChild(fieldRow('API 密钥', apiSecretInput, '留空保留当前密钥。'));
		m.appendChild(apiFieldset);

		section.appendChild(E('h3', {}, '日志设置'));
		logLevelSelect = E('select', { 'class': 'cbi-input-select' }, [
			E('option', { 'value': 'debug' }, 'Debug（调试）'),
			E('option', { 'value': 'info' }, 'Info（信息）'),
			E('option', { 'value': 'warn' }, 'Warning（警告）'),
			E('option', { 'value': 'error' }, 'Error（错误）')
		]);
		logLevelSelect.value = ['debug', 'info', 'warn', 'error'].indexOf(log.level) >= 0 ? log.level : 'info';
		section.appendChild(fieldRow('日志级别', logLevelSelect));

		queryLevelSelect = E('select', { 'class': 'cbi-input-select' }, [
			E('option', { 'value': 'off' }, '关闭'),
			E('option', { 'value': 'info' }, '信息'),
			E('option', { 'value': 'debug' }, '调试')
		]);
		queryLevelSelect.value = ['off', 'info', 'debug'].indexOf(log.query_level) >= 0 ? log.query_level : 'info';
		section.appendChild(fieldRow('查询日志级别', queryLevelSelect));

		cacheLogIntervalInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': log.cache_log_interval || 0,
			'min': '0', 'max': '3600'
		});
		section.appendChild(fieldRow('缓存命中日志限流 (秒)', cacheLogIntervalInput, '0 表示不限流。'));

		retentionSelect = E('select', { 'class': 'cbi-input-select' }, [
			E('option', { 'value': '3600' }, '1 小时'),
			E('option', { 'value': '21600' }, '6 小时'),
			E('option', { 'value': '43200' }, '12 小时'),
			E('option', { 'value': '86400' }, '1 天'),
			E('option', { 'value': '259200' }, '3 天'),
			E('option', { 'value': '604800' }, '7 天'),
			E('option', { 'value': '2592000' }, '30 天')
		]);
		retentionSelect.value = (retention && retention.seconds) ? String(retention.seconds) : '604800';
		section.appendChild(fieldRow('保存时长', retentionSelect));

		logFileInput = E('input', {
			'type': 'text', 'class': 'cbi-input-text',
			'value': log.file || '/var/log/lynxdns.log',
			'placeholder': '/var/log/lynxdns.log'
		});
		section.appendChild(fieldRow('日志文件路径', logFileInput));

		logMaxSizeInput = E('input', {
			'type': 'number', 'class': 'cbi-input-text',
			'value': log.max_size == null ? 10 : log.max_size,
			'min': '0', 'max': '1024'
		});
		section.appendChild(fieldRow('日志文件大小限制 (MB)', logMaxSizeInput, '0 表示不轮转。'));

		var reloadBtn = E('button', {
			'class': 'cbi-button cbi-button-apply',
			'type': 'button'
		}, '重新加载');
		reloadBtn.addEventListener('click', function() {
			apiCall('POST', '/config_reload').then(function(resp) {
				showToast(resp.code === 0
						? '配置已从文件重新加载。'
						: '重新加载失败: ' + (resp.message || ''));
			});
		});
		section.appendChild(fieldRow('配置重载', reloadBtn));

		m.appendChild(section);

		if (!data[1] || data[1].code !== 0 || retentionResp.code !== 0) app.block(m);
		m.lynxdnsSave = this.saveSettings.bind(this);
		return app.mount(m, '高级设置');
	},

	saveSettings: function(ev) {
		if (!app.validate()) return Promise.resolve();
		var required = [listenAddrInput, listenPortInput, apiAddrInput, apiPortInput, concurrencyInput, idleTimeoutInput, cacheSizeInput, logMaxSizeInput, cacheLogIntervalInput];
		required.forEach(function(field) { field.required = true; });
		if (!app.validate()) return Promise.resolve();
		var patchData = {
			server: {
				listen_addr: listenAddrInput.value,
				listen_port: parseInt(listenPortInput.value) || 5334
			},
			api: {
				addr: apiAddrInput.value,
				port: parseInt(apiPortInput.value) || 5335
			},
			advanced: {
				concurrency: parseInt(concurrencyInput.value) || 3,
				idle_timeout: parseInt(idleTimeoutInput.value) || 30,
				cache: {
					enabled: document.getElementById('cb-cache').checked,
					size: parseInt(cacheSizeInput.value) || 4096,
					lazy: document.getElementById('cb-lazy').checked
				},
				leak_protection: {
					enabled: leakModeSelect.value !== 'off',
					mode: leakModeSelect.value === 'off' ? savedLeakMode : leakModeSelect.value
				},
				ad_filter: {
					enabled: document.getElementById('cb-adfilter').checked
				}
			},
			log: {
				level: logLevelSelect.value,
				file: logFileInput.value || '/var/log/lynxdns.log',
				query_level: queryLevelSelect.value,
				cache_log_interval: parseInt(cacheLogIntervalInput.value) || 0,
				max_size: parseInt(logMaxSizeInput.value)
			}
		};
		if (apiSecretInput.value) patchData.api.secret = apiSecretInput.value;
		return apiPatch('/config', patchData).then(function(resp) {
			if (resp.code === 0) {
				savedLeakMode = patchData.advanced.leak_protection.mode;
				uci.set('lynxdns', 'api', 'addr', apiAddrInput.value);
				uci.set('lynxdns', 'api', 'port', apiPortInput.value);
				return uci.save().then(function() {
					return uci.changes();
				}).then(function(changes) {
					if (changes.lynxdns && changes.lynxdns.length) return uci.apply();
				}).then(function() {
					return apiPost('/log_retention', { seconds: parseInt(retentionSelect.value) });
				}).then(function(retResp) {
					if (retResp.code !== 0) {
						showToast('保存时长更新失败: ' + (retResp.message || ''));
						return;
					}
					showToast('已保存。监听地址、端口或日志路径变更需重启服务。');
				}).catch(function(err) {
					showToast('核心配置已保存，但 UCI 同步或日志设置失败：' + err.message);
				});
			} else {
				showToast('保存失败：' + (resp.message || '未知错误'));
			}
		});
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
