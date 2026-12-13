package filters

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// Evaluation holds one consistent filtering snapshot for the query and answer.
type Evaluation struct {
	threat, adult *liveLists
	live          *liveLists
	builtin       *RuleSet
	draft         *CustomRules
	client        Client
	explain       bool
	diagnostic    bool
}

// ForDiagnostic evaluates this snapshot without updating its live verdict
// memo. Detailed diagnostics also include source-file line numbers.
func (e Evaluation) ForDiagnostic(explain bool) Evaluation {
	e.diagnostic, e.explain = true, explain
	return e
}

func (s *Store) Evaluation(builtin *RuleSet, draft *CustomRules, client Client) Evaluation {
	view := Evaluation{builtin: builtin, draft: draft, client: client}
	view.client.IP = client.IP.Unmap()
	if s != nil {
		view.live = s.live.Load()
		if draft == nil && view.live != nil {
			view.draft = view.live.custom
		}
	}
	return view
}

// WithCategories retains a single generation for request and response
// filtering while allowing independent per-client classification settings.
func (e Evaluation) WithCategories(regular, threat, adult bool) Evaluation {
	if e.live != nil {
		if threat {
			e.threat = e.live.threat
		}
		if adult {
			e.adult = e.live.adult
		}
	}
	if !regular {
		e.live = nil
		e.draft = nil
		e.builtin = nil
	}
	return e
}
func (e Evaluation) Active() bool {
	return e.threat != nil || e.adult != nil || e.builtin.Count() > 0 || e.draft != nil && e.draft.Count() > 0 || e.live != nil && len(e.live.lists) > 0
}

func (e Evaluation) Decide(name string, qtype uint16) Decision {
	return e.decide(name, qtype, false)
}

func (e Evaluation) Response(value string, rrtype uint16) Decision {
	return e.decide(value, rrtype, true)
}

// ResponseAddress avoids address formatting and matching when this snapshot
// contains only rules which can match hostnames.
func (e Evaluation) ResponseAddress(address netip.Addr, rrtype uint16) Decision {
	if (e.threat == nil || !e.threat.addressRules) && (e.adult == nil || !e.adult.addressRules) && !e.builtin.canMatchAddress() && (e.draft == nil || !e.draft.canMatchAddress()) {
		if e.live == nil || !e.live.addressRules && !slices.ContainsFunc(e.live.lists, func(list liveSubscription) bool { return list.rules.canMatchAddress() }) {
			return Decision{Action: ActionNone}
		}
	}
	return e.match(address.Unmap().String(), rrtype, true, true)
}

func (r *RuleSet) canMatchAddress() bool { return r != nil && r.matchesAddress }

// Keep the simple entry point for consumers that do not have a client identity
// or a built-in rule set.
func (s *Store) Decide(name string, qtype uint16, draft *CustomRules) Decision {
	return s.Evaluation(nil, draft, Client{}).Decide(name, qtype)
}

type ruleMatch struct {
	rule      *filterRule
	plain     string
	plainLine int32
	group     int
	kind      string
	name      string
}

func (e Evaluation) decide(name string, qtype uint16, response bool) Decision {
	none := Decision{Action: ActionNone}
	if !e.Active() {
		return none
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" {
		return none
	}
	if (name[0] >= '0' && name[0] <= '9') || strings.IndexByte(name, ':') >= 0 {
		if address, err := netip.ParseAddr(name); err == nil {
			if address.Zone() != "" {
				return none
			}
			return e.match(address.Unmap().String(), qtype, response, true)
		}
	}
	return e.match(name, qtype, response, false)
}

func (e Evaluation) match(name string, qtype uint16, response, address bool) Decision {
	d := e.baseMatch(name, qtype, response, address)
	if d.Action != ActionNone || e.threat == nil && e.adult == nil {
		return d
	}
	for i, list := range [2]*liveLists{e.threat, e.adult} {
		if list == nil {
			continue
		}
		view := Evaluation{live: list, client: e.client, diagnostic: e.diagnostic, explain: e.explain}
		v := view.baseMatch(name, qtype, response, address)
		// Category lists classify; they cannot redirect traffic or whitelist
		// domains in another feed category.
		if v.Action == ActionBlock {
			v.Source = "threat"
			if i == 1 {
				v.Source = "adult"
			}
			v.Address = ""
			v.Records = nil
			return v
		}
	}
	return d
}

func (e Evaluation) baseMatch(name string, qtype uint16, response, address bool) Decision {
	if !e.diagnostic && e.live != nil && e.live.plainOnly && e.builtin.Count() == 0 && (e.draft == nil || e.draft.Count() == 0) {
		if address {
			return Decision{Action: ActionNone}
		}
		return e.live.decidePlain(name)
	}
	// Explicit allow subscriptions are evaluated before the shared custom and
	// block lists, including their important rules and DNS rewrites.
	var small [8]ruleMatch
	matches := small[:0]
	if e.live != nil {
		if !address && e.live.plainAllow {
			matches = e.live.appendPlain(matches, name, Allow)
		}
		for i, list := range e.live.lists {
			if list.kind == Allow {
				matches = list.rules.appendMatches(matches, name, address, qtype, e.client, i+1, "subscription", list.name)
			}
		}
	}
	allowed := bestMatch(removeDisabled(matches))
	if allowed.valid() {
		return allowed.decision(ActionAllow, e.explain)
	}

	matches = small[:0]
	if e.draft != nil {
		matches = e.draft.appendMatches(matches, name, address, qtype, e.client, 0, "custom", "")
	}
	group := 1
	if e.live != nil {
		if !address && e.live.plainBlock {
			matches = e.live.appendPlain(matches, name, Block)
		}
		for i, list := range e.live.lists {
			if list.kind == Block {
				matches = list.rules.appendMatches(matches, name, address, qtype, e.client, i+1, "subscription", list.name)
			}
		}
		group += len(e.live.lists)
	}
	matches = e.builtin.appendMatches(matches, name, address, qtype, e.client, group, "builtin", "")
	if len(matches) == 0 {
		return Decision{Action: ActionNone}
	}
	matches = removeDisabled(matches)
	if rewrite, ok := evaluateRewrite(matches, name, qtype, e.explain); ok {
		return rewrite
	}
	best := bestMatch(matches)
	if !best.valid() {
		return Decision{Action: ActionNone}
	}
	if best.exception() {
		return best.decision(ActionAllow, e.explain)
	}
	if best.rule != nil && best.rule.hostAddress().IsValid() && !response {
		return evaluateHosts(matches, best, qtype, e.explain)
	}
	return best.decision(ActionBlock, e.explain)
}

func (r *RuleSet) appendMatches(matches []ruleMatch, name string, address bool, qtype uint16, client Client, group int, kind, list string) []ruleMatch {
	if r == nil || len(r.rules) == 0 || address && !r.matchesAddress {
		return matches
	}
	url := name
	if r.matchesURL {
		url = "http://" + name
	}
	appendRule := func(rule *filterRule) {
		if rule.expr != nil {
			target := name
			if rule.matchURL {
				target = url
			}
			if !rule.expr.MatchString(target) {
				return
			}
		}
		if rule.options != nil && !rule.options.matches(name, address, qtype, client) {
			return
		}
		matches = append(matches, ruleMatch{rule: rule, group: group, kind: kind, name: list})
	}
	appendChain := func(i int) {
		for ; i != 0; i = r.rules[i-1].next {
			appendRule(&r.rules[i-1])
		}
	}

	appendChain(r.exact[name])
	appendChain(r.suffix[name])
	if !address && len(r.suffix) > 0 {
		for _, parent, found := strings.Cut(name, "."); found; _, parent, found = strings.Cut(parent, ".") {
			appendChain(r.suffix[parent])
		}
	}
	if len(r.shortcuts) > 0 {
		for i := 0; i+shortcutLength <= len(url); i++ {
			key := url[i : i+shortcutLength]
			if first := r.shortcuts[key]; first != 0 && !strings.Contains(url[:i+shortcutLength-1], key) {
				appendChain(first)
			}
		}
	}
	for _, index := range r.patterns {
		appendRule(&r.rules[index-1])
	}
	return matches
}

func removeDisabled(matches []ruleMatch) []ruleMatch {
	type signature struct{ pattern, options string }
	var disabled map[signature]struct{}
	for _, candidate := range matches {
		if candidate.rule != nil && candidate.rule.disabled() {
			if disabled == nil {
				disabled = make(map[signature]struct{})
			}
			disabled[signature{candidate.rule.pattern, candidate.rule.optionKey()}] = struct{}{}
		}
	}
	if disabled == nil {
		return matches
	}
	return slices.DeleteFunc(matches, func(candidate ruleMatch) bool {
		rule := candidate.rule
		if rule == nil {
			_, off := disabled[signature{pattern: candidate.plainPattern()}]
			return off
		}
		_, off := disabled[signature{rule.pattern, rule.optionKey()}]
		return !rule.host && off
	})
}

func bestMatch(matches []ruleMatch) ruleMatch {
	var best ruleMatch
	for _, candidate := range matches {
		if (candidate.rule == nil || candidate.rule.options == nil || candidate.rule.options.rewrite == nil) && candidate.precedes(best) {
			best = candidate
		}
	}
	return best
}

func (m ruleMatch) valid() bool { return m.rule != nil || m.plainLine != 0 }

func (m ruleMatch) exception() bool {
	if m.rule != nil {
		return m.rule.allow
	}
	return m.plainLine < 0
}

func (m ruleMatch) line() int {
	if m.rule != nil {
		return m.rule.line
	}
	if m.plainLine < 0 {
		return int(-m.plainLine)
	}
	return int(m.plainLine)
}

func (m ruleMatch) plainPattern() string {
	if m.exception() {
		return "@@||" + m.plain + "^"
	}
	return "||" + m.plain + "^"
}

func (m ruleMatch) priority() int {
	switch {
	case !m.valid():
		return 0
	case m.rule != nil && m.rule.options != nil && m.rule.options.important:
		if m.rule.allow {
			return 6
		}
		return 5
	case m.exception():
		return 4
	case m.rule == nil || !m.rule.host:
		// A matching network rule takes precedence over Hosts entries,
		// even when the latter provide an explicit address.
		return 3
	case m.rule.hostAddress().IsValid():
		return 2
	default:
		return 1
	}
}

func (m ruleMatch) precedes(other ruleMatch) bool {
	if m.priority() != other.priority() {
		return m.priority() > other.priority()
	}
	if m.specificity() != other.specificity() {
		return m.specificity() > other.specificity()
	}
	return m.group < other.group || (m.group == other.group && m.line() < other.line())
}

func (m ruleMatch) specificity() int {
	if m.rule != nil && m.rule.options != nil {
		return m.rule.options.specificity
	}
	return 0
}

func (m ruleMatch) decision(action FilterAction, explain bool) Decision {
	d := Decision{Action: action, Source: m.kind, SourceName: m.name}
	if explain || m.kind == "custom" {
		d.Line = m.line()
	}
	if m.rule == nil {
		d.Rule = m.plainPattern()
		return d
	}
	d.Rule = m.rule.text
	if m.kind != "custom" && m.rule.options == nil && strings.HasPrefix(strings.TrimPrefix(m.rule.pattern, "@@"), "||") &&
		strings.HasSuffix(m.rule.pattern, "^") && m.rule.expr == nil {
		d.Rule = m.rule.pattern
	}
	if m.rule.options != nil {
		d.Important = m.rule.options.important
	}
	return d
}

// In a mixed Hosts answer a bare domain contributes the implicit IPv4
// address 0.0.0.0. A standalone bare block still uses the local blocking mode.
func (m ruleMatch) hostsAnswer() netip.Addr {
	if m.rule == nil || !m.rule.host {
		return netip.Addr{}
	}
	if ip := m.rule.hostAddress(); ip.IsValid() {
		return ip
	}
	return netip.IPv4Unspecified()
}

func evaluateHosts(matches []ruleMatch, best ruleMatch, qtype uint16, explain bool) Decision {
	d := best.decision(ActionBlock, explain)
	if qtype != dns.TypeA && qtype != dns.TypeAAAA {
		return d
	}

	var ordered []ruleMatch
	for _, candidate := range matches {
		ip := candidate.hostsAnswer()
		if ip.IsValid() && ip.Is4() == (qtype == dns.TypeA) {
			ordered = append(ordered, candidate)
		}
	}
	if len(ordered) == 0 {
		ip := netip.IPv6Unspecified()
		if qtype == dns.TypeA {
			ip = netip.IPv4Unspecified()
		}
		d.Records = []dns.RR{addressRecord(ip)}
		return d
	}

	slices.SortFunc(ordered, compareMatchOrder)
	d = ordered[0].decision(ActionBlock, explain)
	var addresses []netip.Addr
	for _, candidate := range ordered {
		ip := candidate.hostsAnswer()
		if slices.Contains(addresses, ip) {
			continue
		}
		addresses = append(addresses, ip)
		d.Records = append(d.Records, addressRecord(ip))
		if !ip.IsUnspecified() && !ip.IsLoopback() {
			d.Action = ActionRewrite
		}
	}
	d.Address = addresses[0].String()
	return d
}

func compareMatchOrder(a, b ruleMatch) int {
	if a.group != b.group {
		return cmp.Compare(a.group, b.group)
	}
	return cmp.Compare(a.line(), b.line())
}

func evaluateRewrite(matches []ruleMatch, name string, qtype uint16, explain bool) (Decision, bool) {
	var included []ruleMatch
	var exceptions []*ruleOptions
	for _, candidate := range matches {
		if candidate.rule == nil {
			continue
		}
		opts := candidate.rule.options
		if opts == nil || opts.rewrite == nil {
			continue
		}
		if candidate.rule.allow {
			exceptions = append(exceptions, opts)
		} else {
			included = append(included, candidate)
		}
	}
	if len(included) == 0 {
		return Decision{}, false
	}

	slices.SortFunc(included, compareMatchOrder)
	var d Decision
	var empty ruleMatch
	records := make(map[string]struct{})
	for _, candidate := range included {
		rw := candidate.rule.options.rewrite
		if slices.ContainsFunc(exceptions, func(exception *ruleOptions) bool {
			if candidate.rule.options.important && !exception.important {
				return false
			}
			return exception.rewrite.wildcard || exception.rewrite.same(rw)
		}) {
			continue
		}
		switch {
		case rw.rcode != dns.RcodeSuccess:
			result := candidate.decision(ActionRewrite, explain)
			result.RCode = rw.rcode
			return result, true
		case rw.empty:
			if empty.rule == nil {
				empty = candidate
			}
		case rw.cname != "":
			// A CNAME and a non-success RCODE both terminate the rewrite
			// sequence. A self-alias cancels it and resumes normal filtering.
			if rw.cname == dns.Fqdn(name) {
				return Decision{}, false
			}
			result := candidate.decision(ActionRewrite, explain)
			result.CanonicalName = rw.cname
			return result, true
		default:
			if d.Action == "" {
				d = candidate.decision(ActionRewrite, explain)
			}
			if rw.record == nil || rw.record.Header().Rrtype != qtype {
				continue
			}
			key := rw.record.String()
			if _, seen := records[key]; !seen {
				records[key] = struct{}{}
				d.Records = append(d.Records, rw.record)
				if d.Address == "" {
					switch rr := rw.record.(type) {
					case *dns.A:
						d.Address = rr.A.String()
					case *dns.AAAA:
						d.Address = rr.AAAA.String()
					}
				}
			}
		}
	}
	if d.Action == "" && empty.rule != nil {
		d = empty.decision(ActionRewrite, explain)
	}
	return d, d.Action != ""
}
