package cache

import (
	"strings"

	"github.com/miekg/dns"
)

// cacheTTL returns the usable answer lifetime and, for negative answers,
// their authority SOA. Negative entries never use the lazy stale window.
func cacheTTL(msg *dns.Msg) (uint32, *dns.SOA) {
	if msg == nil || msg.Truncated || (msg.Rcode != dns.RcodeSuccess && msg.Rcode != dns.RcodeNameError) {
		return 0, nil
	}
	answerTTL := positiveTTL(msg.Answer)
	if msg.Rcode == dns.RcodeSuccess && len(msg.Answer) > 0 && len(msg.Ns) == 0 {
		return answerTTL, nil
	}
	if len(msg.Question) != 1 {
		return 0, nil
	}
	q := msg.Question[0]
	if msg.Rcode == dns.RcodeSuccess && len(msg.Answer) > 0 {
		for _, rr := range msg.Answer {
			if rr != nil && (rr.Header().Rrtype == q.Qtype || q.Qtype == dns.TypeANY) {
				return answerTTL, nil
			}
		}
	}
	terminal, complete := aliasTerminal(q, msg.Answer)
	if !complete {
		return 0, nil
	}
	var authority *dns.SOA
	for _, rr := range msg.Ns {
		soa, ok := rr.(*dns.SOA)
		if ok && soa.Hdr.Class == q.Qclass && dns.IsSubDomain(soa.Hdr.Name, terminal) &&
			(authority == nil || dns.CountLabel(soa.Hdr.Name) > dns.CountLabel(authority.Hdr.Name)) {
			authority = soa
		}
	}
	if authority == nil {
		if msg.Rcode == dns.RcodeSuccess {
			return answerTTL, nil
		}
		return 0, nil
	}
	ttl := min(authority.Hdr.Ttl, authority.Minttl, 3600)
	if len(msg.Answer) > 0 {
		ttl = min(ttl, answerTTL)
	}
	return ttl, authority
}

func aliasTerminal(q dns.Question, answers []dns.RR) (string, bool) {
	name := q.Name
	for range len(answers) + 1 {
		var target string
		for _, rr := range answers {
			if cname, ok := rr.(*dns.CNAME); ok && cname.Hdr.Class == q.Qclass && strings.EqualFold(cname.Hdr.Name, name) {
				target = cname.Target
				break
			}
		}
		if target == "" {
			return name, true
		}
		name = target
	}
	return "", false
}

func positiveTTL(answers []dns.RR) uint32 {
	var ttl uint32
	found := false
	for _, rr := range answers {
		if rr != nil && (!found || rr.Header().Ttl < ttl) {
			ttl, found = rr.Header().Ttl, true
		}
	}
	return ttl
}
