package filters

import (
	"bufio"
	"errors"
	"io"
	"iter"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/miekg/dns"
	"golang.org/x/net/idna"

	"github.com/lynxdns/lynxdns-core/internal/regexutil"
)

const maxRules = 500_000

// MaxSubscriptionRules is the largest supported active subscription profile.
const MaxSubscriptionRules = 1_000_000

const maxSubscriptionExpressions = 16_384
const maxSubscriptionSlowPatterns = 512

type listBuildOptions struct {
	ruleLimit     int
	compact       bool
	limitPatterns bool
	savedCustom   bool
	allowList     bool
}

// Subscription and bundled list rebuilds share a working-set budget.
var streamedBuild sync.Mutex

// RuleSet is an immutable index of compiled filtering rules.
type RuleSet struct {
	rules          []filterRule
	exact          map[string]int
	suffix         map[string]int
	shortcuts      map[string]int
	patterns       []int
	plain          *plainSource
	matchesURL     bool
	matchesAddress bool
	skipped        int
	firstIssue     *RuleError
}

type filterRule struct {
	text     string
	pattern  string
	expr     *regexp.Regexp
	options  *ruleOptions
	line     int
	next     int // One-based index, zero terminates a chain of rules with the same key.
	host     bool
	allow    bool
	matchURL bool
}

func (r *RuleSet) Count() int {
	if r == nil {
		return 0
	}
	count := len(r.rules)
	if r.plain != nil {
		count += r.plain.count
	}
	return count
}

// ParseList loads a DNS subscription or the built-in filter list. A browser-only
// or invalid line is skipped without discarding the rest of a mixed list.
func ParseList(text string) (*RuleSet, error) {
	start := strings.ToLower(text[:min(len(text), 512)])
	if strings.Contains(start, "<html") || strings.Contains(start, "<!doctype html") {
		return nil, errors.New("the URL returned HTML")
	}
	set, issue := compile(text, false)
	if issue != nil {
		return nil, issue
	}
	if set.Count() == 0 {
		return nil, errors.New("no supported DNS rules found")
	}
	return set, nil
}

func compile(text string, strict bool) (*RuleSet, *RuleError) {
	return compileLines(strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n"), strict)
}

// ParseListReader builds the index with a bounded line buffer. Oversized lines
// are skipped just as they are for text subscriptions.
func ParseListReader(reader io.Reader) (*RuleSet, error) {
	return parseListReader(reader, listBuildOptions{ruleLimit: maxRules})
}

func parseListReader(reader io.Reader, options listBuildOptions) (*RuleSet, error) {
	streamedBuild.Lock()
	defer streamedBuild.Unlock()
	input := bufio.NewReaderSize(reader, bufio.MaxScanTokenSize)
	header, err := input.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	start := strings.ToLower(string(header))
	if strings.Contains(start, "<html") || strings.Contains(start, "<!doctype html") {
		return nil, errors.New("the URL returned HTML")
	}
	if strings.HasPrefix(string(header), "\ufeff") {
		_, _ = input.Discard(3)
	}
	var readErr error
	lines := func(yield func(string) bool) {
		for {
			raw, err := input.ReadSlice('\n')
			oversized := errors.Is(err, bufio.ErrBufferFull)
			for errors.Is(err, bufio.ErrBufferFull) {
				raw, err = input.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				readErr = err
				return
			}
			if len(raw) > 0 || oversized {
				line := strings.TrimSuffix(string(raw), "\n")
				if oversized {
					line = oversizedMarker
				}
				if !yield(line) {
					return
				}
			}
			if err == io.EOF {
				return
			}
		}
	}
	set, issue := compileLinesWithLimit(lines, false, options)
	if issue != nil {
		return nil, issue
	}
	if readErr != nil {
		return nil, readErr
	}
	if set.Count() == 0 {
		return nil, errors.New("no supported DNS rules found")
	}
	return set, nil
}

// A scanner discards the rest of an oversized line before yielding one
// marker. This keeps line numbers and skipped-rule diagnostics consistent.
var oversizedMarker = strings.Repeat(" ", bufio.MaxScanTokenSize)

func (r *RuleSet) skip(line int, reason string) {
	r.skipped++
	if r.firstIssue == nil {
		r.firstIssue = &RuleError{Line: line, Reason: reason}
	}
}

func compileLines(lines iter.Seq[string], strict bool) (*RuleSet, *RuleError) {
	return compileLinesWithLimit(lines, strict, listBuildOptions{ruleLimit: maxRules})
}

func compileLinesWithLimit(lines iter.Seq[string], strict bool, options listBuildOptions) (*RuleSet, *RuleError) {
	rules := newRuleSet()
	var plain *plainBuilder
	if options.compact {
		plain = new(plainBuilder)
	}
	lineNumber, patterns, expressions := 0, 0, 0
	for raw := range lines {
		lineNumber++
		if len(raw) >= bufio.MaxScanTokenSize {
			if strict {
				return nil, &RuleError{Line: lineNumber, Reason: "line_limit"}
			}
			rules.skip(lineNumber, "line_limit")
			continue
		}
		line := strings.TrimSpace(raw)
		if line == "" || strings.ContainsRune("#![", rune(line[0])) {
			continue
		}
		if strings.ContainsRune(line, 0) || !utf8.ValidString(line) {
			rules.skip(lineNumber, "invalid_text")
			continue
		}
		if cosmeticRule(line) {
			rules.skip(lineNumber, "cosmetic")
			continue
		}
		entries, reason := parseLine(line, lineNumber, options.allowList)
		if reason != "" {
			// Older profiles could contain non-hostname rewrite targets.
			// Preserve unrelated saved rules while reporting each affected line.
			legacy := options.savedCustom && (reason == "trailing_dot" || reason == "invalid_rewrite")
			if strict && !legacy {
				return nil, &RuleError{Line: lineNumber, Reason: reason}
			}
			rules.skip(lineNumber, reason)
			// Preserve usable aliases on a partly malformed Hosts line.
		}
		for _, entry := range entries {
			if plain != nil && entry.subdomains && !entry.address && entry.rule.options == nil && entry.rule.expr == nil {
				plain.add(entry)
				if plain.count > 2*options.ruleLimit {
					return nil, &RuleError{Line: lineNumber, Reason: "rule_limit"}
				}
				continue
			}
			if !rules.add(entry, !strict) {
				continue
			}
			if options.limitPatterns && entry.rule.expr != nil {
				expressions++
				if expressions > maxSubscriptionExpressions || len(rules.patterns) > maxSubscriptionSlowPatterns {
					return nil, &RuleError{Line: lineNumber, Reason: "pattern_limit"}
				}
			}
			if strict && entry.patternLimit {
				patterns++
				if patterns > maxPatterns {
					return nil, &RuleError{Line: lineNumber, Reason: "pattern_limit"}
				}
			}
			if len(rules.rules) > options.ruleLimit || (strict && len(rules.rules) > maxCustomRules) {
				return nil, &RuleError{Line: lineNumber, Reason: "rule_limit"}
			}
		}
	}
	if plain != nil && plain.count > 0 {
		rules.plain = plain.finish()
		if rules.Count() > options.ruleLimit {
			return nil, &RuleError{Line: lineNumber, Reason: "rule_limit"}
		}
	}
	return rules, nil
}

func newRuleSet() *RuleSet {
	return &RuleSet{exact: make(map[string]int), suffix: make(map[string]int)}
}

type ruleEntry struct {
	rule         filterRule
	key          string
	subdomains   bool
	patternLimit bool
	address      bool
}

func (r *RuleSet) add(entry ruleEntry, deduplicate bool) bool {
	rule := entry.rule
	r.matchesURL = r.matchesURL || rule.matchURL
	r.matchesAddress = r.matchesAddress || entry.address || rule.expr != nil
	if rule.expr != nil && entry.key == "" {
		r.rules = append(r.rules, rule)
		r.patterns = append(r.patterns, len(r.rules))
		return true
	}

	index := r.exact
	if entry.subdomains {
		index = r.suffix
	}
	if rule.expr != nil {
		if r.shortcuts == nil {
			r.shortcuts = make(map[string]int)
		}
		index = r.shortcuts
	}

	rule.next = index[entry.key]
	if deduplicate {
		for i := rule.next; i != 0; i = r.rules[i-1].next {
			other := &r.rules[i-1]
			if other.pattern == rule.pattern && other.host == rule.host && other.optionKey() == rule.optionKey() &&
				other.hostAddress() == rule.hostAddress() && other.disabled() == rule.disabled() {
				return false
			}
		}
	}
	r.rules = append(r.rules, rule)
	index[entry.key] = len(r.rules)
	return true
}

func cosmeticRule(line string) bool {
	if strings.HasPrefix(strings.TrimPrefix(line, "@@"), "/") {
		return false
	}
	for _, marker := range []string{"##", "#@#", "#?#", "#@?#", "#$#", "#@$#", "#$?#", "#@$?#", "#%#", "#@%#", "$$", "$@$"} {
		if offset := strings.Index(line, marker); offset >= 0 && !strings.ContainsAny(line[:offset], "$^|/ \t") {
			return true
		}
	}
	return false
}

func parseLine(line string, number int, allowList bool) ([]ruleEntry, string) {
	rule := filterRule{text: line, line: number}
	hosts, _, _ := strings.Cut(line, "#")
	fields := strings.Fields(hosts)
	if len(fields) != 0 {
		if ip, err := netip.ParseAddr(fields[0]); err == nil && len(fields) > 1 {
			if ip.Zone() != "" {
				return nil, "invalid_hosts"
			}
			rule.host = true
			rule.options = &ruleOptions{address: ip.Unmap()}
			entries := make([]ruleEntry, 0, len(fields)-1)
			var issue string
			for _, alias := range fields[1:] {
				if !allowList && strings.HasSuffix(alias, ".") {
					if issue == "" {
						issue = "trailing_dot"
					}
					continue
				}
				name := NormalizeDomain(alias)
				if name == "" {
					issue = "invalid_hosts"
					continue
				}
				rule.pattern = name
				entries = append(entries, ruleEntry{rule: rule, key: name})
			}
			return entries, issue
		}
		// A trailing dot can be a label separator in an Adblock mask.
		// On dedicated allowlists, a bare FQDN must remain an exact match
		// so that "safe.example." cannot allow "safe.example.untrusted".
		if len(fields) == 1 {
			name := NormalizeDomain(fields[0])
			if !allowList && strings.HasSuffix(fields[0], ".") && bareHostname(name) {
				if strings.Contains(line, "#") {
					return nil, "trailing_dot"
				}
			} else if bareHostname(name) {
				rule.host, rule.pattern = true, name
				return []ruleEntry{{rule: rule, key: name}}, ""
			}
		}
	}

	value, allow := strings.CutPrefix(line, "@@")
	rule.allow = allow
	pattern, options, valid := splitPattern(value)
	if !valid {
		return nil, "invalid_regexp"
	}
	if options != "" {
		var reason string
		rule.options, reason = parseOptions(options, allow)
		if reason != "" {
			return nil, reason
		}
	}
	if pattern == "" || pattern == "*" || pattern == "|" || pattern == "||" {
		if rule.options == nil || !rule.options.scoped() {
			return nil, "invalid_pattern"
		}
		pattern = "*"
	} else if len(pattern) < 3 && (rule.options == nil || !rule.options.scoped()) {
		return nil, "invalid_pattern"
	}
	if base, oldAnchor := strings.CutSuffix(pattern, "/*"); oldAnchor {
		pattern = base + "^"
	}
	entry, reason := networkEntry(rule, pattern)
	if reason != "" {
		return nil, reason
	}
	return []ruleEntry{entry}, ""
}

func splitPattern(value string) (pattern, options string, valid bool) {
	if strings.HasPrefix(value, "/") {
		for end := len(value) - 1; end > 0; end-- {
			if value[end] != '/' || escaped(value, end) {
				continue
			}
			tail := value[end+1:]
			if tail == "" || strings.HasPrefix(tail, "$") {
				return value[:end+1], strings.TrimPrefix(tail, "$"), true
			}
		}
		// A legacy mask like /tracker. can match the slash in the engine's
		// synthetic address. Ordinary regular expressions require both slashes.
		if literal, _, _ := strings.Cut(value, "$"); !strings.HasSuffix(literal, ".") {
			return "", "", false
		}
	}
	for i := 0; i < len(value); i++ {
		if value[i] == '$' && !escaped(value, i) {
			return value[:i], value[i+1:], true
		}
	}
	return value, "", true
}

func escaped(text string, position int) bool {
	for offset := position - 1; offset >= 0 && text[offset] == '\\'; offset-- {
		if offset == 0 || text[offset-1] != '\\' {
			return (position-offset)%2 != 0
		}
	}
	return false
}

func networkEntry(rule filterRule, pattern string) (ruleEntry, string) {
	if len(pattern) > 1 && strings.HasPrefix(pattern, "/") && strings.HasSuffix(pattern, "/") {
		expr := pattern[1 : len(pattern)-1]
		if expr == "" {
			return ruleEntry{}, "invalid_regexp"
		}
		re, err := regexp.Compile("(?i:" + expr + ")")
		if err != nil {
			return ruleEntry{}, "invalid_regexp"
		}
		rule.pattern, rule.expr = pattern, re
		if rule.allow {
			rule.pattern = "@@" + rule.pattern
		}
		return ruleEntry{rule: rule, key: regexpShortcut(expr), patternLimit: true}, ""
	}
	if pattern == "" || strings.ContainsFunc(pattern, unicode.IsSpace) || strings.ContainsAny(pattern, "#\x00") {
		return ruleEntry{}, "invalid_pattern"
	}
	pattern = strings.ToLower(pattern)
	rule.pattern = pattern
	if rule.allow {
		rule.pattern = "@@" + pattern
	}

	// The common domain-anchored rules take a hostname lookup and an optional
	// walk of its parent names. This keeps large DNS lists out of the regexp path.
	if name, scoped := strings.CutPrefix(pattern, "||"); scoped && strings.HasSuffix(name, "^") && !strings.HasSuffix(name, ".^") {
		original := name[:len(name)-1]
		target := original
		address, addrErr := netip.ParseAddr(target)
		if addrErr == nil {
			if address.Zone() != "" {
				return ruleEntry{}, "invalid_pattern"
			}
			target = address.Unmap().String()
		} else {
			target = NormalizeDomain(target)
		}
		if target != "" {
			if target != original {
				rule.pattern = "||" + target + "^"
				if rule.allow {
					rule.pattern = "@@" + rule.pattern
				}
			}
			return ruleEntry{rule: rule, key: target, subdomains: true, address: addrErr == nil}, ""
		}
	}
	if ip, err := netip.ParseAddr(pattern); err == nil {
		if ip.Zone() != "" {
			return ruleEntry{}, "invalid_pattern"
		}
		pattern = ip.Unmap().String()
		// A bare address is a network pattern and can match the text of an
		// address in an answer, just like any other unanchored pattern.
	}

	rule.matchURL = strings.HasPrefix(pattern, "http://") || strings.HasPrefix(pattern, "https://") ||
		strings.HasPrefix(pattern, "://") || strings.HasPrefix(pattern, "/")
	expr, shortcut := adblockExpression(pattern)
	re, err := regexp.Compile(expr)
	if err != nil {
		return ruleEntry{}, "invalid_pattern"
	}
	rule.expr = re
	return ruleEntry{rule: rule, key: shortcut, patternLimit: strings.Contains(pattern, "*")}, ""
}

const shortcutLength = 5

// Only index a literal that every match must contain. Branches and
// optional repetitions cannot supply such a guarantee. An expression
// without a shortcut still participates in the full regexp scan.
func regexpShortcut(expr string) string {
	literal := regexutil.RequiredLiteral(expr, true)
	if len(literal) < shortcutLength {
		return ""
	}
	for _, ch := range literal[:shortcutLength] {
		if ch > unicode.MaxASCII {
			return ""
		}
	}
	return strings.ToLower(string(literal[:shortcutLength]))
}

func adblockExpression(pattern string) (expression, shortcut string) {
	var out strings.Builder
	trailing := strings.HasSuffix(pattern, "|") && !escaped(pattern, len(pattern)-1)
	if trailing {
		pattern = strings.TrimSuffix(pattern, "|")
	}
	switch {
	case strings.HasPrefix(pattern, "||"):
		out.WriteString("(^|\\.)")
		pattern = pattern[2:]
	case strings.HasPrefix(pattern, "|"):
		out.WriteByte('^')
		pattern = pattern[1:]
	}
	for len(pattern) > 0 {
		end := strings.IndexAny(pattern, "*^\\")
		if end < 0 {
			end = len(pattern)
		}
		literal := pattern[:end]
		if shortcut == "" && len(literal) >= shortcutLength {
			shortcut = literal[:shortcutLength]
		}
		out.WriteString(regexp.QuoteMeta(literal))
		pattern = pattern[end:]
		if len(pattern) == 0 {
			break
		}
		switch pattern[0] {
		case '*':
			out.WriteString(".*")
		case '^':
			out.WriteString("($|[^a-z0-9.%_ -])")
		case '\\':
			if len(pattern) > 1 {
				char, size := utf8.DecodeRuneInString(pattern[1:])
				out.WriteString(regexp.QuoteMeta(string(char)))
				pattern = pattern[size:]
			} else {
				out.WriteString("\\\\")
			}
		}
		pattern = pattern[1:]
	}
	if trailing {
		out.WriteByte('$')
	}
	return out.String(), shortcut
}

func bareHostname(name string) bool {
	if name == "" || strings.Contains(name, "_") {
		return false
	}
	label := ""
	for part := range strings.SplitSeq(name, ".") {
		if part == "" || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		label = part
	}
	return len(label) >= 2 && (strings.HasPrefix(label, "xn--") ||
		(isASCIILetter(label[0]) && isASCIILetter(label[len(label)-1])))
}

func isASCIILetter(ch byte) bool { return ch >= 'a' && ch <= 'z' }

// NormalizeDomain accepts DNS host names and converts IDNs to ASCII.
func NormalizeDomain(value string) string {
	value = strings.TrimSuffix(strings.ToLower(value), ".")
	if value == "" {
		return ""
	}
	if strings.IndexFunc(value, func(r rune) bool { return r > 127 }) >= 0 {
		var err error
		if value, err = idna.Lookup.ToASCII(value); err != nil {
			return ""
		}
	}
	if len(value) > 253 {
		return ""
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return ""
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
			return ""
		}
	}
	if _, ok := dns.IsDomainName(value); !ok {
		return ""
	}
	return value
}
