package config

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
)

// Empty values preserve the pre-1.0.43 wire format (NOERROR, no addresses).
type ProtectionConfig struct {
	Disabled    bool     `yaml:"disabled,omitempty" json:"disabled"`
	PausedUntil int64    `yaml:"paused_until,omitempty" json:"paused_until"`
	Mode        string   `yaml:"blocking_mode,omitempty" json:"blocking_mode"`
	IPv4        string   `yaml:"blocking_ipv4,omitempty" json:"blocking_ipv4"`
	IPv6        string   `yaml:"blocking_ipv6,omitempty" json:"blocking_ipv6"`
	TTL         *uint32  `yaml:"blocked_response_ttl,omitempty" json:"blocked_response_ttl"`
	DisableAAAA bool     `yaml:"aaaa_disabled,omitempty" json:"aaaa_disabled"`
	Bogus       []string `yaml:"bogus_nxdomain,omitempty" json:"bogus_nxdomain"`
	SystemHosts bool     `yaml:"hostsfile_enabled,omitempty" json:"hostsfile_enabled"`
}

func (p ProtectionConfig) Paused(now time.Time) bool { return p.Disabled || p.PausedUntil > now.Unix() }
func (p ProtectionConfig) ResponseTTL() uint32 {
	if p.TTL != nil {
		return *p.TTL
	}
	return 10
}

type AccessConfig struct {
	Allowed      []string `yaml:"allowed_clients,omitempty" json:"allowed_clients"`
	Denied       []string `yaml:"disallowed_clients,omitempty" json:"disallowed_clients"`
	BlockedHosts []string `yaml:"blocked_hosts,omitempty" json:"blocked_hosts"`
	Rate         int      `yaml:"ratelimit,omitempty" json:"ratelimit"`
	RateIgnore   []string `yaml:"ratelimit_whitelist,omitempty" json:"ratelimit_whitelist"`
	IPv4Bits     *int     `yaml:"ratelimit_subnet_len_ipv4,omitempty" json:"ratelimit_subnet_len_ipv4"`
	IPv6Bits     *int     `yaml:"ratelimit_subnet_len_ipv6,omitempty" json:"ratelimit_subnet_len_ipv6"`
	RefuseAny    bool     `yaml:"refuse_any,omitempty" json:"refuse_any"`
}

type DiscoveryConfig struct {
	ExtendedServices bool   `yaml:"extended_services,omitempty" json:"extended_services"`
	DHCPLeases       bool   `yaml:"dhcp_leases,omitempty" json:"dhcp_leases"`
	Firefox          bool   `yaml:"firefox_canary,omitempty" json:"firefox_canary"`
	DDR              bool   `yaml:"handle_ddr,omitempty" json:"handle_ddr"`
	Hostname         string `yaml:"hostname,omitempty" json:"hostname"`
}

type addresses struct {
	nets   map[netip.Prefix]bool
	v4, v6 []int
	ids    map[string]bool
}

func compileAddresses(items []string, withIDs bool) (a addresses, err error) {
	if len(items) > 4096 {
		return a, fmt.Errorf("too many policy addresses")
	}
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if prefix, ok := filters.ClientPrefix(s); ok {
			if a.nets == nil {
				a.nets = make(map[netip.Prefix]bool)
			}
			a.nets[prefix.Masked()] = true
			widths := &a.v4
			if prefix.Addr().Is6() {
				widths = &a.v6
			}
			if !slices.Contains(*widths, prefix.Bits()) {
				*widths = append(*widths, prefix.Bits())
			}
			continue
		}
		if !withIDs || !ValidClientID(s) {
			return a, fmt.Errorf("invalid policy address %q", s)
		}
		if a.ids == nil {
			a.ids = map[string]bool{}
		}
		a.ids[s] = true
	}
	return a, nil
}
func (a addresses) matches(ip netip.Addr, verifiedID string) bool {
	if verifiedID != "" && a.ids[verifiedID] {
		return true
	}
	if !ip.IsValid() {
		return false
	}
	widths := a.v4
	if ip.Is6() {
		widths = a.v6
	}
	for _, bits := range widths {
		if a.nets[netip.PrefixFrom(ip, bits).Masked()] {
			return true
		}
	}
	return false
}

type accessIndex struct {
	allowed, denied, unlimited, bogus addresses
	hosts                             *filters.CustomRules
}

func (a *AdvancedConfig) compileAccess() (idx accessIndex, err error) {
	p := a.Protection
	switch p.Mode {
	case "", "empty", "default", "null_ip", "nxdomain", "refused", "custom_ip":
	default:
		return idx, fmt.Errorf("invalid blocking mode")
	}
	if p.PausedUntil < 0 || p.PausedUntil > 253402300799 {
		return idx, fmt.Errorf("invalid protection pause timestamp")
	}
	if p.TTL != nil && *p.TTL > math.MaxInt32 {
		return idx, fmt.Errorf("invalid blocked_response_ttl")
	}
	for i, value := range []string{p.IPv4, p.IPv6} {
		if value == "" && p.Mode != "custom_ip" {
			continue
		}
		ip, e := netip.ParseAddr(value)
		if e != nil || ip.Is4In6() || ip.Zone() != "" || ip.Is4() != (i == 0) {
			return idx, fmt.Errorf("invalid or missing custom blocking IP address")
		}
	}
	ac := a.Access
	if ac.Rate < 0 || ac.Rate > 1000000 || ac.IPv4Bits != nil && (*ac.IPv4Bits < 0 || *ac.IPv4Bits > 32) || ac.IPv6Bits != nil && (*ac.IPv6Bits < 0 || *ac.IPv6Bits > 128) {
		return idx, fmt.Errorf("invalid rate or subnet length")
	}
	if idx.allowed, err = compileAddresses(ac.Allowed, true); err != nil {
		return idx, err
	}
	if idx.denied, err = compileAddresses(ac.Denied, true); err != nil {
		return idx, err
	}
	if idx.unlimited, err = compileAddresses(ac.RateIgnore, false); err != nil {
		return idx, err
	}
	if idx.bogus, err = compileAddresses(p.Bogus, false); err != nil {
		return idx, err
	}
	if len(ac.BlockedHosts) > 0 {
		for _, s := range ac.BlockedHosts {
			if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\r\n") {
				return idx, fmt.Errorf("invalid blocked host")
			}
		}
		var issue *filters.RuleError
		idx.hosts, issue = filters.CompileCustomRules(strings.Join(ac.BlockedHosts, "\n"))
		if issue != nil {
			return idx, fmt.Errorf("blocked_hosts: %w", issue)
		}
		if idx.hosts.Count() == 0 {
			return idx, fmt.Errorf("no usable blocked hosts")
		}
	}
	return idx, nil
}

// Only a verified certificate can authorize a client by ID. Route labels
// and SNI names are not credentials.
func (c *FullConfig) CheckAccess(peer, verifiedID, name string, qtype uint16) (string, netip.Prefix) {
	ac := c.Advanced.Access
	if len(ac.Allowed)+len(ac.Denied)+len(ac.BlockedHosts) == 0 && ac.Rate == 0 {
		return "", netip.Prefix{}
	}
	ip := filterPeer(peer)
	idx := c.policyIndex()
	if len(ac.Allowed) > 0 {
		if !idx.access.allowed.matches(ip, verifiedID) {
			return "not_allowed", netip.Prefix{}
		}
	} else if idx.access.denied.matches(ip, verifiedID) {
		return "denied", netip.Prefix{}
	}
	if idx.access.hosts != nil {
		verdict := (*filters.Store)(nil).Evaluation(nil, idx.access.hosts, filters.Client{IP: ip}).Decide(name, qtype)
		if verdict.Action == filters.ActionBlock || verdict.Action == filters.ActionRewrite {
			return "blocked_host", netip.Prefix{}
		}
	}
	if ac.Rate <= 0 || !ip.IsValid() || idx.access.unlimited.matches(ip, "") {
		return "", netip.Prefix{}
	}
	bits := ip.BitLen()
	if ip.Is4() && ac.IPv4Bits != nil {
		bits = *ac.IPv4Bits
	}
	if ip.Is6() && ac.IPv6Bits != nil {
		bits = *ac.IPv6Bits
	}
	return "", netip.PrefixFrom(ip, bits).Masked()
}

func (c *FullConfig) BogusIP(ip netip.Addr) bool {
	return len(c.Advanced.Protection.Bogus) > 0 && c.policyIndex().access.bogus.matches(ip.Unmap(), "")
}

func (c *FullConfig) validateProtection() error {
	if _, err := c.Advanced.compileAccess(); err != nil {
		return err
	}
	d := c.Advanced.Discovery
	if d.DDR || d.Hostname != "" {
		if !ValidDNSHost(d.Hostname) {
			return fmt.Errorf("invalid encrypted DNS hostname")
		}
		enc := c.Server.Encrypted
		if d.DDR && enc.DoT == "" && enc.DoH == "" && enc.DoQ == "" && enc.DoH3 == "" {
			return fmt.Errorf("DDR requires an encrypted DNS listener")
		}
	}
	return nil
}

func ValidDNSHost(s string) bool {
	if s == "resolver.arpa" || strings.HasSuffix(s, ".resolver.arpa") || !strings.Contains(s, ".") || s != filters.NormalizeDomain(s) || strings.Contains(s, "_") {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) == 0 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func (a *AdvancedConfig) cloneProtection() {
	p := &a.Protection
	p.TTL = clonePtr(p.TTL)
	p.Bogus = slices.Clone(p.Bogus)
	ac := &a.Access
	ac.Allowed = slices.Clone(ac.Allowed)
	ac.Denied = slices.Clone(ac.Denied)
	ac.BlockedHosts = slices.Clone(ac.BlockedHosts)
	ac.RateIgnore = slices.Clone(ac.RateIgnore)
	ac.IPv4Bits = clonePtr(ac.IPv4Bits)
	ac.IPv6Bits = clonePtr(ac.IPv6Bits)
}
