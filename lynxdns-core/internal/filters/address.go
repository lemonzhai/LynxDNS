package filters

import (
	"net/netip"

	"github.com/miekg/dns"
)

// DecideAddress checks a reply address without a client or built-in list.
func (s *Store) DecideAddress(address netip.Addr) Decision {
	if !address.IsValid() || address.Zone() != "" {
		return Decision{Action: ActionNone}
	}
	address = address.Unmap()
	qtype := dns.TypeAAAA
	if address.Is4() {
		qtype = dns.TypeA
	}
	return s.Evaluation(nil, nil, Client{}).Response(address.String(), qtype)
}
