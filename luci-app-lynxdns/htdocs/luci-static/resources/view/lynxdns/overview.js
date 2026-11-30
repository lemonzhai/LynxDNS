'use strict';
'require view';
'require view.lynxdns.ui as app';

var apiBase;

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(path) { return apiCall('GET', path, null); }
function apiPost(path, data) { return apiCall('POST', path, data); }
function formatUptime(sec) {
	var parts = [];
	if (sec >= 86400) { parts.push(Math.floor(sec / 86400) + ' 天'); sec %= 86400; }
	if (sec >= 3600) { parts.push(Math.floor(sec / 3600) + ' 时'); sec %= 3600; }
	if (sec >= 60) { parts.push(Math.floor(sec / 60) + ' 分'); sec %= 60; }
	parts.push(sec + ' 秒');
	return parts.join(' ');
}

var actions = {
	cache_hit: ['缓存', 'cache'], domestic: ['国内', 'local'], remote: ['远程', 'remote'],
	default: ['默认解析', 'default'], redirected: ['重定向', 'redirect'], ad_block: ['广告拦截', 'block'],
	leak_block: ['防泄漏', 'leak'], rule_block: ['规则拦截', 'rule'], failed: ['失败', 'failed']
};

function metric(label, value) {
	return E('div', { 'class': 'lynxdns-stat' }, [E('dt', {}, label), E('dd', {}, value)]);
}

function chartSvg(tag, attrs) {
	var node = document.createElementNS('http://www.w3.org/2000/svg', tag);
	Object.keys(attrs).forEach(function(key) { node.setAttribute(key, attrs[key]); });
	return node;
}

function createQueryDistribution() {
	var arcs = chartSvg('g', { transform: 'rotate(-90 60 60)' });
	var svg = chartSvg('svg', { viewBox: '0 0 120 120', 'aria-hidden': 'true', focusable: 'false' });
	svg.append(chartSvg('circle', { cx: 60, cy: 60, r: 49, 'class': 'lynxdns-chart-track' }), arcs);
	var centerValue = E('strong');
	var centerLabel = E('span');
	var ring = E('div', { 'class': 'lynxdns-chart-ring' }, [svg,
		E('div', { 'class': 'lynxdns-chart-center', 'aria-hidden': 'true' }, [centerValue, centerLabel])]);
	var legend = E('ul', { 'class': 'lynxdns-chart-legend' });
	var content = E('div', { 'class': 'lynxdns-chart-content' }, [ring, legend]);
	var empty = E('p', { 'class': 'lynxdns-overview-note lynxdns-chart-empty' }, '暂无查询');
	var chart = E('section', { 'class': 'lynxdns-breakdown', 'aria-labelledby': 'lynxdns-distribution-title' }, [
		E('h3', { id: 'lynxdns-distribution-title' }, '查询分布'), content, empty
	]);
	var numbers = new Intl.NumberFormat('zh-CN');
	var compact = new Intl.NumberFormat('zh-CN', { notation: 'compact', maximumFractionDigits: 1 });
	var rows = new Map(), total = 0, pinned, hovered, focused;

	function paint() {
		var active = rows.get(hovered) || rows.get(focused) || rows.get(pinned);
		centerValue.textContent = active ? active.percent.textContent : compact.format(total);
		centerLabel.textContent = active ? active.name : '次';
		ring.style.setProperty('--chart-highlight', active ? 'var(--ld-' + active.tone + ')' : 'var(--ld-remote)');
		rows.forEach(function(row, key) {
			row.arc.toggleAttribute('data-dim', !!active && active !== row);
			row.button.toggleAttribute('data-active', active === row);
			row.button.setAttribute('aria-pressed', String(pinned === key));
		});
	}

	function createRow(key) {
		var item = Object.hasOwn(actions, key) ? actions[key] : [key, 'default'];
		var tone = 'lynxdns-tone-' + item[1];
		var arc = chartSvg('circle', { cx: 60, cy: 60, r: 49, pathLength: 100, 'class': 'lynxdns-chart-arc ' + tone });
		var count = E('strong', { 'class': 'lynxdns-chart-count' });
		var percent = E('span', { 'class': 'lynxdns-chart-percent' });
		var button = E('button', { type: 'button', 'class': 'lynxdns-chart-entry ' + tone }, [
			E('span', { 'class': 'lynxdns-chart-dot', 'aria-hidden': 'true' }),
			E('span', { 'class': 'lynxdns-chart-name' }, item[0]), count, percent
		]);
		function toggle() { pinned = pinned === key ? null : key; paint(); }
		button.addEventListener('click', toggle);
		button.addEventListener('focus', function() { focused = key; paint(); });
		button.addEventListener('blur', function() { if (focused === key) focused = null; paint(); });
		arc.addEventListener('click', function() { button.focus({ preventScroll: true }); toggle(); });
		[button, arc].forEach(function(node) {
			node.addEventListener('pointerenter', function(ev) { if (ev.pointerType !== 'touch') { hovered = key; paint(); } });
			node.addEventListener('pointerleave', function() { if (hovered === key) hovered = null; paint(); });
		});
		return { arc: arc, listItem: E('li', {}, button), button: button, count: count, percent: percent, name: item[0], tone: item[1] };
	}

	chart.update = function(counts) {
		var keys = Object.keys(actions).concat(Object.keys(counts).filter(function(key) { return !Object.hasOwn(actions, key); }))
			.filter(function(key) { return Number.isFinite(Number(counts[key])) && Number(counts[key]) > 0; });
		total = keys.reduce(function(n, key) { return n + Number(counts[key]); }, 0);
		var offset = 0, restoreFocus = false;
		rows.forEach(function(row, key) {
			if (keys.indexOf(key) !== -1) return;
			if (document.activeElement === row.button) restoreFocus = true;
			row.arc.remove(); row.listItem.remove(); rows.delete(key);
		});
		if (!rows.has(pinned)) pinned = null;
		if (!rows.has(hovered)) hovered = null;
		if (!rows.has(focused)) focused = null;
		keys.forEach(function(key, index) {
			var row = rows.get(key);
			if (!row) {
				row = createRow(key);
				rows.set(key, row);
			}
			if (legend.children[index] !== row.listItem) legend.insertBefore(row.listItem, legend.children[index] || null);
			if (arcs.children[index] !== row.arc) arcs.insertBefore(row.arc, arcs.children[index] || null);
			var count = Number(counts[key]), share = count / total * 100;
			var gap = keys.length > 1 ? Math.min(0.9, share * 0.22) : 0;
			var length = share - gap;
			row.arc.setAttribute('stroke-dasharray', length + ' ' + (100 - length));
			row.arc.setAttribute('stroke-dashoffset', String(-offset - gap / 2));
			row.count.textContent = numbers.format(count);
			row.percent.textContent = (share < 0.1 ? '<0.1' : share.toFixed(1)) + '%';
			row.button.setAttribute('aria-label', row.name + '，' + row.count.textContent + ' 次，' + row.percent.textContent);
			offset += share;
		});
		content.hidden = total === 0;
		empty.hidden = total > 0;
		if (restoreFocus && legend.firstElementChild) legend.firstElementChild.firstElementChild.focus({ preventScroll: true });
		paint();
	};
	return chart;
}

function renderOverviewStats(container, s, running) {
	if (!s) {
		container.replaceChildren(E('div', { 'class': 'lynxdns-overview-note' }, running === false ? '服务已停止' : '无法加载统计数据'));
		return;
	}
	var total = s.total_queries || 0, counts = s.by_action || {}, success = 0;
	['cache_hit', 'domestic', 'remote', 'redirected', 'default'].forEach(function(key) { success += counts[key] || 0; });
	var grid = E('dl', { 'class': 'lynxdns-stats' }, [
		metric('总查询', String(total)),
		metric('缓存命中', (s.cache_hit_rate || 0).toFixed(1) + '%'),
		metric('平均延迟', (s.avg_latency_ms || 0).toFixed(1) + ' ms'),
		metric('每秒查询', (s.queries_per_second || 0).toFixed(1)),
		metric('已拦截', String(s.blocked_queries || 0)),
		metric('已重定向', String(s.redirected_queries || 0)),
		metric('成功率', (total ? success / total * 100 : 0).toFixed(1) + '%'),
		metric('超时率', (total ? ((s.by_status || {}).timeout || 0) / total * 100 : 0).toFixed(2) + '%')
	]);
	var chart = container.querySelector('.lynxdns-breakdown');
	if (!chart) {
		chart = createQueryDistribution();
		container.replaceChildren(grid, chart);
	} else {
		container.firstElementChild.replaceWith(grid);
	}
	chart.update(counts);
}

function renderDnsServerStatus(container, st, running) {
	var groups = { domestic: '国内', remote: '远程', bootstrap: '引导' };
	var protocols = new Map([['udp', 'UDP'], ['tcp', 'TCP'], ['tls', 'DoT'], ['doh', 'DoH']]);
	var servers = new Map();
	var lists = st && st.dns_servers;

	if (lists && running !== false) {
		// 上游按地址共享统计和熔断状态，合并同一地址的所有分组。
		Object.keys(groups).forEach(function(group) {
			if (!Array.isArray(lists[group])) return;
			lists[group].forEach(function(server) {
				if (!server || !server.address) return;
				if (!servers.has(server.address)) servers.set(server.address, { server: server, groups: new Set() });
				servers.get(server.address).groups.add(groups[group]);
			});
		});
	}

	if (!servers.size) {
		container.removeAttribute('tabindex');
		var message = running === false ? '服务已停止' : !lists ? '无法获取服务器状态' : '未配置 DNS 服务器';
		if (container.textContent !== message)
			container.replaceChildren(E('div', { 'class': 'lynxdns-upstream-empty' }, message));
		return;
	}

	function cell(value) { return E('td', {}, value); }
	function status(label, state) { return E('span', { 'class': 'lynxdns-upstream-state', 'data-state': state }, label); }
	function latency(value) { return value > 0 ? value.toFixed(1) + ' ms' : '—'; }

	var columns = ['所属组', '地址', '协议', '连通状态', '请求', '成功率', 'P95', 'P99', '超时', '熔断状态', '熔断 / 恢复'];
	var header = E('thead', {}, E('tr', {}, columns.map(function(label) { return E('th', { scope: 'col' }, label); })));
	var rows = Array.from(servers.values(), function(entry) {
		var srv = entry.server;
		var connection = srv.status === 'up' ? status('连通', 'success') : srv.status === 'down'
			? status('故障', 'error') : status(srv.requests === 0 ? '暂无请求' : '未知', 'neutral');
		var breaker = srv.current_state === 'open' ? status('熔断', 'error') : srv.current_state === 'half_open'
			? status('半开', 'warning') : status(srv.current_state === 'closed' ? '正常' : '未知', 'neutral');
		var requests = srv.requests;
		var successRate = requests > 0 ? ((srv.successes || 0) / requests * 100).toFixed(1) + '%' : '—';
		var counts = srv.trip_count == null || srv.recover_count == null ? '—' : srv.trip_count + ' / ' + srv.recover_count;
		return E('tr', {}, [
			E('td', { 'class': 'lynxdns-upstream-groups' }, Array.from(entry.groups).join(' / ')),
			E('td', { 'class': 'lynxdns-upstream-address' }, srv.address),
			cell(protocols.get(srv.protocol) || srv.protocol || '—'), cell(connection),
			cell(requests == null ? '—' : String(requests)), cell(successRate),
			cell(latency(srv.p95_latency_ms)), cell(latency(srv.p99_latency_ms)),
			cell(srv.timeouts == null ? '—' : String(srv.timeouts)), cell(breaker), cell(counts)
		]);
	});
	var table = E('table', {}, [header, E('tbody', {}, rows)]);
	container.tabIndex = 0;
	if (!table.isEqualNode(container.firstElementChild)) container.replaceChildren(table);
}

function getData(path) {
	return apiGet(path).then(function(resp) { return resp.code === 0 ? resp.data : null; }, function() { return null; });
}

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return Promise.all(['/service', '/status', '/version', '/config', '/panel_info', '/dns_stats'].map(getData));
	},

	render: function(data) {
		var service = data[0], status = data[1], version = data[2], config = data[3], panelInfo = data[4], stats = data[5];
		var m = E('div', { 'class': 'cbi-map lynxdns-page-overview' });
		var badge = E('span', { 'class': 'lynxdns-service-badge' });
		var boot = E('span', { 'class': 'lynxdns-boot-state' });
		var feedback = E('div', { 'class': 'lynxdns-service-feedback', 'role': 'status' });
		var primary = E('button', { type: 'button', 'class': 'cbi-button cbi-button-apply' });
		var stop = E('button', { type: 'button', 'class': 'cbi-button cbi-button-remove' }, '停止服务');
		var details = E('dl', { 'class': 'lynxdns-service-details' });
		var statsContainer = E('div', { id: 'stats-container' });
		var dnsServers = E('div', { id: 'dns-server-container', 'class': 'lynxdns-upstreams', role: 'region', 'aria-label': 'DNS 服务器状态表格' });
		var confirmTitle = E('h3', { id: 'lynxdns-service-dialog-title' });
		var confirmText = E('p', { id: 'lynxdns-service-dialog-risk' });
		var confirmBtn = E('button', { type: 'submit', value: 'confirm', 'class': 'cbi-button' });
		var dialog = E('dialog', { 'class': 'lynxdns-service-dialog', 'aria-labelledby': confirmTitle.id, 'aria-describedby': confirmText.id }, [
			E('form', { method: 'dialog' }, [confirmTitle, confirmText, E('div', { 'class': 'lynxdns-service-actions' }, [
				E('button', { type: 'submit', value: 'cancel', autofocus: '', 'class': 'cbi-button' }, '取消'), confirmBtn
			])])
		]);
		var busy = false, pending = null, refreshId = 0;
		var verbs = { start: '启动', stop: '停止', restart: '重启' };

		function renderState() {
			var running = service ? service.running : null;
			badge.textContent = running == null ? '状态未知' : running ? (status ? '运行中' : '进程运行，状态接口不可用') : '已停止';
			badge.dataset.state = running == null || (running && !status) ? 'unknown' : running ? 'running' : 'stopped';
			boot.textContent = service ? '开机启动：' + (service.enabled ? '已启用' : '已禁用') : '';
			var next = running == null ? '刷新状态' : running ? '重启服务' : '启动服务';
			if (primary.textContent !== next) primary.textContent = next;
			primary.disabled = busy;
			stop.disabled = busy || running !== true;
			var fields = [];
			function info(label, value) { fields.push(E('div', {}, [E('dt', {}, label), E('dd', {}, value)])); }
			if (status) {
				info('运行时长', formatUptime(status.uptime_seconds || 0));
				info('内存占用', (status.memory_mb || 0).toFixed(1) + ' MB');
			}
			if (version) info('内核版本', version.version || '—');
			if (panelInfo) info('面板版本', panelInfo.version || '—');
			if (config && config.server) {
				info('监听地址', config.server.listen_addr || '—');
				info('监听端口', String(config.server.listen_port || '—'));
			}
			details.replaceChildren.apply(details, fields);
			renderOverviewStats(statsContainer, stats, running);
			renderDnsServerStatus(dnsServers, status, running);
		}

		async function refresh() {
			var id = ++refreshId;
			var values = await Promise.all(['/service', '/status', '/dns_stats'].map(getData));
			if (id !== refreshId || !m.isConnected) return;
			service = values[0]; status = values[1]; stats = values[2];
			renderState();
		}

		async function execute(action) {
			if (busy) return;
			busy = true;
			++refreshId;
			var button = action === 'stop' ? stop : primary, verb = verbs[action];
			button.setAttribute('aria-busy', 'true');
			feedback.textContent = '正在' + verb + '…';
			delete feedback.dataset.error;
			renderState();
			try {
				var resp = await apiPost('/service', action === 'restart' ? { action: 'restart' } : { enabled: action === 'start' });
				if (resp.code !== 0) throw new Error(resp.message || '请求失败');
				var ready = false;
				for (var i = 0; i < 10 && m.isConnected; i++) {
					await refresh();
					ready = service && (action === 'stop' ? !service.running && !service.enabled : service.running && !!status);
					if (ready) break;
					await new Promise(function(resolve) { window.setTimeout(resolve, 700); });
				}
				if (!m.isConnected) return;
				if (!ready) throw new Error('未能确认服务状态，请检查运行日志');
				if (action !== 'stop' && (!version || !config)) {
					var info = await Promise.all(['/version', '/config'].map(getData));
					version = info[0]; config = info[1];
				}
				feedback.textContent = '服务已' + verb;
			} catch (err) {
				await refresh();
				feedback.dataset.error = 'true';
				feedback.textContent = verb + '未完成：' + err.message;
			} finally {
				busy = false;
				button.removeAttribute('aria-busy');
				renderState();
				if (document.activeElement === document.body) (button.disabled ? primary : button).focus();
			}
		}

		function requestAction(action) {
			pending = action;
			confirmTitle.textContent = verbs[action] + '服务';
			confirmBtn.textContent = confirmTitle.textContent;
			confirmBtn.className = 'cbi-button ' + (action === 'stop' ? 'cbi-button-remove' : 'cbi-button-apply');
			confirmText.textContent = action === 'stop' ? '停止后 DNS 解析可能中断，同时将禁用开机启动。' :
				action === 'restart' ? '重启期间 DNS 解析可能短暂中断。' : '启动服务后将启用开机启动。';
			dialog.returnValue = '';
			dialog.showModal();
		}
		dialog.addEventListener('close', function() { if (dialog.returnValue === 'confirm') execute(pending); });
		primary.addEventListener('click', function() {
			if (!service) { refresh(); return; }
			if (service.running || !service.enabled) requestAction(service.running ? 'restart' : 'start');
			else execute('start');
		});
		stop.addEventListener('click', function() { requestAction('stop'); });

		m.append(
			E('fieldset', { 'class': 'cbi-section lynxdns-overview-panel' }, [E('legend', {}, '服务状态'),
				E('div', { 'class': 'lynxdns-service-bar' }, [E('div', { 'class': 'lynxdns-service-summary' }, [badge, boot]),
					E('div', { 'class': 'lynxdns-service-actions' }, [primary, stop])]), feedback, details]),
			E('fieldset', { 'class': 'cbi-section lynxdns-overview-panel' }, [E('legend', {}, '查询统计'), statsContainer]),
			E('fieldset', { 'class': 'cbi-section lynxdns-overview-panel' }, [E('legend', {}, 'DNS 服务器状态'), dnsServers]), dialog
		);
		renderState();
		var timer = setInterval(function() {
			if (!m.isConnected) { clearInterval(timer); return; }
			if (!document.hidden && !busy) refresh();
		}, 5000);
		return app.mount(m, '概览');
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
