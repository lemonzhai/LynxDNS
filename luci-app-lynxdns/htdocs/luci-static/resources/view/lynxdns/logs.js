'use strict';
'require view';
'require view.lynxdns.ui as app';

var apiBase;
var queryCategories = {
	remote: ['远程', 'remote'], domestic: ['国内', 'local'], cache_hit: ['缓存', 'cache'],
	ad_block: ['广告拦截', 'block'], leak_block: ['防泄漏', 'leak'], rule_block: ['规则拦截', 'rule'],
	redirected: ['重定向', 'redirect'], failed: ['超时', 'failed'], default: ['默认', 'default']
};

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(p) { return apiCall('GET', p, null); }
function apiPost(p, d) { return apiCall('POST', p, d); }
function apiDelete(p) { return apiCall('DELETE', p, null); }

function showToast(msg) { app.toast(msg); }

function parseLogMessage(line) {
	var cleaned = line.replace(/\x1b\[[0-9;]*m/g, '').trim();
	var prefix = cleaned.match(/^\w{3}\s+\w{3}\s+\d{1,2}\s+(\d{2}:\d{2}:\d{2})\s+\d{4}\s+(\S+)\s+\S+(?:\[\d+\])?:\s*/);
	var timestamp = prefix ? prefix[1] : '', level = '';
	if (prefix) {
		cleaned = cleaned.slice(prefix[0].length);
		level = /\.(debug|info|warn|warning|err|error)$/.exec(prefix[2]);
		level = level ? level[1] : '';
	}
	var iso = cleaned.match(/^\[(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}[\d.]*Z)\]\s*/);
	if (iso) {
		var time = new Date(iso[1]);
		timestamp = isNaN(time.getTime()) ? iso[1].slice(11, 19) : [time.getHours(), time.getMinutes(), time.getSeconds()].map(function(value) { return String(value).padStart(2, '0'); }).join(':');
		cleaned = cleaned.slice(iso[0].length);
	}
	var explicit = cleaned.match(/^(?:\[(DEBUG|INFO|WARNING|WARN|ERROR)\]|(DEBUG|INFO|WARNING|WARN|ERROR)\b)\s*/i);
	if (explicit) { level = (explicit[1] || explicit[2]).toLowerCase(); cleaned = cleaned.slice(explicit[0].length); }
	return { level: level === 'warning' ? 'warn' : level === 'err' ? 'error' : level, timestamp: timestamp, message: cleaned };
}

var actionLabelMap = {
	'国内': 'domestic', '远程': 'remote', '缓存': 'cache_hit',
	'广告拦截': 'ad_block', '防泄漏': 'leak_block', '规则拦截': 'rule_block',
	'重定向': 'redirected', '超时': 'failed', '默认': 'default'
};

function parseQueryFromText(msg) {
	var m = msg.match(/^(国内|远程|缓存|广告拦截|防泄漏|规则拦截|重定向|超时|默认)\s+(.+)$/);
	if (!m) return null;
	var action = actionLabelMap[m[1]] || 'default';
	var rest = m[2];
	var q = { action: action, domain: '', ips: [], server_used: '', latency_ms: null, matched_rule: '', detail: '' };

	if (action === 'failed') {
		var failMatch = rest.match(/^(\S+)\s+(\d+)ms\s+(\S+)\s+(.+)$/);
		if (failMatch) {
			q.domain = failMatch[1];
			q.latency_ms = parseFloat(failMatch[2]);
			q.server_used = failMatch[3];
			q.matched_rule = failMatch[4];
		} else {
			q.domain = rest.trim();
		}
		return q;
	}

	if (action === 'ad_block' || action === 'leak_block' || action === 'rule_block') {
		var blockMatch = rest.match(/^(\S+)\s+\[(.+)\]$/);
		if (blockMatch) {
			q.domain = blockMatch[1];
			q.matched_rule = blockMatch[2];
		} else {
			q.domain = rest.trim();
		}
		return q;
	}

	var arrowIdx = rest.indexOf('→');
	if (arrowIdx >= 0) {
		q.domain = rest.substring(0, arrowIdx).trim();
		var after = rest.substring(arrowIdx + 1).trim();
		if (action === 'cache_hit') after = after.replace(/\s+cache$/, '');
		var detail = after.match(/\s{2,}((?:TTL=\d+|client=\S+)(?:\s+(?:TTL=\d+|client=\S+))*)$/);
		if (detail) { q.detail = detail[1]; after = after.slice(0, detail.index); }
		var ruleMatch = after.match(/\[([^\]]+)\]\s*$/);
		if (ruleMatch) {
			q.matched_rule = ruleMatch[1];
			after = after.substring(0, ruleMatch.index).trim();
		}
		var serverMatch = after.match(/(\d+)ms\s+(\S+)\s*$/);
		if (serverMatch) {
			q.latency_ms = parseFloat(serverMatch[1]);
			q.server_used = serverMatch[2];
			after = after.substring(0, serverMatch.index).trim();
		}
		var ipPart = after.trim();
		if (ipPart === '(无记录)') {
			q.ips = [];
		} else {
			var sections = ipPart.split(/\s*\|\s*/);
			sections.forEach(function(sec) {
				if (/^[0-9a-f:.]+(?:,\s*[0-9a-f:.]+)+$/i.test(sec)) q.ips.push.apply(q.ips, sec.split(/\s*,\s*/));
				else if (sec) q.ips.push(sec);
			});
		}
	} else {
		q.domain = rest.trim();
	}
	return q;
}

function queryContent(query) {
	var parts = [E('strong', { 'class': 'lynxdns-log-domain' }, query.domain || '?')];
	if (query.ips.length) {
		parts.push(' → ', E('span', { 'class': 'lynxdns-log-answer' }, query.ips.slice(0, 3).join(', ')));
		if (query.ips.length > 3) {
			var extra = E('span', { 'class': 'lynxdns-log-answer', hidden: '' }, ', ' + query.ips.slice(3).join(', '));
			var button = E('button', { type: 'button', 'class': 'lynxdns-log-expand', 'aria-expanded': 'false', 'aria-label': '展开其余 ' + (query.ips.length - 3) + ' 条查询结果' }, '+' + (query.ips.length - 3));
			button.addEventListener('click', function() {
				extra.hidden = !extra.hidden;
				button.setAttribute('aria-expanded', String(!extra.hidden));
				button.setAttribute('aria-label', (extra.hidden ? '展开' : '收起') + '其余 ' + (query.ips.length - 3) + ' 条查询结果');
				button.textContent = extra.hidden ? '+' + (query.ips.length - 3) : '收起';
			});
			parts.push(extra, button);
		}
	} else if (['domestic', 'remote', 'redirected', 'default'].indexOf(query.action) !== -1) {
		parts.push(E('span', { 'class': 'lynxdns-log-meta' }, ' → (无记录)'));
	}
	if (query.server_used) parts.push(E('span', { 'class': 'lynxdns-log-meta' }, ' ' + query.server_used));
	if (query.latency_ms != null) parts.push(E('span', { 'class': query.latency_ms >= 200 ? 'lynxdns-log-slow' : 'lynxdns-log-meta' }, ' ' + query.latency_ms + ' ms'));
	if (query.matched_rule && ['geosite:matched', 'default_policy'].indexOf(query.matched_rule) === -1)
		parts.push(E('span', { 'class': 'lynxdns-log-meta' }, ' [' + query.matched_rule + ']'));
	if (query.detail) parts.push(E('span', { 'class': 'lynxdns-log-meta' }, ' ' + query.detail));
	return parts;
}

function createLogRow(entry, query) {
	var category = query ? queryCategories[query.action] : null;
	var tone = category ? category[1] : ({ error: 'failed', warn: 'leak', info: 'remote', debug: 'default' })[entry.level] || 'default';
	return E('div', { 'class': 'lynxdns-log-row lynxdns-tone-' + tone, 'data-level': entry.level }, [
		E('span', { 'class': 'lynxdns-log-time' }, entry.timestamp),
		E('span', { 'class': 'lynxdns-log-badge' }, category ? category[0] : entry.level.toUpperCase() || '系统'),
		E('span', { 'class': 'lynxdns-log-message' }, query ? queryContent(query) : entry.message)
	]);
}

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return apiGet('/log_read?lines=200').catch(function() { return { code: 500 }; });
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null,

	render: function(logResp) {
		var lastLogContent = logResp && logResp.code === 0 && logResp.data ? logResp.data.logs : null;

		var m = E('div', { 'class': 'cbi-map lynxdns-page-logs' });

		var toolsSection = E('fieldset', { 'class': 'cbi-section lynxdns-log-panel' }, [
			E('legend', {}, 'DNS 查询')
		]);

		var lookupInput = E('input', {
			'type': 'text',
			'class': 'cbi-input-text',
			'placeholder': 'www.example.com', 'aria-label': '查询域名', 'required': true
		});
		var lookupTypeSelect = E('select', { 'aria-label': '记录类型',
			'class': 'cbi-input-select'
		}, [
			E('option', { 'value': 'A', 'selected': true }, 'A'),
			E('option', { 'value': 'AAAA' }, 'AAAA'),
			E('option', { 'value': 'MX' }, 'MX'),
			E('option', { 'value': 'CNAME' }, 'CNAME'),
			E('option', { 'value': 'TXT' }, 'TXT')
		]);
		var lookupBtn = E('button', {
			'class': 'cbi-button cbi-button-apply',
			'type': 'button'
		}, '查询');
		var lookupResult = E('div', {
			'id': 'lookup-result', 'role': 'status', 'aria-live': 'polite',
			'style': 'margin-top:8px;width:100%'
		});

		lookupBtn.addEventListener('click', function() {
			var domain = lookupInput.value.trim();
			if (!domain) { lookupInput.value = ''; lookupInput.reportValidity(); lookupInput.focus(); return; }
			lookupResult.textContent = '正在解析…';
			lookupBtn.disabled = true;
			apiPost('/dns_lookup', {
				domain: domain,
				type: lookupTypeSelect.value
			}).then(function(resp) {
				if (resp.code === 0 && resp.data) {
					var r = resp.data;
     lookupResult.replaceChildren(E('div', { 'style': 'padding:8px;background:var(--ld-soft);border-radius:4px' }, [
      E('strong', {}, String(r.domain || '')), ' (' + String(r.type || '') + ') --> ',
      String((r.ips || []).join(', ')), E('br'),
      'TTL: ' + String(r.ttl || 0) + ' 秒 | 服务器: ' + String(r.server_used || '') +
      ' | 延迟: ' + String(r.latency_ms || 0) + ' ms', E('br'),
      '动作: ' + String(r.action || '') + ' | 匹配规则: ' + String(r.matched_rule || '无')
     ]));
    } else {
     lookupResult.replaceChildren(E('span', { 'style': 'color:var(--ld-danger)' }, '查询失败: ' + String(resp.message || '未知错误')));
    }
			}).catch(function(err) { lookupResult.textContent = '查询失败：' + err.message; })
				.finally(function() { lookupBtn.disabled = false; });
		});

		lookupInput.addEventListener('keydown', function(ev) { if (ev.key === 'Enter' && !lookupBtn.disabled) { ev.preventDefault(); lookupBtn.click(); } });
		toolsSection.appendChild(E('div', { 'class': 'lynxdns-lookup' }, [
			E('div', {
				'class': 'cbi-value-field'
			}, [lookupInput, lookupTypeSelect, lookupBtn, lookupResult])
		]));

		var levelSelect = E('select', { 'class': 'cbi-input-select' }, [
			E('option', { value: '' }, '全部级别'), E('option', { value: 'debug' }, '调试'),
			E('option', { value: 'info' }, '信息'), E('option', { value: 'warn' }, '警告'), E('option', { value: 'error' }, '错误')
		]);
		var categories = [E('option', { value: '' }, '全部分类'), E('option', { value: 'sys' }, '系统日志')];
		Object.keys(queryCategories).forEach(function(key) { categories.push(E('option', { value: key }, queryCategories[key][0])); });
		var catSelect = E('select', { 'class': 'cbi-input-select' }, categories);
		var pause = E('button', { type: 'button', 'class': 'cbi-button' }, '暂停');
		var latest = E('button', { type: 'button', 'class': 'cbi-button', disabled: '' }, '回到最新');
		var clear = E('button', { type: 'button', 'class': 'cbi-button cbi-button-remove' }, '清空日志');
		var consoleStatus = E('span', { 'class': 'lynxdns-log-status', 'role': 'status' });
		var logContainer = E('div', { id: 'log-content', role: 'region', 'aria-label': '运行日志', tabindex: '0' });
		var paused = false, pending = false, clearing = false, requestId = 0, fetchFailed = lastLogContent == null, nodes = new Map();

		function updateControls() {
			var atLatest = logContainer.scrollTop < 6;
			latest.disabled = atLatest && !paused;
			pause.textContent = paused ? '继续' : '暂停';
			var text = fetchFailed ? '无法刷新日志' : paused ? '已暂停' : atLatest ? '实时更新' : '查看旧日志';
			if (consoleStatus.textContent !== text) consoleStatus.textContent = text;
		}

		function renderRows() {
			var entries = [], next = new Map(), occurrences = new Map();
			(lastLogContent || '').split('\n').reverse().forEach(function(line) {
				if (!line.trim()) return;
				var entry = parseLogMessage(line), query = parseQueryFromText(entry.message);
				if (levelSelect.value && levelSelect.value !== entry.level) return;
				if (catSelect.value && catSelect.value !== (query ? query.action : 'sys')) return;
				var occurrence = (occurrences.get(line) || 0) + 1;
				occurrences.set(line, occurrence);
				var key = occurrence + ':' + line, node = nodes.get(key) || createLogRow(entry, query);
				next.set(key, node);
				entries.push(node);
			});
			nodes = next;
			if (!entries.length) entries.push(E('div', { 'class': 'lynxdns-log-empty' }, lastLogContent == null ? '无法加载日志' : lastLogContent.trim() ? '没有符合条件的日志' : '暂无日志'));
			// Keep unchanged rows in place so refreshing does not collapse expanded results or move keyboard focus.
			entries.forEach(function(row, index) {
				var current = logContainer.children[index];
				if (row !== current) logContainer.insertBefore(row, current || null);
			});
			while (logContainer.children.length > entries.length) logContainer.lastElementChild.remove();
			logContainer.scrollTop = 0;
			updateControls();
		}

		async function refreshLogs(force) {
			if (pending || clearing || paused || (!force && (document.hidden || logContainer.scrollTop >= 6))) return;
			pending = true;
			var id = ++requestId;
			try {
				var resp = await apiGet('/log_read?lines=200');
				if (id !== requestId || !m.isConnected) return;
				if (resp.code !== 0 || !resp.data || typeof resp.data.logs !== 'string') throw new Error('log read failed');
				fetchFailed = false;
				if (!paused && logContainer.scrollTop < 6 && resp.data.logs !== lastLogContent) {
					lastLogContent = resp.data.logs;
					renderRows();
				}
			} catch (err) { if (id === requestId) fetchFailed = true; }
			finally { pending = false; if (m.isConnected) updateControls(); }
		}

		levelSelect.addEventListener('change', renderRows);
		catSelect.addEventListener('change', renderRows);
		logContainer.addEventListener('scroll', updateControls);
		pause.addEventListener('click', function() { paused = !paused; updateControls(); if (!paused) refreshLogs(true); });
		latest.addEventListener('click', function() {
			paused = false;
			logContainer.scrollTop = 0;
			logContainer.focus();
			updateControls();
			refreshLogs(true);
		});
		clear.addEventListener('click', async function() {
			if (clearing || !confirm('确定要清空所有日志吗？')) return;
			clearing = true;
			++requestId;
			clear.disabled = true;
			try {
				var resp = await apiDelete('/log_clear');
				if (resp.code !== 0) throw new Error(resp.message || '请求失败');
				lastLogContent = '';
				fetchFailed = false;
				renderRows();
				showToast('日志已清空');
			} catch (err) { app.toast('清空失败：' + err.message, true); }
			finally { clearing = false; clear.disabled = false; }
		});

		var controls = E('div', { 'class': 'lynxdns-log-toolbar' }, [
			E('label', {}, [E('span', {}, '级别'), levelSelect]), E('label', {}, [E('span', {}, '分类'), catSelect]),
			E('div', { 'class': 'lynxdns-log-actions' }, [pause, latest, clear]), consoleStatus
		]);
		m.appendChild(E('div', { 'class': 'cbi-section lynxdns-log-list' }, [controls, logContainer]));
		m.appendChild(toolsSection);
		renderRows();
		var timer = setInterval(function() {
			if (!m.isConnected) { clearInterval(timer); return; }
			refreshLogs(false);
		}, 1000);
		return app.mount(m, '运行日志');
	}
});
