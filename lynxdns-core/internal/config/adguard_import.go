package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/lynxdns/lynxdns-core/internal/storage"
	"gopkg.in/yaml.v3"
)

const MaxAdGuardImportBytes = 2 << 20

type adGuardList struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	Enabled bool   `yaml:"enabled"`
}

type adGuardSafeSearch struct {
	Duck    *bool `yaml:"duckduckgo"`
	Ecosia  *bool `yaml:"ecosia"`
	Pixabay *bool `yaml:"pixabay"`
	Yandex  *bool `yaml:"yandex"`
	YouTube *bool `yaml:"youtube"`
	Enabled bool  `yaml:"enabled"`
	Google  *bool `yaml:"google"`
	Bing    *bool `yaml:"bing"`
}

type adGuardClient struct {
	Blocked           *adGuardServices   `yaml:"blocked_services"`
	InheritServices   *bool              `yaml:"use_global_blocked_services"`
	SafeBrowsing      *bool              `yaml:"safebrowsing_enabled"`
	Parental          *bool              `yaml:"parental_enabled"`
	Name              string             `yaml:"name"`
	IDs               []string           `yaml:"ids"`
	Tags              []string           `yaml:"tags"`
	UseGlobalSettings bool               `yaml:"use_global_settings"`
	Filtering         *bool              `yaml:"filtering_enabled"`
	SafeSearch        *adGuardSafeSearch `yaml:"safe_search"`
	Upstreams         []string           `yaml:"upstreams"`
	IgnoreQueryLog    bool               `yaml:"ignore_querylog"`
	IgnoreStatistics  bool               `yaml:"ignore_statistics"`
}

type adGuardRewrite struct {
	Domain  string `yaml:"domain"`
	Answer  string `yaml:"answer"`
	Enabled *bool  `yaml:"enabled"`
}

type adGuardConfig struct {
	DNS struct {
		AccessConfig    `yaml:",inline"`
		DisableAAAA     bool     `yaml:"aaaa_disabled"`
		Bogus           []string `yaml:"bogus_nxdomain"`
		Hosts           bool     `yaml:"hostsfile_enabled"`
		DDR             bool     `yaml:"handle_ddr"`
		Upstreams       []string `yaml:"upstream_dns"`
		File            string   `yaml:"upstream_dns_file"`
		Bootstrap       []string `yaml:"bootstrap_dns"`
		Timeout         string   `yaml:"upstream_timeout"`
		CacheEnabled    *bool    `yaml:"cache_enabled"`
		CacheOptimistic *bool    `yaml:"cache_optimistic"`
		TrustedProxies  []string `yaml:"trusted_proxies"`
		Anonymous       bool     `yaml:"anonymize_client_ip"`
	} `yaml:"dns"`
	Filters    []adGuardList `yaml:"filters"`
	Allowlists []adGuardList `yaml:"whitelist_filters"`
	UserRules  []string      `yaml:"user_rules"`
	Clients    struct {
		Persistent []adGuardClient `yaml:"persistent"`
	} `yaml:"clients"`
	Filtering struct {
		Blocked          *adGuardServices   `yaml:"blocked_services"`
		Mode             string             `yaml:"blocking_mode"`
		IPv4             string             `yaml:"blocking_ipv4"`
		IPv6             string             `yaml:"blocking_ipv6"`
		TTL              *uint32            `yaml:"blocked_response_ttl"`
		SafeBrowsing     *bool              `yaml:"safebrowsing_enabled"`
		Parental         *bool              `yaml:"parental_enabled"`
		Paused           string             `yaml:"protection_disabled_until"`
		Enabled          *bool              `yaml:"filtering_enabled"`
		Protection       *bool              `yaml:"protection_enabled"`
		SafeSearch       *adGuardSafeSearch `yaml:"safe_search"`
		LegacySafeSearch *adGuardSafeSearch `yaml:"safesearch"`
		UpdateHours      *int               `yaml:"filters_update_interval"`
		Rewrites         []adGuardRewrite   `yaml:"rewrites"`
		RewritesEnabled  *bool              `yaml:"rewrites_enabled"`
	} `yaml:"filtering"`
	QueryLog struct {
		Enabled        *bool    `yaml:"enabled"`
		FileEnabled    *bool    `yaml:"file_enabled"`
		Interval       string   `yaml:"interval"`
		IgnoredEnabled bool     `yaml:"ignored_enabled"`
		Ignored        []string `yaml:"ignored"`
	} `yaml:"querylog"`
	Statistics struct {
		Enabled        *bool    `yaml:"enabled"`
		Interval       string   `yaml:"interval"`
		IgnoredEnabled bool     `yaml:"ignored_enabled"`
		Ignored        []string `yaml:"ignored"`
	} `yaml:"statistics"`
	Log struct {
		Verbose *bool `yaml:"verbose"`
	} `yaml:"log"`
}

type AdGuardImport struct {
	Upstreams     int            `json:"upstreams"`
	Subscriptions int            `json:"subscriptions"`
	Clients       int            `json:"clients"`
	CustomRules   int            `json:"custom_rules"`
	Rewrites      int            `json:"rewrites"`
	Routes        int            `json:"routes"`
	Fields        []AdGuardField `json:"fields"`
	Warnings      []string       `json:"warnings"`

	cfg                *FullConfig
	lists              []filters.SourceInput
	rules              string
	routes             []rules.BundleRule
	fieldIndex         map[string]int
	extraWarnings      int
	alternate          []string
	statisticsDays     int
	writeListenerFiles func(string, *FullConfig) error
}

// PreviewAdGuard parses one document offline. Parse and validation errors are
// deliberately independent of input values, which can include credentials.
func PreviewAdGuard(reader io.Reader) (*AdGuardImport, error) {
	data, err := io.ReadAll(io.LimitReader(reader, MaxAdGuardImportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxAdGuardImportBytes {
		return nil, fmt.Errorf("AdGuard Home 配置超过 2 MiB")
	}
	var doc, trailing yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("请提供一份 AdGuard Home YAML 映射配置")
	}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("迁移一次只接受一份 YAML 文档")
	}
	root := doc.Content[0]
	if dns := adGuardChild(root, "dns"); dns == nil || dns.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("AdGuard Home 配置需要 dns 设置")
	}
	var source adGuardConfig
	if root.Decode(&source) != nil {
		return nil, fmt.Errorf("AdGuard Home 字段类型、重复键或 YAML 引用无效")
	}

	cfg := DefaultConfig()
	cfg.API.Secret = GenerateSecret()
	cfg.Server.Enabled = true
	cfg.Server.ListenAddr = "127.0.0.1"
	cfg.DNS = DNSConfig{Default: "domestic", Domestic: []string{}, Remote: []string{}, Bootstrap: []string{}}
	cfg.Routing = RoutingConfig{}
	cfg.Geo.AutoUpdate = false
	cfg.Advanced.AdFilter.Enabled = false
	disabled, none := false, 0
	cfg.Geo.AdFilterEnabled = &disabled
	cfg.Geo.AdFilterUpdateHours = &none
	cfg.Log.QueryLevel = "off"
	plan := &AdGuardImport{cfg: cfg, Warnings: []string{"新配置使用本机 5334 端口及独立管理凭据。启用前请核对需要人工处理的字段。"}}
	if err := plan.inventory(root); err != nil {
		return nil, err
	}
	plan.importDNS(source)
	plan.importLists(source)
	plan.importSettings(source)
	plan.importProtection(source)
	plan.importClients(source)
	uniqueUpstreams := make(map[string]bool)
	for _, group := range [][]string{cfg.DNS.Domestic, cfg.DNS.Remote} {
		for _, addr := range group {
			uniqueUpstreams[addr] = true
		}
	}
	plan.Upstreams = len(uniqueUpstreams)
	if err := plan.importRules(source); err != nil {
		return nil, err
	}
	if plan.extraWarnings > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("另有 %d 条同类提示；按字段汇总的状态见 fields。", plan.extraWarnings))
	}
	if Validate(cfg) != nil {
		return nil, fmt.Errorf("转换后的配置未通过 LynxDNS 校验，请检查客户端与上游设置")
	}
	return plan, nil
}

func (p *AdGuardImport) importLists(source adGuardConfig) {
	seen := make(map[string]int)
	for i, lists := range [][]adGuardList{source.Filters, source.Allowlists} {
		kind, path := filters.Block, "filters[].url"
		if i == 1 {
			kind, path = filters.Allow, "whitelist_filters[].url"
		}
		for n, list := range lists {
			address := strings.TrimSpace(list.URL)
			parsed, err := url.Parse(address)
			if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || len(address) > 2048 {
				p.note(path, fmt.Sprintf("第 %d 项不是支持的 HTTP(S) 订阅，已跳过。", n+1))
				continue
			}
			key := string(kind) + "\x00" + address
			if at, ok := seen[key]; ok {
				p.lists[at].Enabled = p.lists[at].Enabled || list.Enabled
				p.note(path, fmt.Sprintf("第 %d 项地址重复，已合并并保留启用状态。", n+1))
				continue
			}
			if len(p.lists) == filters.MaxSources {
				p.note(path, fmt.Sprintf("清单来源已达 %d 份上限，其余来源需人工取舍。", filters.MaxSources))
				break
			}
			name := []rune(strings.TrimSpace(list.Name))
			if len(name) == 0 {
				name = []rune(parsed.Hostname())
			}
			if len(name) > 80 {
				p.note(strings.TrimSuffix(path, "url")+"name", fmt.Sprintf("第 %d 项名称已截取前 80 个字符。", n+1))
			}
			seen[key] = len(p.lists)
			p.lists = append(p.lists, filters.SourceInput{URL: address, Name: string(name[:min(len(name), 80)]), Kind: kind, Enabled: list.Enabled})
		}
	}
	p.Subscriptions = len(p.lists)
}

func (p *AdGuardImport) importClients(source adGuardConfig) {
	usedIDs := map[string]bool{}
	usedMACs := map[string]bool{}
	for index, c := range source.Clients.Persistent {
		dst := FilterClientConfig{Name: strings.TrimSpace(c.Name)}
		if dst.Name == "" || strings.ContainsAny(dst.Name, "\r\n") {
			p.note("clients.persistent[].name", fmt.Sprintf("第 %d 个客户端的名称无效，已跳过。", index+1))
			continue
		}
		var certificateIDs []string
		for _, v := range c.IDs {
			id := strings.TrimSpace(v)
			if ip, err := netip.ParseAddr(id); err == nil && ip.Zone() == "" {
				dst.Addresses = append(dst.Addresses, ip.String())
				continue
			}
			if prefix, err := netip.ParsePrefix(id); err == nil {
				dst.Addresses = append(dst.Addresses, prefix.Masked().String())
				continue
			}
			mac, macErr := net.ParseMAC(id)
			if macErr == nil && len(mac) == 6 && mac[0]&1 == 0 && !usedMACs[mac.String()] && mac.String() != "00:00:00:00:00:00" {
				dst.MACs = append(dst.MACs, mac.String())
				usedMACs[mac.String()] = true
				p.cfg.Advanced.Discovery.DHCPLeases = true
				p.note("clients.persistent[].ids", "MAC 使用本地 dnsmasq 租约匹配，请核对设备是否由本机分配 IPv4。")
				continue
			}
			if macErr != nil && ValidClientID(id) && !usedIDs[id] {
				certificateIDs = append(certificateIDs, id)
				usedIDs[id] = true
			} else {
				p.note("clients.persistent[].ids", fmt.Sprintf("第 %d 个客户端包含无法对应的标识，已跳过该标识。", index+1))
			}
		}
		if len(certificateIDs) > 0 {
			dst.ClientID = certificateIDs[0]
			p.note("clients.persistent[].ids", fmt.Sprintf("第 %d 个客户端的 %d 个 ClientID 已分别关联证书档案；加密入站需要同名证书和客户端 CA。", index+1, len(certificateIDs)))
		}
		if len(dst.Addresses)+len(dst.MACs) == 0 && dst.ClientID == "" {
			p.note("clients.persistent[].ids", fmt.Sprintf("第 %d 个客户端缺少有效身份，已跳过。", index+1))
			continue
		}
		for _, tag := range c.Tags {
			if filters.ValidClientTag(tag) {
				dst.Tags = append(dst.Tags, tag)
			} else {
				p.note("clients.persistent[].tags", fmt.Sprintf("第 %d 个客户端有无法识别的标签。", index+1))
			}
		}
		if c.InheritServices != nil && !*c.InheritServices {
			dst.Policy.Services = p.importServices(c.Blocked, "clients.persistent[].blocked_services")
			if dst.Policy.Services == nil {
				dst.Policy.Services = &ServicePolicy{IDs: []string{}}
			}
		} else if c.InheritServices == nil && c.Blocked != nil {
			dst.Policy.Services = p.importServices(c.Blocked, "clients.persistent[].blocked_services")
		}
		if !c.UseGlobalSettings {
			dst.Policy.SafeBrowsing = c.SafeBrowsing
			dst.Policy.Parental = c.Parental
			p.reviewCategories(c.SafeBrowsing, c.Parental, "clients.persistent[].")
			dst.Policy.Filtering = c.Filtering
			if c.SafeSearch != nil {
				providers := c.SafeSearch.engines()
				dst.Policy.SearchEngines = &providers
				family := len(providers) != 0
				dst.Policy.Family = &family
			}
		}

		if len(c.Upstreams) > 0 {
			addresses, ok := validAdGuardUpstreams(c.Upstreams)
			group, canUse := "", false
			if ok {
				group, canUse = p.upstreamGroup(addresses)
			}
			if !ok || !canUse {
				p.disableDNS("clients.persistent[].upstreams", fmt.Sprintf("第 %d 个客户端的专用上游无法自动对应。", index+1))
			} else {
				dst.Policy.Upstream = group
				if p.Routes > 0 {
					p.note("clients.persistent[].upstreams", "目标端的显式分域路由优先于客户端的默认上游组。")
				}
			}
		}
		p.cfg.Advanced.FilterClients = append(p.cfg.Advanced.FilterClients, dst)
		for i := 1; i < len(certificateIDs); i++ {
			alias := dst
			alias.Addresses = nil
			alias.MACs = nil
			alias.ClientID = certificateIDs[i]
			p.cfg.Advanced.FilterClients = append(p.cfg.Advanced.FilterClients, alias)
		}
	}
	p.Clients = len(p.cfg.Advanced.FilterClients)
}

func (p *AdGuardImport) importRules(source adGuardConfig) error {
	var lines []string
	for i, entry := range source.UserRules {
		for line := range strings.SplitSeq(entry, "\n") {
			if _, issue := filters.CompileCustomRules(line); issue != nil {
				p.note("user_rules", fmt.Sprintf("自定义规则第 %d 项包含已跳过的规则（%s）。", i+1, issue.Reason))
				continue
			}
			lines = append(lines, line)
		}
	}
	lines, compiled, err := p.boundedRules(lines, "user_rules")
	if err != nil {
		return err
	}
	p.CustomRules = compiled.Count()
	userLines := len(lines)
	lines = append(lines, p.rewriteLines(source)...)
	lines, _, err = p.boundedRules(lines, "filtering.rewrites[].domain")
	if err != nil {
		return err
	}
	p.rules = strings.Join(lines, "\n")
	p.Rewrites = len(lines) - userLines
	return nil
}

// Preserve the validated prefix and disable the DNS listener if a later
// exception or rewrite could not fit the destination's custom-rule budget.
func (p *AdGuardImport) boundedRules(lines []string, field string) ([]string, *filters.CustomRules, error) {
	total := 0
	count := len(lines)
	for i, line := range lines {
		if i > 0 {
			total++
		}
		total += len(line)
		if total > filters.MaxCustomBytes {
			lines = lines[:i]
			break
		}
	}
	compiled, issue := filters.CompileCustomRules(strings.Join(lines, "\n"))
	if issue != nil && issue.Line > 0 && issue.Line <= len(lines) {
		lines = lines[:issue.Line-1]
		compiled, issue = filters.CompileCustomRules(strings.Join(lines, "\n"))
	}
	if issue != nil {
		return nil, nil, fmt.Errorf("转换后的自定义规则未通过校验（%s）", issue.Reason)
	}
	if count > len(lines) {
		p.disableDNS(field, fmt.Sprintf("目标规则预算可容纳前 %d 行；其余 %d 行需人工取舍。", len(lines), count-len(lines)))
	}
	return lines, compiled, nil
}

// WriteNewProfile reserves the destination before creating its private files;
// config.yaml and the redacted report are published only after rule persistence.
func (p *AdGuardImport) WriteNewProfile(destination string) (path string, err error) {
	dir, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	store, err := filters.Open(filepath.Join(dir, "filter-lists"))
	if err != nil {
		return "", err
	}
	for _, list := range p.lists {
		if _, err = store.Save("", list); err != nil {
			return "", err
		}
	}
	if err = store.SaveCustom(p.rules); err != nil {
		return "", err
	}
	if len(p.routes) > 0 {
		engine := rules.NewEngine()
		if err = engine.OpenStore(filepath.Join(dir, "rules.json")); err != nil {
			return "", err
		}
		if _, err = engine.ImportRules(p.routes); err != nil {
			return "", err
		}
	}
	if p.statisticsDays > 0 {
		statsDir := filepath.Join(dir, "statistics")
		if err = os.Mkdir(statsDir, 0700); err != nil {
			return "", err
		}
		settings, marshalErr := json.Marshal(storage.OverviewRetention{Days: p.statisticsDays})
		if marshalErr != nil {
			return "", marshalErr
		}
		if err = storage.WriteFile(filepath.Join(statsDir, "retention.json"), settings); err != nil {
			return "", err
		}
	}
	report, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	if err = storage.WriteFile(filepath.Join(dir, "migration-report.json"), report); err != nil {
		return "", err
	}
	cfg := Clone(p.cfg)
	if p.writeListenerFiles != nil {
		if err = p.writeListenerFiles(dir, cfg); err != nil {
			return "", err
		}
	}
	cfg.Geo.DataDir = filepath.Join(dir, "geo")
	cfg.Log.File = filepath.Join(dir, "lynxdns.log")
	payload, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	path = filepath.Join(dir, "config.yaml")
	if err = storage.WriteFile(path, payload); err != nil {
		return "", err
	}
	return path, nil
}
