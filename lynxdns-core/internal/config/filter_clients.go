package config

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/filters"
)

type FilterClientConfig struct {
	Label     string       `yaml:"dns_label,omitempty" json:"dns_label,omitempty"`
	MACs      []string     `yaml:"macs,omitempty" json:"macs,omitempty"`
	Name      string       `yaml:"name" json:"name"`
	ClientID  string       `yaml:"client_id,omitempty" json:"client_id,omitempty"`
	Addresses []string     `yaml:"addresses" json:"addresses"`
	Tags      []string     `yaml:"tags,omitempty" json:"tags,omitempty"`
	Group     string       `yaml:"group,omitempty" json:"group,omitempty"`
	Policy    ClientPolicy `yaml:"policy,omitempty" json:"policy"`
}

func validateFilterClients(clients []FilterClientConfig) error {
	identities := make(map[string]bool)
	labels, macs := map[string]bool{}, map[string]bool{}
	for i, profile := range clients {
		if strings.TrimSpace(profile.Name) == "" || strings.ContainsAny(profile.Name, "\r\n") || (len(profile.Addresses)+len(profile.MACs) == 0 && profile.ClientID == "" && profile.Label == "") {
			return fmt.Errorf("filter client %d requires a name and an address or certificate client ID", i+1)
		}
		if profile.Label != "" {
			if !ValidDNSLabel(profile.Label) || labels[profile.Label] {
				return fmt.Errorf("invalid or duplicate DNS client label")
			}
			labels[profile.Label] = true
		}
		for _, mac := range profile.MACs {
			value, err := net.ParseMAC(mac)
			if err != nil || len(value) != 6 || value[0]&1 != 0 || macs[value.String()] || value.String() == "00:00:00:00:00:00" {
				return fmt.Errorf("invalid or duplicate DHCP client MAC")
			}
			macs[value.String()] = true
		}
		if profile.ClientID != "" {
			if !ValidClientID(profile.ClientID) || identities[profile.ClientID] {
				return fmt.Errorf("filter client %d has an invalid or duplicate client ID", i+1)
			}
			identities[profile.ClientID] = true
		}
		for _, address := range profile.Addresses {
			if _, ok := filters.ClientPrefix(strings.TrimSpace(address)); !ok {
				return fmt.Errorf("filter client %d has an invalid IP address or CIDR", i+1)
			}
		}
		for _, tag := range profile.Tags {
			if !filters.ValidClientTag(tag) {
				return fmt.Errorf("filter client %d has an invalid tag", i+1)
			}
		}
	}
	return nil
}

func ValidClientID(id string) bool {
	return len(id) > 0 && len(id) <= 63 && !strings.ContainsFunc(id, func(ch rune) bool {
		return !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-')
	})
}

type verifiedClientKey struct{}

// WithVerifiedClientID is used by listeners after client certificate verification.
func WithVerifiedClientID(ctx context.Context, id string) context.Context {
	if !ValidClientID(id) {
		return ctx
	}
	return context.WithValue(ctx, verifiedClientKey{}, id)
}

func VerifiedClientID(ctx context.Context) string {
	id, _ := ctx.Value(verifiedClientKey{}).(string)
	return id
}

// FilterClient identifies the DNS peer. An exact address takes priority over
// a broader CIDR, and equal prefixes are evaluated in configuration order.
func (c *FullConfig) FilterClient(peer string) filters.Client {
	return c.ClientPolicyFor(peer).Client
}

func filterPeer(peer string) netip.Addr {
	if peer == "" {
		return netip.Addr{}
	}

	ip, err := netip.ParseAddr(peer)
	if err != nil {
		address, err := netip.ParseAddrPort(peer)
		if err != nil {
			return netip.Addr{}
		}
		ip = address.Addr()
	}
	return ip.WithZone("").Unmap()
}

func ValidDNSLabel(id string) bool { return ValidClientID(id) && id[0] != '-' && id[len(id)-1] != '-' }

type dnsLabelKey struct{}

func WithDNSLabel(ctx context.Context, label string) context.Context {
	if !ValidDNSLabel(label) {
		return ctx
	}
	return context.WithValue(ctx, dnsLabelKey{}, label)
}
func DNSLabel(ctx context.Context) string {
	v, _ := ctx.Value(dnsLabelKey{}).(string)
	return v
}
