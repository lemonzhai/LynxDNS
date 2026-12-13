package config

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// AdGuardField describes one source setting (or an entire unsupported section).
// Values and credential-bearing input strings are never included in this report.
type AdGuardField struct {
	Source string `json:"source"`
	Status string `json:"status"`
	Target string `json:"target,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func adGuardChild(parent *yaml.Node, key string) *yaml.Node {
	var fields map[string]yaml.Node
	if err := parent.Decode(&fields); err != nil {
		return nil
	}
	n, ok := fields[key]
	if !ok {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return &n
}

var adGuardTargets = map[string]string{
	"filtering.blocking_mode":                          "advanced.protection.blocking_mode",
	"filtering.blocked_response_ttl":                   "advanced.protection.blocked_response_ttl",
	"filtering.blocking_ipv4":                          "advanced.protection.blocking_ipv4",
	"filtering.blocking_ipv6":                          "advanced.protection.blocking_ipv6",
	"filtering.protection_disabled_until":              "advanced.protection.paused_until",
	"filtering.safebrowsing_enabled":                   "advanced.client_defaults.safe_browsing",
	"filtering.parental_enabled":                       "advanced.client_defaults.parental",
	"filtering.blocked_services":                       "advanced.client_defaults.blocked_services",
	"clients.persistent[].blocked_services":            "advanced.filter_clients.policy.blocked_services",
	"clients.persistent[].use_global_blocked_services": "advanced.filter_clients.policy.blocked_services",
	"clients.persistent[].safebrowsing_enabled":        "advanced.filter_clients.policy.safe_browsing",
	"clients.persistent[].parental_enabled":            "advanced.filter_clients.policy.parental",
	"dns.allowed_clients":                              "advanced.access.allowed_clients",
	"dns.disallowed_clients":                           "advanced.access.disallowed_clients",
	"dns.blocked_hosts":                                "advanced.access.blocked_hosts",
	"dns.refuse_any":                                   "advanced.access.refuse_any",
	"dns.ratelimit":                                    "advanced.access.ratelimit",
	"dns.ratelimit_whitelist":                          "advanced.access.ratelimit_whitelist",
	"dns.ratelimit_subnet_len_ipv4":                    "advanced.access.ratelimit_subnet_len_ipv4",
	"dns.ratelimit_subnet_len_ipv6":                    "advanced.access.ratelimit_subnet_len_ipv6",
	"dns.aaaa_disabled":                                "advanced.protection.aaaa_disabled",
	"dns.bogus_nxdomain":                               "advanced.protection.bogus_nxdomain",
	"dns.hostsfile_enabled":                            "advanced.protection.hostsfile_enabled",
	"dns.upstream_dns":                                 "dns.domestic / dns.remote / rules.json",
	"dns.bootstrap_dns":                                "dns.bootstrap",
	"dns.upstream_timeout":                             "advanced.idle_timeout",
	"dns.cache_enabled":                                "advanced.cache.enabled",
	"dns.cache_optimistic":                             "advanced.cache.lazy",
	"dns.trusted_proxies":                              "server.encrypted.trusted_proxies",
	"dns.anonymize_client_ip":                          "log.query_privacy",
	"querylog.enabled":                                 "log.query_privacy",
	"querylog.file_enabled":                            "log.persist_queries",
	"querylog.interval":                                "log.query_retention_seconds",
	"statistics.interval":                              "statistics/retention.json",
	"log.verbose":                                      "log.level",
	"filtering.protection_enabled":                     "advanced.client_defaults",
	"filtering.filtering_enabled":                      "advanced.client_defaults.filtering",
	"filtering.safe_search":                            "advanced.family.safe_search",
	"filtering.safesearch":                             "advanced.family.safe_search",
	"filtering.filters_update_interval":                "geo.ad_filter_update_hours",
	"filtering.rewrites_enabled":                       "filter-lists/custom-rules.txt",
	"filtering.rewrites[].enabled":                     "filter-lists/custom-rules.txt",
	"filtering.rewrites[].domain":                      "filter-lists/custom-rules.txt",
	"filtering.rewrites[].answer":                      "filter-lists/custom-rules.txt",
	"user_rules":                                       "filter-lists/custom-rules.txt",
	"filters[].url":                                    "filter-lists/sources.json",
	"filters[].name":                                   "filter-lists/sources.json",
	"filters[].enabled":                                "filter-lists/sources.json",
	"whitelist_filters[].url":                          "filter-lists/sources.json",
	"whitelist_filters[].name":                         "filter-lists/sources.json",
	"whitelist_filters[].enabled":                      "filter-lists/sources.json",
	"clients.persistent[].name":                        "advanced.filter_clients.name",
	"clients.persistent[].ids":                         "advanced.filter_clients.addresses / macs / client_id",
	"clients.persistent[].tags":                        "advanced.filter_clients.tags",
	"clients.persistent[].upstreams":                   "advanced.filter_clients.policy.upstream",
	"clients.persistent[].filtering_enabled":           "advanced.filter_clients.policy.filtering",
	"clients.persistent[].use_global_settings":         "advanced.filter_clients.policy",
	"clients.persistent[].safe_search":                 "advanced.filter_clients.policy.search_engines",
}
var adGuardReasons = map[string]string{
	"schema_version":                         "源文件格式版本仅用于标识。",
	"filters[].id":                           "新清单使用独立 ID。",
	"whitelist_filters[].id":                 "新清单使用独立 ID。",
	"clients.persistent[].uid":               "新客户端按名称与身份注册。",
	"http":                                   "管理入口保持本机独立监听；请在目标端配置地址和认证。",
	"users":                                  "请为新控制台设置独立密码。",
	"tls":                                    "证书与私钥由管理员在新设备配置。",
	"dhcp":                                   "请在现有 DHCP 服务中保留租约与地址段。",
	"dns.bind_hosts":                         "新配置使用独立的本机监听。",
	"dns.port":                               "新配置使用独立的本机端口。",
	"dns.serve_plain_dns":                    "需确认新设备的入站协议。",
	"dns.max_goroutines":                     "此项限制全局并发，LynxDNS 的上游并发设置作用域不同。",
	"dns.cache_size":                         "源缓存按字节计量，目标缓存按条目计量。",
	"dns.cache_ttl_max":                      "源设置控制缓存时长，目标端的 client_ttl_max 只影响返回终端的 TTL。",
	"dns.fallback_dns":                       "需在目标端核对上游组失败与重试策略。",
	"dns.upstream_dns_file":                  "导入仅处理所提供的 YAML；外部上游文件需人工迁移。",
	"querylog.ignored":                       "源查询日志排除条件需人工确认。",
	"querylog.ignored_enabled":               "存在有效排除条件时，迁移会关闭目标查询记录。",
	"clients.persistent[].ignore_querylog":   "存在客户端排除时，迁移会关闭目标查询记录。",
	"clients.persistent[].ignore_statistics": "客户端统计排除需要人工复核。",
	"statistics":                             "统计窗口、排除项与已有归档需在目标端复核。",
}
var scannedAGHMappings = map[string]bool{
	"":                     true,
	"dns":                  true,
	"filtering":            true,
	"clients":              true,
	"log":                  true,
	"querylog":             true,
	"statistics":           true,
	"filters[]":            true,
	"whitelist_filters[]":  true,
	"clients.persistent[]": true,
	"filtering.rewrites[]": true,
}
var scannedAGHSequences = map[string]bool{
	"filters":            true,
	"whitelist_filters":  true,
	"clients.persistent": true,
	"filtering.rewrites": true,
}

func safeAGHKey(s string) string {
	if len(s) == 0 || len(s) > 64 || strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') }) {
		return "<unknown>"
	}
	return s
}

func (p *AdGuardImport) inventory(root *yaml.Node) error {
	fields := map[string]AdGuardField{}
	var visit func(string, *yaml.Node) error
	visit = func(path string, node *yaml.Node) error {
		if node.Kind == yaml.AliasNode {
			node = node.Alias
		}
		if node == nil {
			return fmt.Errorf("YAML 引用无效")
		}
		if scannedAGHMappings[path] && node.Kind == yaml.MappingNode && len(node.Content) > 0 {
			// Let the same decoder as the typed import resolve aliases and
			// merges. Explicit keys override inherited settings in both views.
			var effective map[string]yaml.Node
			if err := node.Decode(&effective); err != nil {
				return fmt.Errorf("AdGuard Home 的 YAML 设置或引用无效")
			}
			for name, child := range effective {
				key := safeAGHKey(name)
				if path != "" {
					key = path + "." + key
				}
				if err := visit(key, &child); err != nil {
					return err
				}
			}
			return nil
		}
		if scannedAGHSequences[path] && node.Kind == yaml.SequenceNode && len(node.Content) > 0 {
			for _, item := range node.Content {
				if err := visit(path+"[]", item); err != nil {
					return err
				}
			}
			return nil
		}
		f := AdGuardField{Source: path, Status: "review", Reason: adGuardReasons[path]}
		if target, ok := adGuardTargets[path]; ok {
			f.Target = target
			f.Status = "mapped"
			if node.ShortTag() == "!!null" {
				f.Status = "ignored"
				f.Reason = "空值继承目标端默认设置。"
			}
		} else if scannedAGHSequences[path] && node.Kind == yaml.SequenceNode {
			f.Status = "mapped"
			f.Reason = "源清单为空。"
		} else {
			switch path {
			case "schema_version", "filters[].id", "whitelist_filters[].id", "clients.persistent[].uid":
				f.Status = "ignored"
			}
			if f.Reason == "" {
				f.Reason = "需要人工核对该字段及其子项。"
			}
		}
		fields[path] = f
		return nil
	}
	if err := visit("", root); err != nil {
		return err
	}
	for _, f := range fields {
		p.Fields = append(p.Fields, f)
	}
	sort.Slice(p.Fields, func(i, j int) bool { return p.Fields[i].Source < p.Fields[j].Source })
	p.fieldIndex = make(map[string]int, len(p.Fields))
	for i := range p.Fields {
		p.fieldIndex[p.Fields[i].Source] = i
	}
	return nil
}

func (p *AdGuardImport) note(path, msg string) {
	if i, ok := p.fieldIndex[path]; ok && p.Fields[i].Status == "mapped" {
		p.Fields[i].Status = "partial"
		p.Fields[i].Reason = msg
	}
	if len(p.Warnings) < 64 {
		p.Warnings = append(p.Warnings, path+" — "+msg)
	} else {
		p.extraWarnings++
	}
}

func (p *AdGuardImport) disableDNS(path, msg string) {
	p.cfg.Server.Enabled = false
	p.note(path, msg+" 新配置已关闭 DNS 监听，请核对迁移差异后启用。")
}
