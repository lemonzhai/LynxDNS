'use strict';
'require view';
'require view.lynxdns.ui as app';
'require ui';

var apiBase;
var geositeRemoteList, geositeDomesticList, geositeAdFilterList, geoipRemoteList;

function apiCall(method, path, data) {
	return app.request(apiBase, method, path, data);
}

function apiGet(p) { return apiCall('GET', p, null); }
function apiPatch(p, d) { return apiCall('PATCH', p, d); }

function showToast(msg) { app.toast(msg); }

function fieldRow(label, content) {
	return E('div', { 'class': 'cbi-value' }, [
		E('label', { 'class': 'cbi-value-title' }, label),
		E('div', { 'class': 'cbi-value-field' }, (typeof content === 'string') ? [E('span', {}, content)] : [content])
	]);
}

function createTagList(items, suggestions, placeholder) {
	var container = E('div', { 'class': 'routing-list-container', 'style': 'margin-bottom:5px' });
	var list = Array.isArray(items) ? items : [];

	function renderItem(tag) {
		var row = E('div', { 'style': 'display:flex;margin-bottom:4px;gap:4px;align-items:center' }, [
			E('input', {
				'type': 'text', 'class': 'cbi-input-text',
				'value': tag, 'placeholder': placeholder
			}),
			E('button', {
				'class': 'cbi-button cbi-button-remove',
				'type': 'button', 'aria-label': '删除此项', 'style': 'min-width:30px',
				'click': function() { row.remove(); addBtn.focus(); }
			}, '×')
		]);
		container.insertBefore(row, addBtn || null);
		if (addBtn) row.querySelector('input').focus();
	}

	list.forEach(renderItem);

	var addBtn = E('button', {
		'class': 'cbi-button cbi-button-add',
		'type': 'button',
		'click': function() { renderItem(''); }
	}, '添加');
	container.appendChild(addBtn);

	if (suggestions && suggestions.length > 0) {
		var suggestDiv = E('div', { 'style': 'display:flex;flex-wrap:wrap;gap:4px;margin-top:6px' });
		suggestions.forEach(function(s) {
			var btn = E('button', {
				'class': 'cbi-button',
				'type': 'button',
				'style': 'font-size:11px;padding:2px 8px'
			}, s);
			btn.addEventListener('click', function() {
				var inputs = container.querySelectorAll('input[type="text"]');
				var exists = false;
				inputs.forEach(function(inp) {
					if (inp.value.trim() === s) exists = true;
				});
				if (!exists) renderItem(s);
			});
			suggestDiv.appendChild(btn);
		});
		container.appendChild(suggestDiv);
	}

	container.getValues = function() {
		var inputs = container.querySelectorAll('input[type="text"]');
		var vals = [];
		inputs.forEach(function(inp) {
			if (inp.value.trim()) vals.push(inp.value.trim());
		});
		return vals;
	};

	return container;
}

return view.extend({
	load: function() {
		apiBase = L.url('admin/services/lynxdns/api');
		return apiGet('/config').catch(function() { return { code: 500 }; });
	},

	render: function(data) {

		var config = (data && data.code === 0) ? data.data : {};
		var routing = config.routing || {};
		var geosite = routing.geosite || {};
		var geoip = routing.geoip || {};

		var m = E('div', { 'class': 'cbi-map lynxdns-page-routing' });



		geositeRemoteList = createTagList(
			geosite.remote || ['geolocation-!cn', 'google', 'github', 'gfw'],
			['geolocation-!cn', 'google', 'github', 'gfw', 'telegram', 'twitter', 'facebook', 'netflix', 'spotify', 'microsoft', 'apple', 'tld-cn'],
			'例如 geolocation-!cn'
		);
		var geositeRemoteSection = E('fieldset', { 'class': 'cbi-section' }, [
			E('legend', {}, 'GeoSite - 远程 DNS')
		]);
		geositeRemoteSection.appendChild(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '分类列表'),
			E('div', { 'class': 'cbi-value-field' }, [geositeRemoteList])
		]));
		m.appendChild(geositeRemoteSection);

		geositeDomesticList = createTagList(
			geosite.domestic || ['cn', 'apple-cn', 'google-cn'],
			['cn', 'cn-apps', 'apple-cn', 'google-cn', 'tld-cn', 'bilibili', 'taobao', 'baidu', 'alibaba', 'tencent', '163'],
			'例如 cn'
		);
		var geositeDomesticSection = E('fieldset', { 'class': 'cbi-section' }, [
			E('legend', {}, 'GeoSite - 国内 DNS')
		]);
		geositeDomesticSection.appendChild(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '分类列表'),
			E('div', { 'class': 'cbi-value-field' }, [geositeDomesticList])
		]));
		m.appendChild(geositeDomesticSection);

		geositeAdFilterList = createTagList(
			geosite.ad_filter || ['category-ads-all'],
			['category-ads-all', 'category-ads', 'gfw', 'adguard-dns-filter'],
			'例如 category-ads-all'
		);
		var geositeAdFilterSection = E('fieldset', { 'class': 'cbi-section' }, [
			E('legend', {}, 'GeoSite - 广告拦截')
		]);
		geositeAdFilterSection.appendChild(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '分类列表'),
			E('div', { 'class': 'cbi-value-field' }, [geositeAdFilterList])
		]));
		m.appendChild(geositeAdFilterSection);

		geoipRemoteList = createTagList(
			geoip.remote || ['!cn'],
			['!cn', 'us', 'jp', 'kr', 'de', 'gb', 'sg', 'hk', 'tw'],
			'例如 !cn'
		);
		var geoipRemoteSection = E('fieldset', { 'class': 'cbi-section' }, [
			E('legend', {}, 'GeoIP - 远程 DNS')
		]);
		geoipRemoteSection.appendChild(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '分类列表'),
			E('div', { 'class': 'cbi-value-field' }, [geoipRemoteList])
		]));
		m.appendChild(geoipRemoteSection);

		if (!data || data.code !== 0) app.block(m);
		m.lynxdnsSave = this.saveSettings.bind(this);
		return app.mount(m, '分流规则');
	},

	saveSettings: function(ev) {
		if (!app.validate()) return Promise.resolve();
		var patchData = {
			routing: {
				geosite: {
					remote: geositeRemoteList.getValues(),
					domestic: geositeDomesticList.getValues(),
					ad_filter: geositeAdFilterList.getValues()
				},
				geoip: {
					remote: geoipRemoteList.getValues()
				}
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
