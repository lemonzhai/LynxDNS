package filters

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
	"golang.org/x/net/publicsuffix"
)

// Client carries the DNS peer address and its configured filtering identity.
type Client struct {
	IP   netip.Addr
	Name string
	Tags []string
}

type clientSelector struct {
	prefix netip.Prefix
	name   string
}

type ruleOptions struct {
	key          string
	specificity  int
	important    bool
	badfilter    bool
	allowTypes   []uint16
	excludeTypes []uint16
	excludeNames []string
	allowClients []clientSelector
	skipClients  []clientSelector
	allowTags    []string
	skipTags     []string
	rewrite      *rewriteRule
	address      netip.Addr
}

func (r *filterRule) optionKey() string {
	if r.options == nil {
		return ""
	}
	return r.options.key
}

func (r *filterRule) hostAddress() netip.Addr {
	if r.options == nil {
		return netip.Addr{}
	}
	return r.options.address
}

func (r *filterRule) disabled() bool { return r.options != nil && r.options.badfilter }

func (o *ruleOptions) scoped() bool {
	return len(o.allowTypes)+len(o.excludeTypes)+len(o.excludeNames)+len(o.allowClients)+len(o.skipClients)+len(o.allowTags)+len(o.skipTags) > 0
}

func parseOptions(text string, exception bool) (*ruleOptions, string) {
	opts := &ruleOptions{}
	var keys []string
	seen := make(map[string]bool)
	for _, item := range splitOptions(text, ',') {
		name, value, assigned := strings.Cut(strings.TrimSpace(item), "=")
		value = strings.TrimSpace(value)
		if seen[name] {
			return nil, "invalid_modifier"
		}
		seen[name] = true

		switch name {
		case "important", "badfilter":
			if assigned {
				return nil, "invalid_modifier"
			}
			opts.important = opts.important || name == "important"
			opts.badfilter = opts.badfilter || name == "badfilter"
		case "dnstype":
			for part := range strings.SplitSeq(value, "|") {
				rr, excluded := strings.CutPrefix(part, "~")
				typ, valid := dns.StringToType[strings.ToUpper(rr)]
				if !valid || typ == dns.TypeNone || typ == dns.TypeReserved {
					return nil, "invalid_modifier"
				}
				if excluded {
					opts.excludeTypes = append(opts.excludeTypes, typ)
				} else {
					opts.allowTypes = append(opts.allowTypes, typ)
				}
			}
			value = strings.ToUpper(value)
		case "denyallow":
			for part := range strings.SplitSeq(value, "|") {
				if strings.HasSuffix(part, ".") {
					return nil, "trailing_dot"
				}
				suffix, wildcard := strings.CutSuffix(part, ".*")
				domain := NormalizeDomain(suffix)
				if domain == "" {
					return nil, "invalid_modifier"
				}
				if wildcard {
					domain += ".*"
				}
				opts.excludeNames = append(opts.excludeNames, domain)
			}
		case "client":
			for _, part := range splitOptions(value, '|') {
				text, excluded := strings.CutPrefix(strings.TrimSpace(part), "~")
				selector, valid := parseClientSelector(text)
				if !valid {
					return nil, "invalid_modifier"
				}
				if excluded {
					opts.skipClients = append(opts.skipClients, selector)
				} else {
					opts.allowClients = append(opts.allowClients, selector)
				}
			}
		case "ctag":
			for part := range strings.SplitSeq(value, "|") {
				tag, excluded := strings.CutPrefix(part, "~")
				if !ValidClientTag(tag) {
					return nil, "invalid_modifier"
				}
				if excluded {
					opts.skipTags = append(opts.skipTags, tag)
				} else {
					opts.allowTags = append(opts.allowTags, tag)
				}
			}
		case "dnsrewrite":
			_, fields, full := strings.Cut(value, ";")
			kind, _, _ := strings.Cut(fields, ";")
			if strings.HasSuffix(value, ".") && (!full || strings.EqualFold(kind, "CNAME")) {
				return nil, "trailing_dot"
			}
			opts.rewrite = parseRewrite(value, exception)
			if opts.rewrite == nil {
				return nil, "invalid_rewrite"
			}
			// An exception with an empty NOERROR response matches every
			// rewrite at its priority, like a bare @@…$dnsrewrite.
			if exception && opts.rewrite.empty && opts.rewrite.rcode == dns.RcodeSuccess {
				opts.rewrite.wildcard = true
			}
		case "~script", "~stylesheet", "~subdocument", "~object", "~image", "~xmlhttprequest",
			"~media", "~font", "~websocket", "~ping", "~other":
			// The DNS engine's hostname requests qualify for these rules.
			if assigned {
				return nil, "invalid_modifier"
			}
		default:
			return nil, "unsupported_modifier"
		}
		if name != "badfilter" {
			keys = append(keys, name+"="+value)
		}
	}
	slices.Sort(keys)
	opts.key = strings.Join(keys, "\x00")
	opts.specificity = len(keys)
	return opts, ""
}

func splitOptions(text string, separator byte) []string {
	var parts []string
	var quote byte
	start := 0
	for i := 0; i < len(text); i++ {
		switch ch := text[i]; {
		case ch == '\\':
			if i+1 < len(text) {
				i++
			}
		case ch == quote:
			quote = 0
		case quote == 0 && (ch == '\'' || ch == '"'):
			// A quote can start a name or a quoted option value. Apostrophes
			// inside unquoted names and TXT data are ordinary characters.
			if i == start || strings.ContainsRune("=|~ \t", rune(text[i-1])) {
				quote = ch
			}
		case quote == 0 && ch == separator:
			parts = append(parts, text[start:i])
			start = i + 1
		}
	}
	return append(parts, text[start:])
}

func parseClientSelector(text string) (clientSelector, bool) {
	if text == "" {
		return clientSelector{}, false
	}
	if text[0] == '\'' || text[0] == '"' {
		if len(text) < 2 || text[len(text)-1] != text[0] || escaped(text, len(text)-1) {
			return clientSelector{}, false
		}
		text = text[1 : len(text)-1]
	}
	if text == "" {
		return clientSelector{}, false
	}
	// DNS rule selectors use the address family written in the rule.
	// In particular a mapped IPv6 exception must not whitelist an IPv4 peer.
	if prefix, ok := literalPrefix(text); ok {
		return clientSelector{prefix: prefix}, true
	}
	if strings.ContainsRune(text, '/') {
		return clientSelector{}, false
	}
	text = strings.NewReplacer("\\,", ",", "\\|", "|", "\\'", "'", "\\\"", "\"", "\\\\", "\\").Replace(text)
	return clientSelector{name: text}, true
}

func literalPrefix(value string) (netip.Prefix, bool) {
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		return netip.PrefixFrom(ip, ip.BitLen()), true
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return netip.Prefix{}, false
	}
	return prefix.Masked(), true
}

// ClientPrefix normalizes mapped IPv4 for client profiles and access lists.
func ClientPrefix(value string) (netip.Prefix, bool) {
	prefix, ok := literalPrefix(value)
	if !ok {
		return netip.Prefix{}, false
	}
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix, true
}

func ValidClientTag(tag string) bool {
	if tag == "" {
		return false
	}
	for _, ch := range tag {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '_' {
			return false
		}
	}
	return true
}

func (o *ruleOptions) matches(name string, address bool, qtype uint16, client Client) bool {
	if slices.Contains(o.excludeTypes, qtype) || (len(o.allowTypes) > 0 && !slices.Contains(o.allowTypes, qtype)) {
		return false
	}
	if len(o.excludeNames) > 0 {
		if address {
			return false
		}
		for _, excluded := range o.excludeNames {
			if nameExcluded(name, excluded) {
				return false
			}
		}
	}
	if clientMatches(client, o.skipClients) || (len(o.allowClients) > 0 && !clientMatches(client, o.allowClients)) {
		return false
	}
	for _, tag := range client.Tags {
		if slices.Contains(o.skipTags, tag) {
			return false
		}
	}
	if len(o.allowTags) > 0 && !slices.ContainsFunc(client.Tags, func(tag string) bool { return slices.Contains(o.allowTags, tag) }) {
		return false
	}
	return true
}

func clientMatches(client Client, selectors []clientSelector) bool {
	for _, selector := range selectors {
		if selector.prefix.IsValid() {
			if selector.prefix.Contains(client.IP) {
				return true
			}
		} else if selector.name == client.Name {
			return true
		}
	}
	return false
}

func nameExcluded(name, pattern string) bool {
	if prefix, wildcard := strings.CutSuffix(pattern, ".*"); wildcard {
		public, icann := publicsuffix.PublicSuffix(name)
		label, found := strings.CutSuffix(name, "."+public)
		return icann && found && (label == prefix || strings.HasSuffix(label, "."+prefix))
	}
	return name == pattern || strings.HasSuffix(name, "."+pattern)
}
