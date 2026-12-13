package config

import (
	"fmt"
	"gopkg.in/yaml.v3"
	"time"
)

type adGuardServices struct {
	IDs      []string             `yaml:"ids"`
	Schedule map[string]yaml.Node `yaml:"schedule"`
}

func (p *AdGuardImport) importServices(in *adGuardServices, path string) *ServicePolicy {
	if in == nil {
		return nil
	}
	result := &ServicePolicy{IDs: []string{}}
	seen := map[string]bool{}
	for _, id := range in.IDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !KnownService(id) {
			p.disableDNS(path, "服务目录存在未识别的标识，已保留其他可转换项。")
			continue
		}
		result.IDs = append(result.IDs, id)
	}
	if len(result.IDs) > 0 {
		p.note(path, "已映射服务标识。本地目录的域名范围可能不同，Apple 专用代理使用精确名称和 NXDOMAIN。")
	}
	if len(in.Schedule) == 0 {
		return result
	}
	// The source schedule denotes *exceptions* when service blocking is paused.
	var weekly WeeklySchedule
	var invalid bool
	if z, ok := in.Schedule["time_zone"]; ok {
		if err := z.Decode(&weekly.TimeZone); err != nil {
			invalid = true
		}
		if weekly.TimeZone == "" {
			weekly.TimeZone = "UTC"
		}
	}
	for day, key := range []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} {
		item, ok := in.Schedule[key]
		if !ok || item.ShortTag() == "!!null" {
			continue
		}
		var fields struct {
			Start string `yaml:"start"`
			End   string `yaml:"end"`
		}
		if err := item.Decode(&fields); err != nil {
			invalid = true
			continue
		}
		if fields.Start == "" && fields.End == "" {
			continue
		}
		start, a := time.ParseDuration(fields.Start)
		end, b := time.ParseDuration(fields.End)
		if a != nil || b != nil || start < 0 || end > 24*time.Hour || start >= end || start%time.Minute != 0 || end%time.Minute != 0 {
			invalid = true
			continue
		}
		fmtClock := func(d time.Duration) string { return fmt.Sprintf("%02d:%02d", d/time.Hour, d%time.Hour/time.Minute) }
		weekly.Windows = append(weekly.Windows, WeeklyWindow{Days: []int{day}, Start: fmtClock(start), End: fmtClock(end)})
	}
	for key := range in.Schedule {
		switch key {
		case "time_zone", "sun", "mon", "tue", "wed", "thu", "fri", "sat":
		default:
			invalid = true
		}
	}
	if len(weekly.Windows) > 0 {
		weekly.Mode = "except"
		if weekly.TimeZone == "" {
			weekly.TimeZone = "UTC"
		}
	}
	if _, e := weekly.compile(); invalid || e != nil {
		p.disableDNS(path, "暂停时段或时区无效，需核对原每周计划。")
		return result
	}
	result.Schedule = weekly
	return result
}

func (p *AdGuardImport) reviewCategories(threat, adult *bool, prefix string) {
	for _, item := range []struct {
		flag  *bool
		field string
	}{{threat, "safebrowsing_enabled"}, {adult, "parental_enabled"}} {
		if item.flag != nil && *item.flag {
			p.note(prefix+item.field, "已保留开关。请启用相应分类订阅或 GeoSite 数据，本地分类不自动请求原远程服务。")
		}
	}
}
func (p *AdGuardImport) importProtection(src adGuardConfig) {
	a := &p.cfg.Advanced
	f := src.Filtering
	a.Access = src.DNS.AccessConfig
	a.Protection = ProtectionConfig{Mode: f.Mode, TTL: f.TTL, IPv4: f.IPv4, IPv6: f.IPv6,
		DisableAAAA: src.DNS.DisableAAAA, Bogus: src.DNS.Bogus, SystemHosts: src.DNS.Hosts}
	if f.Protection != nil && !*f.Protection {
		a.Protection.Disabled = true
		// The protection switch is independent of persistent per-client settings.
		a.ClientDefaults.Filtering = f.Enabled
		if f.SafeSearch != nil || f.LegacySafeSearch != nil {
			a.ClientDefaults.Family = clonePtr(&a.Family.SafeSearch)
		}
	}
	if f.Paused != "" {
		until, err := time.Parse(time.RFC3339, f.Paused)
		if err != nil {
			p.note("filtering.protection_disabled_until", "暂停时间无效，需人工核对。")
		} else if until.Unix() > 0 {
			a.Protection.PausedUntil = until.Unix()
			a.Protection.Disabled = false
		}
	}
	a.ClientDefaults.Services = p.importServices(f.Blocked, "filtering.blocked_services")
	a.ClientDefaults.SafeBrowsing = f.SafeBrowsing
	a.ClientDefaults.Parental = f.Parental
	p.reviewCategories(f.SafeBrowsing, f.Parental, "filtering.")
	if len(a.Access.Allowed) > 0 {
		p.note("dns.allowed_clients", "已转换 IP、网段和证书 ID。仅受验证的证书 ID 可作为准入凭据。")
	}
	if len(a.Access.Denied) > 0 {
		p.note("dns.disallowed_clients", "已转换拒绝列表。若同时指定允许列表，以允许列表为准。")
	}
	if src.DNS.DDR {
		p.note("dns.handle_ddr", "仅在恢复加密监听并验证主机名后公布解析器。")
	}
}
