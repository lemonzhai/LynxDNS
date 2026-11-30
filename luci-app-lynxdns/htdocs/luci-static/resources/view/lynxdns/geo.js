'use strict';
'require view';
'require view.lynxdns.ui as app';

var apiBase;
var geoSettings;

function apiGet(path) { return app.request(apiBase, 'GET', path); }
function apiPost(path, data) { return app.request(apiBase, 'POST', path, data); }

function formatBytes(bytes) {
	if (bytes == null || bytes < 0) return '—';
	if (bytes < 1024) return bytes + ' B';
	if (bytes < 1048576) return (bytes / 1024).toFixed(1) + ' KB';
	return (bytes / 1048576).toFixed(1) + ' MB';
}

function formatDate(iso) {
	var date = new Date(iso || '');
	return Number.isFinite(date.getTime()) && date.getFullYear() > 1 ? date.toLocaleString('zh-CN') : '—';
}

var geositePresets = [
	{ label: 'Loyalsoldier (GitHub)', value: 'https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat' },
	{ label: 'Loyalsoldier (jsdelivr)', value: 'https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat' },
	{ label: 'v2fly (GitHub)', value: 'https://github.com/v2fly/domain-list-community/releases/latest/download/dlc.dat' },
	{ label: 'Loyalsoldier (fastly)', value: 'https://fastly.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat' }
];

var geoipPresets = [
	{ label: 'Loyalsoldier (GitHub)', value: 'https://github.com/Loyalsoldier/geoip/releases/latest/download/geoip.dat' },
	{ label: 'Loyalsoldier (jsdelivr)', value: 'https://cdn.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat' },
	{ label: 'v2fly (GitHub)', value: 'https://github.com/v2fly/geoip/releases/latest/download/geoip.dat' },
	{ label: 'Loyalsoldier (fastly)', value: 'https://fastly.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat' }
];

var adFilterPresets = [
	{ label: 'AdGuard SDNS Filter', value: 'https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt' },
	{ label: 'AdGuard SDNS (jsdelivr)', value: 'https://cdn.jsdelivr.net/gh/AdguardTeam/AdguardSDNSFilter@master/Filters/filter.txt' },
	{ label: 'EasyList', value: 'https://easylist-downloads.adblockplus.org/easylist.txt' },
	{ label: 'Anti-AD', value: 'https://anti-ad.net/easylist.txt' }
];

var databases = [
	{ key: 'geosite', id: 'geosite', name: 'GeoSite', title: 'GeoSite 域名库', presets: geositePresets, metric: ['分类', 'categories_count', ' 个'], file: true },
	{ key: 'geoip', id: 'geoip', name: 'GeoIP', title: 'GeoIP 地址库', presets: geoipPresets, metric: ['条目', 'entries_count', ' 条'], file: true },
	{ key: 'ad_filter', id: 'adfilter', name: '广告过滤', title: '广告过滤规则', presets: adFilterPresets, metric: ['规则', 'rule_count', ' 条'] }
];

function section(title, className) {
	return E('fieldset', { 'class': 'cbi-section lynxdns-geo-panel' + (className ? ' ' + className : '') }, E('legend', {}, title));
}

function action(label, click, attrs) {
	return E('button', Object.assign({ 'class': 'cbi-button', type: 'button', click: click }, attrs), label);
}

function field(label, control) {
	return E('div', { 'class': 'lynxdns-geo-field' }, [E('label', { 'for': control.id }, label), control]);
}

function makeBackupEditor(db, values) {
	var list = E('div', { 'class': 'lynxdns-geo-backup-list' });
	function renumber() {
		Array.from(list.children).forEach(function(row, i) {
			var name = db.name + ' 备用地址 ' + (i + 1);
			row.querySelector('input').setAttribute('aria-label', name);
			row.querySelector('button').setAttribute('aria-label', '删除 ' + name);
		});
	}
	function addRow(url, focus) {
		var input = E('input', { type: 'text', 'class': 'cbi-input-text', value: url, placeholder: 'https://…' });
		var remove = action('移除', function() {
			var next = row.nextElementSibling || row.previousElementSibling;
			row.remove();
			renumber();
			(next ? next.querySelector('input') : add).focus();
		}, { 'class': 'cbi-button cbi-button-remove' });
		var row = E('div', { 'class': 'lynxdns-geo-backup-row' }, [input, remove]);
		list.appendChild(row);
		if (focus) { renumber(); input.focus(); }
	}
	var add = action('添加备用源', function() { addRow('', true); }, { 'aria-label': '添加 ' + db.name + ' 备用源' });
	(Array.isArray(values) ? values : []).forEach(function(url) { addRow(url, false); });
	renumber();
	return { list: list, add: add, values: function() {
		return Array.from(list.querySelectorAll('input'), function(input) { return input.value.trim(); }).filter(Boolean);
	} };
}

function makeSourceEditor(db, geo) {
	var url = E('input', { type: 'text', id: db.id + '-url', 'class': 'cbi-input-text',
		'aria-label': db.name + ' 主地址', value: geo[db.key + '_url'] == null ? db.presets[0].value : geo[db.key + '_url'] });
	var preset = E('select', { id: db.id + '-preset', 'class': 'cbi-input-select', 'aria-label': db.name + ' 预设源' }, [
		E('option', { value: '' }, '选择预设源')
	].concat(db.presets.map(function(item) { return E('option', { value: item.value }, item.label); })));
	preset.addEventListener('change', function() {
		if (!preset.value) return;
		url.value = preset.value;
		preset.selectedIndex = 0;
	});
	var backups = makeBackupEditor(db, geo[db.key + '_backup_url']);
	var labelId = db.id + '-source-label';
	return {
		url: url, backups: backups,
		node: E('div', { 'class': 'lynxdns-geo-source', role: 'group', 'aria-labelledby': labelId }, [
			E('strong', { id: labelId }, db.name),
			E('div', { 'class': 'lynxdns-geo-source-row' }, [field('主地址', url), field('预设源', preset), backups.add]),
			backups.list
		])
	};
}

function makeSchedule(geo) {
	var days = [['*', '每天'], ['1-5', '周一至周五'], ['0,6', '周六和周日'], ['1', '周一'], ['2', '周二'],
		['3', '周三'], ['4', '周四'], ['5', '周五'], ['6', '周六'], ['0', '周日']];
	var cron = geo.update_cron || '0 3 * * *';
	var match = cron.match(/^0\s+(\d{1,2})\s+\*\s+\*\s+(\S+)$/);
	var supported = match && Number(match[1]) < 24 && days.some(function(day) { return day[0] === match[2]; });
	var enabled = E('input', { type: 'checkbox', id: 'cb-autoupdate' });
	enabled.checked = geo.auto_update !== false;
	var day = E('select', { 'class': 'cbi-input-select', id: 'lynxdns-geo-day' }, days.map(function(option) {
		return E('option', { value: option[0] }, option[1]);
	}));
	var hour = E('select', { 'class': 'cbi-input-select', id: 'lynxdns-geo-hour' });
	for (var h = 0; h < 24; h++) hour.appendChild(E('option', { value: String(h) }, String(h).padStart(2, '0') + ':00'));
	if (!supported) {
		day.appendChild(E('option', { value: 'custom', disabled: true }, '自定义计划'));
		hour.prepend(E('option', { value: '', disabled: true }, '—'));
	}
	day.value = supported ? match[2] : 'custom';
	hour.value = supported ? String(Number(match[1])) : '';
	var custom = E('code', { 'class': 'lynxdns-geo-custom-plan', 'aria-label': '当前计划表达式' }, cron);
	function showSchedule() {
		day.disabled = !enabled.checked;
		hour.disabled = !enabled.checked || day.value === 'custom';
		custom.hidden = day.value !== 'custom';
	}
	function change() {
		if (!hour.value) hour.value = '3';
		cron = '0 ' + hour.value + ' * * ' + day.value;
		showSchedule();
	}
	enabled.addEventListener('change', showSchedule);
	day.addEventListener('change', change);
	hour.addEventListener('change', change);
	showSchedule();
	return { enabled: enabled, value: function() { return cron; }, node: E('div', { 'class': 'lynxdns-geo-schedule' }, [
		E('label', { 'class': 'lynxdns-geo-toggle' }, [enabled, '自动更新']), field('更新日期', day), field('更新时间', hour), custom
	]) };
}

function statusDetails(db, item) {
	function info(label, value) { return E('div', {}, [E('dt', {}, label), E('dd', {}, value)]); }
	var metric = db.metric;
	var stats = [info(metric[0], item[metric[1]] == null ? '—' : item[metric[1]].toLocaleString('zh-CN') + metric[2]),
		info('最近更新', formatDate(item.last_update))];
	if (db.file) stats.push(info('版本', String(item.version || '—')), info('大小', formatBytes(item.size_bytes)));
	return E('dl', { 'class': 'lynxdns-geo-metadata' }, stats);
}

function isUpdating(item) {
	return item && (item.status === 'downloading' || item.status === 'loading');
}

function makeDatabaseCard(db, update) {
	var state = E('span', { 'aria-live': 'polite' });
	var facts = E('div');
	var bar = E('progress', { max: 100, 'aria-label': db.name + ' 更新进度' });
	var amount = E('span', { 'class': 'lynxdns-geo-card-amount' });
	var meter = E('div', { 'class': 'lynxdns-geo-card-meter', hidden: true }, [bar, amount]);
	var feedback = E('div', { 'class': 'lynxdns-geo-card-feedback', role: 'status' });
	var button = action('更新', function() { update(db.key); }, { 'aria-label': '更新 ' + db.name });
	var node = E('div', { 'class': 'lynxdns-geo-card', role: 'group', 'aria-label': db.title }, [
		E('div', { 'class': 'lynxdns-geo-card-title' }, [E('strong', {}, db.title), state]),
		E('div', { 'class': 'lynxdns-geo-card-body' }, [facts, meter, feedback]),
		E('div', { 'class': 'lynxdns-geo-card-actions' }, button)
	]);
	var result = null, item = null;

	function paint() {
		var phase = result && result.status;
		var status = {
			queued: ['等待更新'], starting: ['正在启动'], downloading: ['下载中'], loading: ['加载中'],
			completed: ['更新完成', 'success'], failed: ['更新失败', 'error'], unavailable: ['进度未确认', 'warning']
		}[phase] || (item ? (item.loaded ? ['已加载', 'success'] : ['未加载', 'warning']) : ['未知']);
		if (state.textContent !== status[0]) state.replaceChildren(app.recordBadge(status[0], status[1]));
		var waiting = phase === 'queued' || phase === 'starting' || isUpdating(result);
		facts.hidden = Boolean(waiting);
		meter.hidden = phase !== 'starting' && !isUpdating(result);
		if (!meter.hidden) {
			var pct = phase === 'downloading' && (result.total_bytes > 0 || result.percent > 0)
				? Math.max(0, Math.min(100, Number(result.percent) || 0)) : null;
			if (pct == null) bar.removeAttribute('value');
			else bar.value = pct;
			var info = pct == null ? [] : [Math.floor(pct) + '%'];
			if (phase === 'downloading' && (result.downloaded_bytes > 0 || result.total_bytes > 0)) {
				var bytes = formatBytes(result.downloaded_bytes || 0);
				if (result.total_bytes > 0) bytes += ' / ' + formatBytes(result.total_bytes);
				info.push(bytes);
			}
			if (phase === 'downloading' && result.speed_bps > 0) info.push(formatBytes(result.speed_bps) + '/s');
			amount.textContent = info.join(' · ');
		}
		var message = phase === 'failed' || phase === 'unavailable' ? String(result.message || '') : '';
		if (feedback.textContent !== message) feedback.textContent = message;
		feedback.toggleAttribute('data-error', phase === 'failed');
	}

	return {
		node: node, button: button,
		showDatabase: function(data) {
			item = data;
			facts.replaceChildren();
			if (item && item.loaded) facts.appendChild(statusDetails(db, item));
			paint();
		},
		showProgress: function(data) { result = data; paint(); }
	};
}

function makeHistoryTable(entries) {
	var columns = ['时间', '数据库', '结果', '耗时', '详情'];
	var header = E('thead', {}, E('tr', {}, columns.map(function(label) { return E('th', { scope: 'col' }, label); })));
	var rows = entries.slice().reverse().map(function(entry) {
		var db = databases.find(function(item) { return item.key === entry.target; });
		var result = entry.status === 'success' ? app.recordBadge('成功', 'success') : entry.status === 'failed'
			? app.recordBadge('失败', 'error') : app.recordBadge('未知');
		var duration = entry.duration_ms > 0 ? (entry.duration_ms < 1000 ? entry.duration_ms + ' ms'
			: (entry.duration_ms / 1000).toFixed(1) + ' s') : '—';
		var details = [];
		if (entry.message) details.push(E('div', {}, String(entry.message)));
		if (entry.url) details.push(E('div', { 'class': 'lynxdns-geo-history-url' }, String(entry.url)));
		return E('tr', {}, [E('td', {}, formatDate(entry.timestamp)), E('td', {}, db ? db.name : String(entry.target || '—')),
			E('td', {}, result), E('td', {}, duration), E('td', { 'class': 'lynxdns-geo-history-details' }, details.length ? details : '—')]);
	});
	return E('table', {}, [header, E('tbody', {}, rows)]);
}

function makeHistory() {
	var panel = section('更新记录', 'lynxdns-geo-history');
	var note = E('div', { 'class': 'lynxdns-geo-state', role: 'status' }, '正在加载…');
	var content = E('div', { 'class': 'lynxdns-geo-history-table', hidden: true, tabindex: '0', role: 'region', 'aria-label': '更新记录表格' });
	var refresh = action('刷新', load, { 'class': 'cbi-button lynxdns-geo-history-refresh', 'aria-label': '刷新更新记录' });
	var pending = null;
	panel.append(refresh, note, content);

	function load() {
		if (pending) return pending;
		refresh.setAttribute('aria-busy', 'true');
		pending = apiGet('/geo_history?limit=20').then(function(resp) {
			var history = resp.code === 0 && resp.data && resp.data.history;
			note.toggleAttribute('data-error', !Array.isArray(history));
			if (!Array.isArray(history)) {
				note.textContent = '无法获取更新记录：' + (resp.message || '服务响应无效');
				return null;
			}
			note.textContent = history.length ? '' : '暂无更新记录';
			content.hidden = !history.length;
			if (history.length) content.replaceChildren(makeHistoryTable(history));
			else content.replaceChildren();
			return history;
		}).finally(function() {
			pending = null;
			refresh.removeAttribute('aria-busy');
		});
		return pending;
	}

	return { node: panel, load: load };
}

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return Promise.all(['/config', '/geo_status'].map(apiGet));
	},

	render: function(data) {
		var configAvailable = data[0].code === 0 && data[0].data;
		var geo = configAvailable ? data[0].data.geo || {} : {};
		var m = E('div', { 'class': 'cbi-map lynxdns-page-geo' });
		var status = section('数据库状态', 'lynxdns-geo-status');
		var statusError = E('div', { 'class': 'lynxdns-geo-state', role: 'alert' });
		var cards = E('div', { 'class': 'lynxdns-geo-cards' });
		var starting = false, active = false, polling = false, timer = null, run = null;
		var lastProgress = {};
		var all = action('全部更新', function() { update('all'); }, { 'class': 'cbi-button cbi-button-apply lynxdns-geo-update-all' });
		var cardViews = new Map(databases.map(function(db) {
			var card = makeDatabaseCard(db, update);
			cards.appendChild(card.node);
			return [db.key, card];
		}));
		status.append(all, statusError, cards);

		var schedule = makeSchedule(geo);
		var plan = section('更新计划');
		plan.appendChild(schedule.node);
		var sources = section('下载源');
		var sourceEditors = databases.map(function(db) { return makeSourceEditor(db, geo); });
		var dataDir = E('input', { id: 'lynxdns-geo-dir', type: 'text', 'class': 'cbi-input-text', value: geo.data_dir || '/etc/lynxdns/data' });
		sources.appendChild(E('div', { 'class': 'lynxdns-geo-source-list' }, sourceEditors.map(function(editor) { return editor.node; })));
		sources.appendChild(field('数据目录', dataDir));

		var history = makeHistory();
		m.append(status, plan, sources);

		function showStatus(resp) {
			var result = resp.code === 0 && resp.data;
			statusError.textContent = result ? '' : '无法获取数据库状态：' + (resp.message || '无法连接 LynxDNS');
			cardViews.forEach(function(card, key) { card.showDatabase(result ? result[key] : null); });
		}
		function syncButtons() {
			var disabled = !configAvailable || starting || active || !!run;
			all.disabled = disabled;
			cardViews.forEach(function(card) { card.button.disabled = disabled; });
		}
		function schedulePoll(delay) {
			clearTimeout(timer);
			timer = setTimeout(pollProgress, delay);
		}
		function applyHistory(runState, entries, keys, finished) {
			if (run !== runState) return;
			var recent = entries && entries.slice().reverse();
			keys.forEach(function(key) {
				if (!runState.waiting.has(key)) return;
				var entry = recent && runState.history && recent.find(function(record) {
					return record.target === key && !runState.history.has(JSON.stringify(record));
				});
				if (entry) {
					cardViews.get(key).showProgress({ status: entry.status === 'success' ? 'completed' : 'failed', message: entry.message });
					runState.waiting.delete(key);
				} else if (finished) cardViews.get(key).showProgress({ status: 'unavailable', message: '未获取到更新结果。' });
			});
		}
		function pollProgress() {
			if (!m.isConnected || polling || starting) return;
			polling = true;
			return apiGet('/geo_progress').then(function(resp) {
				if (!m.isConnected || starting) return;
				if (resp.code !== 0 || !resp.data) {
					cardViews.forEach(function(card, key) {
						if ((run && run.waiting.has(key)) || isUpdating(lastProgress[key])) {
							card.showProgress({ status: 'unavailable', message: '无法获取更新进度：' + (resp.message || '请重试') });
						}
					});
					if (run || active) schedulePoll(2000);
					return;
				}
				var before = lastProgress;
				var wasActive = active;
				lastProgress = resp.data;
				active = Object.values(lastProgress).some(isUpdating);
				cardViews.forEach(function(card, key) {
					var item = lastProgress[key];
					var waiting = run && run.waiting.has(key);
					if (isUpdating(item)) {
						card.showProgress(item);
					} else if (item && ['completed', 'failed'].includes(item.status) && (isUpdating(before[key]) ||
						(waiting && run.baseline && JSON.stringify(item) !== JSON.stringify(run.baseline[key])))) {
						card.showProgress(item);
						if (waiting) run.waiting.delete(key);
					}
				});
				if (active) {
					if (run) {
						run.waitUntil = Date.now() + 1800;
						// Update All runs in order. Resolve any earlier result missed by polling.
						var next = run.keys.findIndex(function(key) { return isUpdating(lastProgress[key]); });
						if (next > run.checked) {
							run.checked = next;
							var earlier = run.keys.slice(0, next).filter(function(key) { return run.waiting.has(key); });
							if (earlier.length) {
								var current = run;
								history.load().then(function(entries) { applyHistory(current, entries, earlier, false); });
							}
						}
					}
					schedulePoll(1000);
				} else if (run && run.waiting.size && Date.now() < run.waitUntil) {
					schedulePoll(1000);
				} else if (run || wasActive) {
					// Fast updates and unconfigured sources can finish between progress samples.
					return history.load().then(function(entries) {
						if (run) applyHistory(run, entries, Array.from(run.waiting), true);
						run = null;
						apiGet('/geo_status').then(showStatus);
						syncButtons();
					});
				}
				syncButtons();
			}).finally(function() { polling = false; });
		}
		function update(target) {
			if (starting || active || run) return;
			var keys = target === 'all' ? Array.from(cardViews.keys()) : [target];
			starting = true;
			clearTimeout(timer);
			keys.forEach(function(key, i) { cardViews.get(key).showProgress({ status: i === 0 ? 'starting' : 'queued' }); });
			syncButtons();
			// The API retains old terminal snapshots; capture them before requesting a new update.
			return Promise.all([apiGet('/geo_progress'), history.load()]).then(function(baseline) {
				if (!m.isConnected) return;
				return apiPost('/geo_update', { target: target }).then(function(resp) {
					starting = false;
					if (resp.code === 0) {
						lastProgress = baseline[0].code === 0 && baseline[0].data || {};
						run = { keys: keys, checked: 0, waiting: new Set(keys), baseline: baseline[0].code === 0 ? lastProgress : null,
							history: baseline[1] && new Set(baseline[1].map(function(entry) { return JSON.stringify(entry); })),
							waitUntil: Date.now() + 1800 };
						schedulePoll(400);
					} else keys.forEach(function(key) {
						cardViews.get(key).showProgress({ status: 'failed', message: resp.message || '无法启动更新' });
					});
					syncButtons();
				});
			});
		}

		showStatus(data[1]);
		syncButtons();
		setTimeout(pollProgress, 0);
		geoSettings = function() {
			var settings = { auto_update: schedule.enabled.checked, update_cron: schedule.value(), data_dir: dataDir.value };
			databases.forEach(function(db, i) {
				settings[db.key + '_url'] = sourceEditors[i].url.value;
				settings[db.key + '_backup_url'] = sourceEditors[i].backups.values();
			});
			return settings;
		};
		if (!configAvailable) app.block(m);
		m.lynxdnsSave = this.saveSettings.bind(this);
		app.mount(m, '数据库');
		m.appendChild(history.node);
		history.load();
		return m;
	},

	saveSettings: function() {
		if (!app.validate()) return Promise.resolve();
		return app.request(apiBase, 'PATCH', '/config', { geo: geoSettings() }).then(function(resp) {
			if (resp.code === 0) app.toast('已保存');
			else app.toast('保存失败：' + (resp.message || '未知错误'), true);
		});
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
