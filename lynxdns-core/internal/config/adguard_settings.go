package config

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

func validAdGuardUpstreams(values []string) ([]string, bool) {
	var out []string
	seen := make(map[string]bool)
	ok := true
	for _, addr := range values {
		addr = strings.TrimSpace(addr)
		if addr == "" || strings.HasPrefix(addr, "#") {
			continue
		}
		if ip, err := netip.ParseAddr(addr); err == nil && ip.Is6() && ip.Zone() == "" {
			addr = netip.AddrPortFrom(ip, 53).String()
		}
		if strings.ContainsAny(addr, " \t\r\n") || strings.HasPrefix(addr, "[/") || addr == "#" || ValidateUpstream(addr) != nil {
			ok = false
			continue
		}
		if !seen[addr] {
			out = append(out, addr)
			seen[addr] = true
		}
	}
	return out, ok && len(out) > 0
}

// The second upstream group can represent one additional ordered server set.
// All domain and client assignments share the same choice.
func (p *AdGuardImport) upstreamGroup(addresses []string) (string, bool) {
	if len(addresses) == 0 {
		return "", false
	}
	if slices.Equal(addresses, p.cfg.DNS.Domestic) {
		return "domestic", true
	}
	if p.alternate == nil {
		p.alternate = slices.Clone(addresses)
		p.cfg.DNS.Remote = slices.Clone(addresses)
	}
	if slices.Equal(addresses, p.alternate) {
		return "remote", true
	}
	return "", false
}

func (p *AdGuardImport) importDNS(source adGuardConfig) {
	addresses := source.DNS.Upstreams
	if strings.TrimSpace(source.DNS.File) != "" {
		addresses = nil
		p.disableDNS("dns.upstream_dns_file", "原配置使用外部文件指定上游；请手动复制对应地址。")
		if len(source.DNS.Upstreams) > 0 {
			p.note("dns.upstream_dns", "外部文件在源配置中优先，内联地址已跳过。")
		}
	}
	var defaults []string
	conditional := map[string][]string{}
	for i, line := range addresses {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[/") {
			defaults = append(defaults, line)
			continue
		}
		body, tail, ok := strings.Cut(line[2:], "/]")
		if !ok || body == "" || strings.TrimSpace(tail) == "" {
			p.disableDNS("dns.upstream_dns", fmt.Sprintf("第 %d 项的定向上游语法需人工转换。", i+1))
			continue
		}
		for _, domain := range strings.Split(body, "/") {
			domain = filters.NormalizeDomain(domain)
			if domain == "" {
				p.disableDNS("dns.upstream_dns", fmt.Sprintf("第 %d 项含特殊域名选择器。", i+1))
				continue
			}
			conditional[domain] = append(conditional[domain], strings.Fields(tail)...)
		}
	}
	global, allValid := validAdGuardUpstreams(defaults)
	if len(global) == 0 {
		p.disableDNS("dns.upstream_dns", "没有可用的默认上游，目标上游组留空。")
	} else {
		p.cfg.DNS.Domestic = global
		p.cfg.DNS.Remote = slices.Clone(global)
		if !allValid {
			p.note("dns.upstream_dns", "已跳过无法支持的全局上游。")
		}
	}
	p.Upstreams = len(global)
	if len(source.DNS.Bootstrap) > 0 {
		bootstrap, ok := validAdGuardUpstreams(source.DNS.Bootstrap)
		p.cfg.DNS.Bootstrap = bootstrap
		if !ok {
			p.note("dns.bootstrap_dns", "已跳过不可用的引导地址。")
		}
	}
	domains := make([]string, 0, len(conditional))
	for domain := range conditional {
		domains = append(domains, domain)
	}
	// The routing engine selects the first match. Put more specific rules first.
	sort.Slice(domains, func(i, j int) bool {
		if len(domains[i]) == len(domains[j]) {
			return domains[i] < domains[j]
		}
		return len(domains[i]) > len(domains[j])
	})
	for _, domain := range domains {
		routes := conditional[domain]
		group := "domestic"
		if len(routes) != 1 || routes[0] != "#" {
			upstreams, ok := validAdGuardUpstreams(routes)
			if !ok || slices.Contains(routes, "#") {
				p.disableDNS("dns.upstream_dns", "定向上游含不支持的协议或混合默认组。")
				continue
			}
			group, ok = p.upstreamGroup(upstreams)
			if !ok {
				p.disableDNS("dns.upstream_dns", "存在多于两组独立的定向上游，未转换的域需要人工分流。")
				continue
			}
		}
		kind := rules.TypeDomestic
		if group == "remote" {
			kind = rules.TypeRemote
		}
		p.routes = append(p.routes, rules.BundleRule{Type: kind, Domain: "." + domain})
	}
	p.Routes = len(p.routes)
}

func (s *adGuardSafeSearch) engines() []string {
	out := []string{}
	if s == nil || !s.Enabled {
		return out
	}
	providers := []struct {
		id string
		on *bool
	}{{"google", s.Google}, {"bing", s.Bing}, {"duckduckgo", s.Duck}, {"ecosia", s.Ecosia}, {"pixabay", s.Pixabay}, {"yandex", s.Yandex}, {"youtube", s.YouTube}}
	for _, p := range providers {
		if p.on == nil || *p.on {
			out = append(out, p.id)
		}
	}
	return out
}

func (p *AdGuardImport) importSettings(source adGuardConfig) {
	cfg := p.cfg
	if s := source.DNS.CacheEnabled; s != nil {
		cfg.Advanced.Cache.Enabled = *s
	}
	if s := source.DNS.CacheOptimistic; s != nil {
		cfg.Advanced.Cache.Lazy = *s
		if *s {
			p.note("dns.cache_optimistic", "已启用懒缓存，使用目标端的过期窗口和应答 TTL。")
		}
	}
	if raw := source.DNS.Timeout; raw != "" {
		d, err := time.ParseDuration(raw)
		if err == nil && d >= time.Second && d <= 300*time.Second && d%time.Second == 0 {
			cfg.Advanced.IdleTimeout = int(d / time.Second)
			p.note("dns.upstream_timeout", "已转换为单上游超时；多上游请求还受目标端总时限约束。")
		} else {
			p.note("dns.upstream_timeout", "目标支持 1–300 整秒，请人工核对。")
		}
	}
	for _, raw := range source.DNS.TrustedProxies {
		if prefix, ok := filters.ClientPrefix(raw); ok && prefix.Bits() > 0 {
			cfg.Server.Encrypted.TrustedProxies = append(cfg.Server.Encrypted.TrustedProxies, prefix.Masked().String())
		} else {
			p.note("dns.trusted_proxies", "已跳过无效或全网代理地址。")
		}
	}
	if s := source.Filtering.UpdateHours; s != nil {
		if *s >= 0 && *s <= 168 {
			cfg.Geo.AdFilterUpdateHours = s
		} else {
			p.note("filtering.filters_update_interval", "源周期超出 0–168 小时，迁移后保持手动刷新。")
		}
	}
	cfg.Advanced.ClientDefaults.Filtering = source.Filtering.Enabled
	safe, path := source.Filtering.SafeSearch, "filtering.safe_search"
	if safe == nil {
		safe, path = source.Filtering.LegacySafeSearch, "filtering.safesearch"
	}
	if safe != nil {
		cfg.Advanced.Family.Engines = safe.engines()
		on := len(cfg.Advanced.Family.Engines) > 0
		cfg.Advanced.Family.SafeSearch = on
		if on {
			p.note(path, "已转换各搜索服务开关；请核对地区域名及本地家庭黑名单的优先级。")
		}
		cfg.Advanced.ClientDefaults.Family = &on
	}
	if s := source.Filtering.Protection; s != nil && !*s {
		cfg.Advanced.ClientDefaults.Filtering = s
		cfg.Advanced.ClientDefaults.Family = s
	}
	if v := source.Log.Verbose; v != nil && *v {
		cfg.Log.Level = "debug"
	}
	if source.DNS.Anonymous {
		cfg.Log.QueryPrivacy = "redacted"
		p.note("dns.anonymize_client_ip", "目标端同时隐藏域名、客户端及应答详情。")
	}
	if raw := source.Statistics.Interval; raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			p.note("statistics.interval", "统计窗口需要人工复核。")
		} else {
			days := int(d / (24 * time.Hour))
			p.statisticsDays = min(max(days, 1), storage.MaxOverviewRetentionDays)
			if d != time.Duration(p.statisticsDays)*24*time.Hour {
				p.note("statistics.interval", "统计窗口已取为目标支持的 1–90 个整日。")
			}
			if days < 1 {
				cfg.Log.QueryPrivacy = "redacted"
				p.note("statistics.interval", "源统计窗口短于一天，目标统计已隐藏查询身份。")
			}
		}
	}
	if s := source.Statistics.Enabled; s != nil && !*s {
		cfg.Log.QueryPrivacy = "redacted"
		p.note("statistics.enabled", "目标端仍保留匿名总量；已隐藏身份记录。")
	}
	if source.Statistics.IgnoredEnabled && len(source.Statistics.Ignored) > 0 {
		cfg.Log.QueryPrivacy = "redacted"
		p.note("statistics.ignored", "目标端已隐藏统计与查询身份。")
	}
	if s := source.QueryLog.FileEnabled; s != nil {
		cfg.Log.PersistQueries = *s
	}
	if s := source.QueryLog.Enabled; s != nil && !*s {
		cfg.Log.QueryPrivacy = "off"
	}
	if raw := source.QueryLog.Interval; raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 || d%time.Second != 0 {
			cfg.Log.PersistQueries = false
			p.note("querylog.interval", "保留时长需要人工复核，磁盘查询历史已关闭。")
		} else {
			cfg.Log.QueryRetention = int(min(d/time.Second, MaxQueryRetentionSeconds))
			if d/time.Second > MaxQueryRetentionSeconds {
				p.note("querylog.interval", "保留期超过目标设备可表示的秒数，已取最大值。")
			}
		}
	}
	if source.QueryLog.IgnoredEnabled && len(source.QueryLog.Ignored) > 0 {
		cfg.Log.QueryPrivacy = "off"
		p.note("querylog.ignored", "为保留查询排除要求，目标端已关闭全部查询记录。")
	}
	for _, client := range source.Clients.Persistent {
		if client.IgnoreQueryLog {
			cfg.Log.QueryPrivacy = "off"
			p.note("clients.persistent[].ignore_querylog", "源客户端要求排除查询记录，目标端已关闭全部查询记录。")
			break
		}
	}
	for _, client := range source.Clients.Persistent {
		if client.IgnoreStatistics && cfg.Log.QueryPrivacy != "off" {
			cfg.Log.QueryPrivacy = "redacted"
			p.note("clients.persistent[].ignore_statistics", "源客户端要求排除统计，目标端已关闭全部查询身份记录并保留匿名总量。")
			break
		}
	}
	if cfg.Log.QueryPrivacy == "off" {
		cfg.Log.PersistQueries = false
	}
}

func (p *AdGuardImport) rewriteLines(source adGuardConfig) []string {
	items := source.Filtering.Rewrites
	if len(items) == 0 {
		return nil
	}
	if enabled := source.Filtering.RewritesEnabled; enabled != nil && !*enabled {
		p.note("filtering.rewrites_enabled", "源配置已停用 DNS 重写，目标配置保留停用状态。")
		return nil
	}
	// AGH chooses the most specific legacy rewrite; general filter rewrites can
	// combine matches. Skip broad/conflicting owners whose precedence differs.
	wildcards := map[string]bool{}
	excluded := map[string]bool{}
	duplicateWild := map[string]bool{}
	for _, r := range items {
		if r.Enabled != nil && !*r.Enabled {
			continue
		}
		if base, ok := strings.CutPrefix(r.Domain, "*."); ok {
			base = filters.NormalizeDomain(base)
			if wildcards[base] {
				duplicateWild[base] = true
			}
			wildcards[base] = true
		}
	}
	for _, r := range items {
		if r.Enabled != nil && !*r.Enabled {
			continue
		}
		value, wild := strings.CutPrefix(r.Domain, "*.")
		domain := filters.NormalizeDomain(value)
		key := domain
		if wild {
			key = "*." + domain
		}
		if r.Answer == "A" || r.Answer == "AAAA" || filters.NormalizeDomain(r.Answer) == domain {
			excluded[key] = true
		}
		for _, parent, ok := strings.Cut(domain, "."); ok; _, parent, ok = strings.Cut(parent, ".") {
			if wildcards[parent] {
				excluded["*."+parent] = true
			}
		}
	}
	var lines []string
	for i, r := range items {
		if r.Enabled != nil && !*r.Enabled {
			p.note("filtering.rewrites[].enabled", fmt.Sprintf("第 %d 项重写已停用，已跳过。", i+1))
			continue
		}
		base, wild := strings.CutPrefix(r.Domain, "*.")
		base = filters.NormalizeDomain(base)
		owner := base
		if wild {
			owner = "*." + base
		}
		if base == "" || excluded[owner] || wild && duplicateWild[base] {
			p.note("filtering.rewrites[].domain", fmt.Sprintf("第 %d 项涉及无效域名、透传或重叠优先级，需人工复核。", i+1))
			continue
		}
		answer := strings.TrimSpace(r.Answer)
		if ip, err := netip.ParseAddr(answer); err == nil && ip.Zone() == "" {
			answer = ip.String()
		} else {
			answer = filters.NormalizeDomain(answer)
			if answer == "" {
				p.note("filtering.rewrites[].answer", fmt.Sprintf("第 %d 个重写应答无法转换。", i+1))
				continue
			}
			answer = "NOERROR;CNAME;" + answer
		}
		line := "|" + owner + "|$dnsrewrite=" + answer
		lines = append(lines, line)
	}
	p.Rewrites = len(lines)
	if len(lines) > 0 {
		p.note("filtering.rewrites[].domain", "已生成 DNS 重写规则；客户端关闭过滤或遇到白名单时，目标端的重写优先级可能不同。")
	}
	return lines
}
