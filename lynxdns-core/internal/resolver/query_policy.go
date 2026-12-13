package resolver

import (
	"net"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

type queryPolicy struct {
	action         Action
	reply          *dns.Msg
	servers        []string
	responseFilter answerPolicy
	rewriteName    string
	logRule        string
	lookupRule     string
	match          LookupMatch
}

// selectQueryPolicy gives live and diagnostic queries the same rule order.
func (r *Resolver) selectQueryPolicy(msg *dns.Msg, domain string, cfg *config.FullConfig, peer, verifiedID, label string, lookup *LookupResult) queryPolicy {
	var trace *LookupTrace
	if lookup != nil {
		trace = lookup.Trace
	}
	q := msg.Question[0]
	var policy queryPolicy
	if lookup != nil {
		if reason := r.ingress.check(cfg, peer, verifiedID, q, false); reason != "" {
			return localPolicy(localResponse(msg, dns.RcodeRefused), "access", reason, ActionRuleBlock, r.clientPolicy(cfg, peer, verifiedID, label), trace)
		}
	}
	if reply, reason := systemQuestion(cfg, msg); reply != nil {
		action := ActionRuleBlock
		if reason == "ddr" {
			action = ActionRedirect
		}
		return localPolicy(reply, "system", reason, action, r.clientPolicy(cfg, peer, verifiedID, label), trace)
	}
	match := r.ruleEngine.MatchValue(domain)
	if match.Matched {
		policy.match = LookupMatch{Source: "routing_rule", Rule: match.RuleDomain}
		if trace != nil {
			routing := policy.match
			trace.Routing = &routing
		}
		switch match.RuleType {
		case rules.TypeBlock:
			policy.action, policy.reply = ActionRuleBlock, blockedReply(msg, cfg, filters.Decision{})
		case rules.TypeRedirect:
			policy.action, policy.reply = ActionRedirect, redirectResponse(msg, q, match.Target, redirectTTL(&match, cfg))
		case rules.TypeDomestic:
			policy.action, policy.servers = ActionDomestic, cfg.DNS.Domestic
		case rules.TypeRemote:
			policy.action, policy.servers = ActionRemote, cfg.DNS.Remote
		}
		if policy.reply != nil {
			if trace != nil {
				trace.setClient(r.clientPolicy(cfg, peer, verifiedID, label))
			}
			policy.logRule, policy.lookupRule = match.RuleID+":"+match.RuleDomain, match.RuleID
			return policy
		}
		if policy.action != "" {
			policy.logRule = "rule:" + match.RuleID
			trace.chooseUpstream(string(policy.action), "routing_rule")
		}
	}

	client := r.clientPolicy(cfg, peer, verifiedID, label)
	if trace != nil {
		trace.setClient(client)
		switch {
		case match.Matched && match.RuleType == rules.TypeAllow:
			trace.FilterAction = "routing_allow"
		case cfg.Advanced.Protection.Paused(time.Now()):
			trace.FilterAction = "paused"
		case !client.Filtering && !client.Family && !client.SafeBrowsing && !client.Parental && !client.HasServices():
			trace.FilterAction = "disabled"
		default:
			trace.FilterAction = "none"
		}
	}
	// Use a single library generation for classification, both routing
	// groups and the check for missing categories during a hot reload.
	site := r.geoManager.GeositeSnapshot()
	decision := filters.Decision{Action: filters.ActionNone}
	if !match.Matched || match.RuleType != rules.TypeAllow {
		var evaluation answerPolicy
		decision, evaluation = r.evaluateRequest(cfg, site, client, domain, q.Qtype, nil, lookup != nil, trace != nil)
		if trace != nil && decision.Action != filters.ActionNone {
			matched := filterLookupMatch(decision)
			trace.Filter, trace.FilterAction = &matched, string(decision.Action)
		}
		switch decision.Action {
		case filters.ActionAllow:
			if policy.match.Source == "" {
				policy.match = filterLookupMatch(decision)
			}
		case filters.ActionBlock:
			policy.action = ActionAdBlock
			policy.reply = blockedReply(msg, cfg, decision)
		case filters.ActionRewrite:
			if decision.CanonicalName == "" || q.Qtype == dns.TypeCNAME || transactionSigned(msg) {
				policy.action = ActionRedirect
				policy.reply = filterReply(msg, q, decision, cfg.Advanced.Cache.RedirectTTL)
				if cfg.Advanced.Protection.DisableAAAA {
					stripIPv6Hints(policy.reply)
				}
			} else {
				policy.rewriteName = decision.CanonicalName
			}
		default:
			policy.responseFilter = evaluation
		}
	}
	if policy.reply != nil {
		policy.match = filterLookupMatch(decision)
		policy.logRule = filterLogRule(decision)
		policy.lookupRule = policy.logRule
		return policy
	}

	if policy.action == "" {
		upstreamName := domain
		if policy.rewriteName != "" {
			upstreamName = strings.TrimSuffix(policy.rewriteName, ".")
			target := r.ruleEngine.MatchValue(upstreamName)
			if target.Matched {
				switch target.RuleType {
				case rules.TypeDomestic:
					policy.action, policy.servers = ActionDomestic, cfg.DNS.Domestic
				case rules.TypeRemote:
					policy.action, policy.servers = ActionRemote, cfg.DNS.Remote
				}
				if policy.action != "" && trace != nil {
					trace.chooseUpstream(string(policy.action), "rewrite_rule")
					trace.Routing = &LookupMatch{Source: "routing_rule", Rule: target.RuleDomain}
				}
			}
		}
		if policy.action == "" {
			policy = selectUpstream(msg, upstreamName, cfg, site, policy, trace)
			if policy.action == ActionDefault && policy.match.Source != "leak_protection" {
				switch client.Upstream {
				case "domestic":
					policy.servers, policy.action = cfg.DNS.Domestic, ActionDomestic
					trace.chooseUpstream("domestic", "client_policy")
				case "remote":
					policy.servers, policy.action = cfg.DNS.Remote, ActionRemote
					trace.chooseUpstream("remote", "client_policy")
				}
			}
		}
	}
	if policy.rewriteName != "" && policy.reply == nil {
		policy.action = ActionRedirect
		policy.match = filterLookupMatch(decision)
		policy.logRule = filterLogRule(decision)
		policy.lookupRule = policy.logRule
	}
	return policy
}

func localPolicy(reply *dns.Msg, source, reason string, action Action, client config.EffectiveClientPolicy, trace *LookupTrace) queryPolicy {
	match := LookupMatch{Source: source, Rule: reason}
	if trace != nil {
		trace.setClient(client)
		trace.Filter = &match
		trace.FilterAction = string(action)
	}
	return queryPolicy{reply: reply, action: action, match: match, logRule: source + ":" + reason, lookupRule: source + ":" + reason}
}

type answerPolicy struct {
	registry *config.ServiceRegistry
	filters.Evaluation
	cfg    *config.FullConfig
	client config.EffectiveClientPolicy
	geo    *geodata.GeoSiteMatcher
	now    time.Time
}

func (e answerPolicy) extra(name string, typ uint16) filters.Decision {
	if id := e.client.MatchRegisteredService(name, typ, e.now, e.registry); id != "" {
		d := filters.Decision{Action: filters.ActionBlock, Source: "service", SourceName: id, Rule: id}
		// Apple's network signal is explicitly a negative DNS response,
		// regardless of the administrator's normal ad-blocking mode.
		if id == "icloud_private_relay" {
			d.RCode = dns.RcodeNameError
		}
		return d
	}
	if e.geo != nil {
		var category string
		if e.client.SafeBrowsing {
			category = e.geo.MatchedGeosite(name, []string{"category-malware", "category-phishing", "category-scam"})
		}
		if category != "" {
			return filters.Decision{Action: filters.ActionBlock, Source: "threat", Rule: category}
		}
		if e.client.Parental {
			category = e.geo.MatchedGeosite(name, []string{"category-porn", "category-adult", "category-nsfw"})
		}
		if category != "" {
			return filters.Decision{Action: filters.ActionBlock, Source: "adult", Rule: category}
		}
	}
	return filters.Decision{Action: filters.ActionNone}
}

func (r *Resolver) evaluateRequest(cfg *config.FullConfig, site *geodata.GeoSiteMatcher, client config.EffectiveClientPolicy, domain string, qtype uint16, draft *filters.CustomRules, diagnostic, explain bool) (filters.Decision, answerPolicy) {
	now := time.Now()
	empty := answerPolicy{}
	if cfg.Advanced.Protection.SystemHosts {
		if d, ok := r.hosts.decide(domain, qtype); ok {
			return d, empty
		}
	}
	if cfg.Advanced.Protection.Paused(now) {
		return filters.Decision{Action: filters.ActionNone}, empty
	}
	blocked, target := cfg.FamilyFor(domain, now, client)
	if blocked {
		return filters.Decision{Action: filters.ActionBlock, RCode: dns.RcodeNameError, Source: "family", Rule: domain}, empty
	}
	view := answerPolicy{client: client, now: now}
	if client.SafeBrowsing || client.Parental {
		view.geo = site
	}
	if client.HasServices() && cfg.Advanced.Discovery.ExtendedServices {
		view.registry = r.registry.Load()
	}
	if client.Filtering || client.SafeBrowsing || client.Parental {
		view.Evaluation = r.filterEvaluationFor(cfg, draft, client.Client).WithCategories(client.Filtering, client.SafeBrowsing, client.Parental)
		if diagnostic {
			view.Evaluation = view.ForDiagnostic(explain)
		}
		d := view.Decide(domain, qtype)
		if d.Action == filters.ActionBlock || d.Action == filters.ActionRewrite {
			return d, empty
		}
		if d.Action == filters.ActionAllow && !(target != "" && cfg.Advanced.Family.ForceSearch) {
			return d, empty
		}
	}
	if d := view.extra(domain, qtype); d.Action != filters.ActionNone {
		return d, empty
	}
	if target != "" {
		d := filters.Decision{Action: filters.ActionRewrite, Source: "family", Rule: "SafeSearch"}
		if ip := net.ParseIP(target); ip != nil {
			if qtype == dns.TypeA {
				d.Records = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: ".", Rrtype: dns.TypeA, Class: dns.ClassINET}, A: ip.To4()}}
				d.Address = target
			}
		} else {
			d.CanonicalName = target
		}
		return d, empty
	}
	return filters.Decision{Action: filters.ActionNone}, view
}

func selectUpstream(msg *dns.Msg, domain string, cfg *config.FullConfig, site *geodata.GeoSiteMatcher, policy queryPolicy, trace *LookupTrace) queryPolicy {
	policy.servers = cfg.DNS.Domestic
	if route := matchGeositeRoute(site, domain, cfg); route.action != "" {
		trace.chooseUpstream(string(route.action), "geosite")
		if trace != nil && trace.Routing == nil {
			trace.Routing = &LookupMatch{Source: "geosite", Rule: route.category}
		}
		policy.action, policy.logRule = route.action, "geosite:matched"
		if route.action == ActionRemote {
			policy.servers = cfg.DNS.Remote
		}
		if policy.match.Source == "" {
			policy.match = LookupMatch{Source: "geosite", Rule: route.category}
		}
		return policy
	}

	policy.action, policy.logRule = ActionDefault, "default_policy"
	if cfg.DNS.Default == "remote" {
		policy.servers = cfg.DNS.Remote
	}
	leak := cfg.Advanced.LeakProtection
	geo := cfg.Routing.Geosite
	if !leak.Enabled || (leak.Mode != "strict" && leak.Mode != "standard") || isLocalDomain(domain) ||
		len(geo.Remote) == 0 || len(geo.Domestic) == 0 ||
		!site.HasGeositeCategories(geo.Remote) || !site.HasGeositeCategories(geo.Domestic) {
		if cfg.DNS.Default == "remote" {
			trace.chooseUpstream("remote", "default")
		} else {
			trace.chooseUpstream("domestic", "default")
		}
		return policy
	}

	policy.match = LookupMatch{Source: "leak_protection", Rule: leak.Mode}
	if trace != nil {
		routing := policy.match
		trace.Routing = &routing
	}
	policy.logRule = "leak_protection:" + leak.Mode
	if leak.Mode == "strict" {
		policy.action = ActionLeakBlock
		policy.lookupRule = policy.logRule
		policy.reply = new(dns.Msg).SetRcode(msg, dns.RcodeNameError)
		return policy
	}
	policy.servers = cfg.DNS.Remote
	trace.chooseUpstream("remote", "leak_protection")
	return policy
}

func (p queryPolicy) upstreamQuery(msg *dns.Msg) *dns.Msg {
	if p.rewriteName == "" {
		return msg
	}
	query := msg.Copy()
	query.Question[0].Name = p.rewriteName
	return query
}

func (p queryPolicy) applyCNAME(msg, reply *dns.Msg, ttl uint32) {
	if p.rewriteName == "" {
		return
	}
	reply.Question = append([]dns.Question(nil), msg.Question...)
	reply.Answer = append([]dns.RR{rewriteCNAME(msg.Question[0], p.rewriteName, ttl)}, reply.Answer...)
	// The upstream only authenticated its own records.
	reply.AuthenticatedData = false
}
