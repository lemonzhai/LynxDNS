package resolver

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/miekg/dns"
)

func localResponse(request *dns.Msg, rcode int) *dns.Msg {
	m := new(dns.Msg).SetRcode(request, rcode)
	m.Authoritative = true
	m.RecursionAvailable = true
	if opt := request.IsEdns0(); opt != nil {
		m.SetEdns0(opt.UDPSize(), opt.Do())
	}
	return m
}

// The negative cache TTL comes from both the SOA TTL and MINIMUM. Use an
// owner scoped to the blocked name, never a fabricated parent-zone denial.
func negativeReply(request *dns.Msg, rcode int, ttl uint32) *dns.Msg {
	m := localResponse(request, rcode)
	if len(request.Question) == 1 {
		q := request.Question[0]
		m.Ns = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeSOA, Class: q.Qclass, Ttl: ttl},
			Ns: "localhost.", Mbox: "hostmaster.invalid.", Serial: 1, Refresh: 3600, Retry: 600, Expire: 86400, Minttl: ttl}}
	}
	return m
}

// Explicit DNS rewrites bypass the generic response mode. This builder is
// shared by request, upstream response, cache-hit and diagnostic paths.
func blockedReply(msg *dns.Msg, cfg *config.FullConfig, d filters.Decision) *dns.Msg {
	p := cfg.Advanced.Protection
	ttl := p.ResponseTTL()
	if d.RCode != 0 {
		if d.RCode == dns.RcodeNameError {
			return negativeReply(msg, d.RCode, ttl)
		}
		return localResponse(msg, d.RCode)
	}
	q := msg.Question[0]
	if len(d.Records) > 0 && (p.Mode == "" || p.Mode == "empty" || p.Mode == "default") {
		if p.TTL == nil && (p.Mode == "" || p.Mode == "empty") {
			ttl = cfg.Advanced.Cache.RedirectTTL
		}
		return filterReply(msg, q, d, ttl)
	}
	switch p.Mode {
	case "refused":
		return localResponse(msg, dns.RcodeRefused)
	case "nxdomain":
		return negativeReply(msg, dns.RcodeNameError, ttl)
	case "default", "null_ip", "custom_ip":
		if q.Qtype == dns.TypeA || q.Qtype == dns.TypeAAAA {
			v4, v6 := net.IPv4zero, net.IPv6zero
			if p.Mode == "custom_ip" {
				v4 = net.ParseIP(p.IPv4)
				v6 = net.ParseIP(p.IPv6)
			}
			m := localResponse(msg, dns.RcodeSuccess)
			h := dns.RR_Header{Name: q.Name, Rrtype: q.Qtype, Class: q.Qclass, Ttl: ttl}
			if q.Qtype == dns.TypeA {
				m.Answer = []dns.RR{&dns.A{Hdr: h, A: v4.To4()}}
			} else {
				m.Answer = []dns.RR{&dns.AAAA{Hdr: h, AAAA: v6}}
			}
			return m
		}
	}
	if p.TTL != nil {
		return negativeReply(msg, dns.RcodeSuccess, ttl)
	}
	// Keep the legacy empty wire response for existing installations.
	m := new(dns.Msg).SetRcode(msg, dns.RcodeSuccess)
	m.Authoritative, m.RecursionAvailable = true, true
	return m
}

// Process copies after raw cache insertion. Removing a mandatory address
// parameter without its mandatory key would leave an invalid service binding.
func stripIPv6Hints(m *dns.Msg) {
	if m == nil || transactionSigned(m) {
		return
	}
	changed := false
	for _, section := range [][]dns.RR{m.Answer, m.Ns, m.Extra} {
		for _, rr := range section {
			var values *[]dns.SVCBKeyValue
			switch v := rr.(type) {
			case *dns.HTTPS:
				values = &v.Value
			case *dns.SVCB:
				values = &v.Value
			default:
				continue
			}
			*values = slices.DeleteFunc(*values, func(key dns.SVCBKeyValue) bool {
				switch k := key.(type) {
				case *dns.SVCBIPv6Hint:
					changed = true
					return true
				case *dns.SVCBMandatory:
					if slices.Contains(k.Code, dns.SVCB_IPV6HINT) {
						k.Code = slices.DeleteFunc(k.Code, func(v dns.SVCBKey) bool { return v == dns.SVCB_IPV6HINT })
						changed = true
						return len(k.Code) == 0
					}
				}
				return false
			})
		}
	}
	if changed {
		m.AuthenticatedData = false
		remove := func(rr dns.RR) bool {
			sig, ok := rr.(*dns.RRSIG)
			return ok && (sig.TypeCovered == dns.TypeSVCB || sig.TypeCovered == dns.TypeHTTPS)
		}
		m.Answer = slices.DeleteFunc(m.Answer, remove)
		m.Ns = slices.DeleteFunc(m.Ns, remove)
		m.Extra = slices.DeleteFunc(m.Extra, remove)
	}
}

func systemQuestion(cfg *config.FullConfig, msg *dns.Msg) (*dns.Msg, string) {
	q := msg.Question[0]
	if q.Qclass != dns.ClassINET {
		return nil, ""
	}

	if cfg.Advanced.Protection.DisableAAAA && q.Qtype == dns.TypeAAAA {
		return negativeReply(msg, dns.RcodeSuccess, cfg.Advanced.Protection.ResponseTTL()), "aaaa_disabled"
	}
	if cfg.Advanced.Discovery.Firefox && strings.EqualFold(q.Name, "use-application-dns.net.") && (q.Qtype == dns.TypeA || q.Qtype == dns.TypeAAAA) {
		return negativeReply(msg, dns.RcodeNameError, cfg.Advanced.Protection.ResponseTTL()), "firefox_canary"
	}
	// RFC 9462 sections 6.1 and 8.1: never relay a provider's own
	// discovery answers to our clients, even if advertising is off.
	const zone = "resolver.arpa."
	if len(q.Name) >= len(zone) && strings.EqualFold(q.Name[len(q.Name)-len(zone):], zone) && dns.IsSubDomain(zone, q.Name) {
		m := localResponse(msg, dns.RcodeSuccess)
		if cfg.Advanced.Discovery.DDR && q.Qtype == dns.TypeSVCB && strings.EqualFold(q.Name, "_dns.resolver.arpa.") {
			enc := cfg.Server.Encrypted
			for _, listener := range []struct {
				addr, alpn string
				http       bool
			}{{enc.DoH, "h2", true}, {enc.DoH3, "h3", true}, {enc.DoT, "dot", false}, {enc.DoQ, "doq", false}} {
				addr, e := netip.ParseAddrPort(listener.addr)
				if e != nil {
					continue
				}
				params := []dns.SVCBKeyValue{&dns.SVCBAlpn{Alpn: []string{listener.alpn}}, &dns.SVCBPort{Port: addr.Port()}}
				if listener.http {
					params = append(params, &dns.SVCBDoHPath{Template: "/dns-query{?dns}"})
				}
				m.Answer = append(m.Answer, &dns.SVCB{Hdr: dns.RR_Header{Name: q.Name, Class: dns.ClassINET, Rrtype: dns.TypeSVCB, Ttl: 60}, Priority: 1, Target: dns.Fqdn(cfg.Advanced.Discovery.Hostname), Value: params})
			}
		}
		return m, "ddr"
	}
	return nil, ""
}
