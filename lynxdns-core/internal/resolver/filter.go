package resolver

import (
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

type geositeRoute struct {
	action   Action
	category string
}

func (r *Resolver) filterEvaluationFor(cfg *config.FullConfig, draft *filters.CustomRules, client filters.Client) filters.Evaluation {
	var builtin *filters.RuleSet
	if cfg.BuiltinAdFilterEnabled() {
		builtin = r.geoManager.AdFilterRules()
	}
	return r.geoManager.FilterLists().Evaluation(builtin, draft, client)
}

func matchGeositeRoute(site *geodata.GeoSiteMatcher, domain string, cfg *config.FullConfig) geositeRoute {
	geo := cfg.Routing.Geosite
	loose := cfg.Advanced.LeakProtection.Mode == "loose" || !cfg.Advanced.LeakProtection.Enabled
	if loose {
		if category := site.MatchedGeosite(domain, geo.Domestic); category != "" {
			return geositeRoute{ActionDomestic, category}
		}
	}
	if category := site.MatchedGeosite(domain, geo.Remote); category != "" {
		return geositeRoute{ActionRemote, category}
	}
	if !loose {
		if category := site.MatchedGeosite(domain, geo.Domestic); category != "" {
			return geositeRoute{ActionDomestic, category}
		}
	}
	return geositeRoute{}
}

func filterLogRule(decision filters.Decision) string {
	switch decision.Source {
	case "hosts", "service", "threat", "adult", "bogus", "system":
		return decision.Source + ":" + decision.Rule
	case "custom":
		return "custom_filter:" + strconv.Itoa(decision.Line) + ": " + decision.Rule
	case "subscription":
		return "dns_filter_list"
	case "family":
		return "family_filter:" + decision.Rule
	default:
		return "ad_filter"
	}
}

func filterReply(msg *dns.Msg, q dns.Question, decision filters.Decision, ttl uint32) *dns.Msg {
	reply := new(dns.Msg).SetRcode(msg, decision.RCode)
	reply.Authoritative, reply.RecursionAvailable = true, true
	if decision.RCode > 15 {
		size := uint16(512)
		if opt := msg.IsEdns0(); opt != nil {
			size = opt.UDPSize()
		}
		reply.SetEdns0(size, false)
	}
	for _, record := range decision.Records {
		answer := dns.Copy(record)
		header := answer.Header()
		header.Name, header.Ttl = q.Name, ttl
		reply.Answer = append(reply.Answer, answer)
	}
	if decision.CanonicalName != "" {
		reply.Answer = append(reply.Answer, rewriteCNAME(q, decision.CanonicalName, ttl))
	}
	return reply
}

func rewriteCNAME(q dns.Question, target string, ttl uint32) *dns.CNAME {
	return &dns.CNAME{
		Hdr:    dns.RR_Header{Name: q.Name, Rrtype: dns.TypeCNAME, Class: q.Qclass, Ttl: ttl},
		Target: target,
	}
}

type answerBlock struct {
	decision filters.Decision
	rrtype   uint16
	value    string
}

func (b answerBlock) logRule() string {
	if b.value == "" {
		return ""
	}
	return filterLogRule(b.decision) + " (" + dns.TypeToString[b.rrtype] + " " + b.value + ")"
}

// Check only answers for the question and its alias targets. An unrelated
// record in the same packet must not decide the fate of the requested name.
func blockedAnswerRule(q dns.Question, response *dns.Msg, evaluation filters.Evaluation) answerBlock {
	return (answerPolicy{Evaluation: evaluation}).inspect(q, response)
}

func (evaluation answerPolicy) inspect(q dns.Question, response *dns.Msg) answerBlock {
	if evaluation.cfg != nil && evaluation.cfg.Advanced.Protection.DisableAAAA {
		stripIPv6Hints(response)
	}
	if (!evaluation.Active() && !evaluation.client.HasServices() && !evaluation.client.SafeBrowsing && !evaluation.client.Parental && (evaluation.cfg == nil || len(evaluation.cfg.Advanced.Protection.Bogus) == 0)) || response == nil || len(response.Answer) == 0 || q.Qclass != dns.ClassINET {
		return answerBlock{}
	}
	var pending []string
	var other map[string][]dns.RR
	inspect := func(rr dns.RR) answerBlock {
		target, reason := inspectFilterRecord(rr, evaluation)
		if target != "" {
			pending = append(pending, target)
		}
		return reason
	}
	for _, rr := range response.Answer {
		if rr == nil || rr.Header().Class != dns.ClassINET {
			continue
		}
		if strings.EqualFold(rr.Header().Name, q.Name) {
			if reason := inspect(rr); reason.value != "" {
				return reason
			}
			continue
		}
		if other == nil {
			other = make(map[string][]dns.RR)
		}
		name := dns.CanonicalName(rr.Header().Name)
		other[name] = append(other[name], rr)
	}
	for i := 0; i < len(pending); i++ {
		name := pending[i]
		records := other[name]
		delete(other, name) // Each owner is visited once, even for a cyclic chain.
		for _, rr := range records {
			if reason := inspect(rr); reason.value != "" {
				return reason
			}
		}
	}
	return answerBlock{}
}

func inspectFilterRecord(rr dns.RR, evaluation answerPolicy) (target string, reason answerBlock) {
	var params []dns.SVCBKeyValue
	var alias bool
	rrtype := rr.Header().Rrtype
	switch record := rr.(type) {
	case *dns.A:
		return "", blockedAddressRule(record.A, evaluation, rrtype)
	case *dns.AAAA:
		return "", blockedAddressRule(record.AAAA, evaluation, rrtype)
	case *dns.CNAME:
		target, alias = record.Target, true
	case *dns.HTTPS:
		target, params, alias = record.Target, record.Value, record.Priority == 0
	case *dns.SVCB:
		target, params, alias = record.Target, record.Value, record.Priority == 0
	default:
		return "", answerBlock{}
	}
	// In service bindings "." represents the owner name.
	if target == "." {
		target = ""
	}
	if target != "" {
		target = dns.CanonicalName(target)
	}
	// A ServiceMode endpoint can contribute addresses; its name alone does not
	// block the entire set of service alternatives.
	if alias && target != "" {
		d := evaluation.Response(target, rrtype)
		if d.Action == filters.ActionNone {
			d = evaluation.extra(strings.TrimSuffix(target, "."), rrtype)
		}
		if d.Action == filters.ActionBlock {
			return "", answerBlock{decision: d, rrtype: rrtype, value: strings.TrimSuffix(target, ".")}
		}
	}
	for _, param := range params {
		var hints []net.IP
		switch p := param.(type) {
		case *dns.SVCBIPv4Hint:
			hints = p.Hint
		case *dns.SVCBIPv6Hint:
			hints = p.Hint
		}
		for _, hint := range hints {
			if rule := blockedAddressRule(hint, evaluation, rrtype); rule.value != "" {
				return "", rule
			}
		}
	}
	return target, answerBlock{}
}

func blockedAddressRule(ip net.IP, evaluation answerPolicy, rrtype uint16) answerBlock {
	addr, ok := netip.AddrFromSlice(ip)
	if ok {
		if evaluation.cfg != nil && evaluation.cfg.BogusIP(addr) {
			raw := addr.Unmap().String()
			return answerBlock{decision: filters.Decision{Action: filters.ActionBlock, RCode: dns.RcodeNameError, Source: "bogus", Rule: raw}, rrtype: rrtype, value: raw}
		}
		if d := evaluation.ResponseAddress(addr, rrtype); d.Action == filters.ActionBlock {
			return answerBlock{decision: d, rrtype: rrtype, value: addr.Unmap().String()}
		}
	}
	return answerBlock{}
}

// PreviewFilter evaluates filtering without sending an upstream query.
func (r *Resolver) PreviewFilter(domain string, qtype uint16, draft *filters.CustomRules, peer string) filters.Decision {
	cfg := r.getConfig()
	msg := new(dns.Msg).SetQuestion(dns.Fqdn(domain), qtype)
	if reason := r.ingress.check(cfg, peer, "", msg.Question[0], false); reason != "" {
		return filters.Decision{Action: filters.ActionBlock, Source: "access", RCode: dns.RcodeRefused, Rule: reason}
	}
	if resp, reason := systemQuestion(cfg, msg); resp != nil {
		action := filters.ActionBlock
		if reason == "ddr" {
			action = filters.ActionRewrite
		}
		return filters.Decision{Action: action, Source: "system", RCode: resp.Rcode, Rule: reason, Records: resp.Answer}
	}
	if match := r.ruleEngine.Match(domain); match.Matched {
		decision := filters.Decision{Action: filters.ActionAllow, Source: "routing_rule", Rule: match.RuleDomain}
		switch match.RuleType {
		case rules.TypeAllow:
			return decision
		case rules.TypeBlock:
			decision.Action = filters.ActionBlock
			return decision
		case rules.TypeRedirect:
			decision.Action = filters.ActionRewrite
			msg := new(dns.Msg).SetQuestion(dns.Fqdn(domain), qtype)
			if addresses := extractIPsFromMsg(redirectResponse(msg, msg.Question[0], match.Target, redirectTTL(match, cfg))); len(addresses) > 0 {
				decision.Address = addresses[0]
			}
			return decision
		}
	}
	decision, _ := r.evaluateRequest(cfg, r.geoManager.GeositeSnapshot(), r.clientPolicy(cfg, peer, "", ""), domain, qtype, draft, true, true)
	return decision
}
