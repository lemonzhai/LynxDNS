package config

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
)

func (c EncryptedDNSConfig) validate() error {
	if c.ClientIDHost != "" && !ValidDNSHost(c.ClientIDHost) {
		return fmt.Errorf("invalid ClientID hostname")
	}
	if _, err := c.TrustedProxyPrefixes(); err != nil {
		return err
	}
	if c.DoT == "" && c.DoH == "" && c.DoQ == "" && c.DoH3 == "" {
		return nil
	}
	if c.CertFile == "" || c.KeyFile == "" {
		return fmt.Errorf("encrypted DNS requires a certificate and key")
	}
	for _, addr := range []string{c.DoT, c.DoH, c.DoQ, c.DoH3} {
		if addr == "" {
			continue
		}
		host, port, err := net.SplitHostPort(addr)
		number, portErr := strconv.Atoi(port)
		if err != nil || net.ParseIP(host) == nil || portErr != nil || number < 1 || number > 65535 {
			return fmt.Errorf("invalid encrypted DNS listen address: %q", addr)
		}
	}
	if c.DoT != "" && c.DoT == c.DoH {
		return fmt.Errorf("DoT and DoH need distinct TCP listen addresses")
	}
	if c.DoQ != "" && c.DoQ == c.DoH3 {
		return fmt.Errorf("DoQ and HTTP/3 need distinct UDP listen addresses")
	}
	return nil
}

func (c EncryptedDNSConfig) TrustedProxyPrefixes() ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, raw := range c.TrustedProxies {
		prefix, ok := filters.ClientPrefix(strings.TrimSpace(raw))
		if !ok || prefix.Bits() == 0 {
			return nil, fmt.Errorf("invalid trusted DNS proxy address or CIDR %q", raw)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

type ClientPolicy struct {
	Services      *ServicePolicy `yaml:"blocked_services,omitempty" json:"blocked_services"`
	SafeBrowsing  *bool          `yaml:"safe_browsing,omitempty" json:"safe_browsing"`
	Parental      *bool          `yaml:"parental,omitempty" json:"parental"`
	SearchEngines *[]string      `yaml:"search_engines,omitempty" json:"search_engines"`
	Filtering     *bool          `yaml:"filtering,omitempty" json:"filtering,omitempty"`
	Family        *bool          `yaml:"family,omitempty" json:"family,omitempty"`
	Upstream      string         `yaml:"upstream,omitempty" json:"upstream,omitempty"`
}

func (p ClientPolicy) copy() ClientPolicy {
	p.Services = p.Services.clone()
	p.Parental = clonePtr(p.Parental)
	p.SafeBrowsing = clonePtr(p.SafeBrowsing)
	if p.SearchEngines != nil {
		list := slices.Clone(*p.SearchEngines)
		p.SearchEngines = &list
	}
	if p.Filtering != nil {
		value := *p.Filtering
		p.Filtering = &value
	}
	if p.Family != nil {
		value := *p.Family
		p.Family = &value
	}
	return p
}

type ClientPolicyGroup struct {
	Name   string       `yaml:"name" json:"name"`
	Policy ClientPolicy `yaml:"policy" json:"policy"`
}

type FamilyPolicyConfig struct {
	Engines        []string       `yaml:"engines,omitempty" json:"engines"`
	ForceSearch    bool           `yaml:"force_search,omitempty" json:"force_search"`
	Schedule       WeeklySchedule `yaml:"schedule,omitempty" json:"schedule"`
	BlockedDomains []string       `yaml:"blocked_domains,omitempty" json:"blocked_domains"`
	SafeSearch     bool           `yaml:"safe_search,omitempty" json:"safe_search"`
	Start          string         `yaml:"start,omitempty" json:"start"`
	End            string         `yaml:"end,omitempty" json:"end"`
}

type EffectiveClientPolicy struct {
	SafeBrowsing, Parental bool
	services               *serviceIndex
	engines                engineMask
	enginesSet             bool
	Client                 filters.Client
	Group                  string
	Filtering              bool
	Family                 bool
	Upstream               string
}

func (p EffectiveClientPolicy) with(override ClientPolicy) EffectiveClientPolicy {
	if override.Services != nil {
		p.services, _ = override.Services.compile()
	}
	if override.SearchEngines != nil {
		p.engines, _ = searchMask(*override.SearchEngines)
		p.enginesSet = true
	}
	if override.Parental != nil {
		p.Parental = *override.Parental
	}
	if override.SafeBrowsing != nil {
		p.SafeBrowsing = *override.SafeBrowsing
	}
	if override.Filtering != nil {
		p.Filtering = *override.Filtering
	}
	if override.Family != nil {
		p.Family = *override.Family
	}
	if override.Upstream != "" {
		p.Upstream = override.Upstream
	}
	return p
}

func (p ClientPolicy) validate() error {
	if _, err := p.Services.compile(); err != nil {
		return err
	}
	if p.SearchEngines != nil {
		if _, err := searchMask(*p.SearchEngines); err != nil {
			return err
		}
	}
	switch p.Upstream {
	case "", "default", "domestic", "remote":
		return nil
	default:
		return fmt.Errorf("invalid client upstream group %q", p.Upstream)
	}
}

func (a AdvancedConfig) validateClientPolicies() error {
	if _, err := searchMask(a.Family.Engines); err != nil {
		return err
	}
	if _, err := a.Family.Schedule.compile(); err != nil {
		return err
	}
	if a.Family.Start != "" && len(a.Family.Schedule.Windows) > 0 {
		return fmt.Errorf("choose either a daily or weekly family schedule")
	}
	if err := a.ClientDefaults.validate(); err != nil {
		return err
	}
	groups := make(map[string]bool, len(a.ClientGroups))
	for _, group := range a.ClientGroups {
		name := strings.TrimSpace(group.Name)
		if name == "" || groups[name] || strings.ContainsAny(name, "\r\n") {
			return fmt.Errorf("invalid or duplicate client policy group %q", group.Name)
		}
		if err := group.Policy.validate(); err != nil {
			return err
		}
		groups[name] = true
	}
	for _, client := range a.FilterClients {
		if name := strings.TrimSpace(client.Group); name != "" && !groups[name] {
			return fmt.Errorf("unknown client policy group %q", name)
		}
		if err := client.Policy.validate(); err != nil {
			return err
		}
	}
	if (a.Family.Start == "") != (a.Family.End == "") {
		return fmt.Errorf("family schedule requires both start and end")
	}
	if a.Family.Start != "" {
		start, err := clockMinute(a.Family.Start)
		end, endErr := clockMinute(a.Family.End)
		if err != nil || endErr != nil || start == end {
			return fmt.Errorf("invalid family schedule, use distinct HH:MM times")
		}
	}
	for _, domain := range a.Family.BlockedDomains {
		if filters.NormalizeDomain(domain) == "" {
			return fmt.Errorf("invalid family block domain %q", domain)
		}
	}
	return nil
}

func clockMinute(raw string) (int, error) {
	t, err := time.Parse("15:04", raw)
	return t.Hour()*60 + t.Minute(), err
}

type clientPolicyIndex struct {
	labels, macs          map[string]EffectiveClientPolicy
	access                accessIndex
	week                  *weekMatcher
	engines               engineMask
	defaults              EffectiveClientPolicy
	prefixes              map[netip.Prefix]EffectiveClientPolicy
	identities            map[string]EffectiveClientPolicy
	v4Bits, v6Bits        []int
	familyDomains         map[string]struct{}
	safeSearch, scheduled bool
	start, end            int
}

func newClientPolicyIndex(c *FullConfig) *clientPolicyIndex {
	a := c.Advanced
	index := &clientPolicyIndex{
		labels: map[string]EffectiveClientPolicy{}, macs: map[string]EffectiveClientPolicy{},
		defaults:      (EffectiveClientPolicy{Filtering: true}).with(a.ClientDefaults),
		prefixes:      make(map[netip.Prefix]EffectiveClientPolicy),
		identities:    make(map[string]EffectiveClientPolicy),
		familyDomains: make(map[string]struct{}, len(a.Family.BlockedDomains)),
		safeSearch:    a.Family.SafeSearch, scheduled: a.Family.Start != "" && a.Family.End != "",
	}
	index.access, _ = a.compileAccess()
	index.week, _ = a.Family.Schedule.compile()
	index.engines, _ = searchMask(a.Family.Engines)
	if len(a.Family.Engines) == 0 {
		index.engines = engineGoogle | engineBing
	}
	index.start, _ = clockMinute(a.Family.Start)
	index.end, _ = clockMinute(a.Family.End)
	for _, domain := range a.Family.BlockedDomains {
		index.familyDomains[filters.NormalizeDomain(domain)] = struct{}{}
	}
	groups := make(map[string]EffectiveClientPolicy, len(a.ClientGroups))
	groups[""] = index.defaults
	for _, group := range a.ClientGroups {
		groups[strings.TrimSpace(group.Name)] = index.defaults.with(group.Policy)
	}
	for _, client := range a.FilterClients {
		policy := groups[strings.TrimSpace(client.Group)].with(client.Policy)
		policy.Group = strings.TrimSpace(client.Group)
		policy.Client.Name, policy.Client.Tags = strings.TrimSpace(client.Name), client.Tags
		if client.Label != "" {
			index.labels[client.Label] = policy
		}
		for _, raw := range client.MACs {
			if mac, err := net.ParseMAC(raw); err == nil {
				index.macs[mac.String()] = policy
			}
		}
		if client.ClientID != "" {
			index.identities[client.ClientID] = policy
		}
		for _, value := range client.Addresses {
			prefix, ok := filters.ClientPrefix(strings.TrimSpace(value))
			if !ok {
				continue
			}
			prefix = prefix.Masked()
			if _, exists := index.prefixes[prefix]; exists {
				continue
			}
			index.prefixes[prefix] = policy
			bits := &index.v6Bits
			if prefix.Addr().Is4() {
				bits = &index.v4Bits
			}
			if !slices.Contains(*bits, prefix.Bits()) {
				*bits = append(*bits, prefix.Bits())
			}
		}
	}
	slices.Sort(index.v4Bits)
	slices.Reverse(index.v4Bits)
	slices.Sort(index.v6Bits)
	slices.Reverse(index.v6Bits)
	return index
}

func (c *FullConfig) policyIndex() *clientPolicyIndex {
	if c.clientPolicies == nil {
		return newClientPolicyIndex(c)
	}
	return c.clientPolicies
}

func (c *FullConfig) ClientPolicyFor(peer string) EffectiveClientPolicy {
	return c.ClientPolicyForIdentity(peer, "")
}

func (c *FullConfig) ClientPolicyForIdentity(peer, verifiedID string) EffectiveClientPolicy {
	return c.PolicyForClient(peer, verifiedID, "", "")
}

// URL/SNI labels and lease data select profiles only; they never authorize access.
func (c *FullConfig) PolicyForClient(peer, verifiedID, label, mac string) EffectiveClientPolicy {
	index := c.policyIndex()
	ip := filterPeer(peer)
	if verifiedID != "" {
		if result, ok := index.identities[verifiedID]; ok {
			result.Client.IP = ip
			return result
		}
	}
	result := index.defaults
	if p, ok := index.labels[label]; ok {
		result = p
	}
	if p, ok := index.macs[mac]; ok {
		result = p
	}
	if ip.IsValid() {
		widths := index.v6Bits
		if ip.Is4() {
			widths = index.v4Bits
		}
		for _, width := range widths {
			if match, ok := index.prefixes[netip.PrefixFrom(ip, width).Masked()]; ok {
				result = match
				break
			}
		}
	}
	result.Client.IP = ip
	return result
}

// FamilyDecision returns an explicit block or a SafeSearch CNAME when the
// profile has enabled family rules and the schedule is in force.
func (c *FullConfig) FamilyDecision(domain string, now time.Time) (blocked bool, target string) {
	index := c.policyIndex()
	return c.familyDecision(domain, now, EffectiveClientPolicy{Family: true}, index)
}
func (c *FullConfig) FamilyFor(domain string, now time.Time, client EffectiveClientPolicy) (bool, string) {
	if !client.Family && !client.enginesSet {
		return false, ""
	}
	return c.familyDecision(domain, now, client, c.policyIndex())
}
func (c *FullConfig) familyDecision(domain string, now time.Time, client EffectiveClientPolicy, index *clientPolicyIndex) (bool, string) {
	if !index.week.active(now) {
		return false, ""
	}
	if index.scheduled {
		minute := now.Hour()*60 + now.Minute()
		if index.start < index.end && (minute < index.start || minute >= index.end) ||
			index.start > index.end && (minute < index.start && minute >= index.end) {
			return false, ""
		}
	}
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	for suffix := domain; client.Family && suffix != ""; {
		if _, ok := index.familyDomains[suffix]; ok {
			return true, ""
		}
		_, suffix, _ = strings.Cut(suffix, ".")
	}
	if client.enginesSet {
		return false, client.engines.target(domain)
	}
	if client.Family && index.safeSearch {
		return false, index.engines.target(domain)
	}
	return false, ""
}

func (c *FullConfig) clonePolicies(src *FullConfig) {
	c.clientPolicies = nil
	c.Advanced.cloneProtection()
	c.Advanced.Family.Engines = slices.Clone(src.Advanced.Family.Engines)
	c.Advanced.Family.Schedule = src.Advanced.Family.Schedule.clone()
	c.Advanced.ClientDefaults = src.Advanced.ClientDefaults.copy()
	c.Advanced.ClientGroups = slices.Clone(src.Advanced.ClientGroups)
	for i := range c.Advanced.ClientGroups {
		c.Advanced.ClientGroups[i].Policy = c.Advanced.ClientGroups[i].Policy.copy()
	}
	c.Advanced.Family.BlockedDomains = slices.Clone(src.Advanced.Family.BlockedDomains)
}
