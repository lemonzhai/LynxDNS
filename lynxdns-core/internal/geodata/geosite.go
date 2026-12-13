package geodata

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/miekg/dns"

	"github.com/lynxdns/lynxdns-core/internal/regexutil"
)

// Values in the GeoSite Domain.Type protobuf.
const (
	siteKeyword = iota
	siteRegexp
	siteRoot
	siteFull

	rootBit    = 1 << siteRoot
	domainBits = rootBit | 1<<siteFull
)

type GeoSiteMatcher struct {
	groups map[string]*siteGroup
}

type siteGroup struct {
	// One bit per rule kind. A category may contain the same value as
	// both a full match and a domain suffix, or as a keyword.
	kinds       map[string]uint8
	expressions []siteExpression
	keywords    []string
	entries     int
}

type siteExpression struct {
	required string
	re       *regexp.Regexp
}

func (s *GeoSiteMatcher) group(category string, size int) *siteGroup {
	key := strings.ToLower(strings.TrimSpace(category))
	group := s.groups[key]
	if group == nil {
		// Bound the initial allocation for large lists with many duplicates.
		group = &siteGroup{kinds: make(map[string]uint8, min(size, 1<<18))}
		s.groups[key] = group
	}
	return group
}

func (g *siteGroup) add(kind uint64, value string) error {
	if kind > siteFull {
		return fmt.Errorf("unsupported GeoSite rule type %d", kind)
	}
	if kind != siteRegexp {
		value = strings.ToLower(value)
	}
	if kind == siteRoot || kind == siteFull {
		value = strings.TrimSuffix(value, ".")
		if kind == siteRoot {
			value = strings.TrimPrefix(value, ".")
		}
	}
	if value == "" || !utf8.ValidString(value) {
		return fmt.Errorf("empty or invalid GeoSite value")
	}
	bit := uint8(1 << kind)
	if g.kinds[value]&bit != 0 {
		return nil
	}
	switch kind {
	case siteKeyword:
		g.keywords = append(g.keywords, value)
	case siteRegexp:
		re, err := regexp.Compile(value)
		if err != nil {
			return err
		}
		// A literal hit is only a candidate. Always verify the full regexp.
		literal := regexutil.RequiredLiteral(value, false)
		g.expressions = append(g.expressions, siteExpression{required: string(literal), re: re})
	case siteRoot, siteFull:
		if strings.ContainsAny(value, "<> \t\r\n/") {
			return fmt.Errorf("invalid domain entry")
		}
		if _, ok := dns.IsDomainName(value); !ok {
			return fmt.Errorf("invalid domain entry")
		}
	}
	g.kinds[value] |= bit
	g.entries++
	return nil
}

func (g *siteGroup) matches(name string) bool {
	if g.kinds[name]&domainBits != 0 {
		return true
	}
	for _, parent, found := strings.Cut(name, "."); found; _, parent, found = strings.Cut(parent, ".") {
		if g.kinds[parent]&rootBit != 0 {
			return true
		}
	}
	for _, word := range g.keywords {
		if strings.Contains(name, word) {
			return true
		}
	}
	for _, e := range g.expressions {
		if strings.Contains(name, e.required) && e.re.MatchString(name) {
			return true
		}
	}
	return false
}

// MatchedGeosite returns the original configured category in list order.
func (s *GeoSiteMatcher) MatchedGeosite(domain string, categories []string) string {
	if s == nil || len(categories) == 0 {
		return ""
	}
	name := strings.ToLower(strings.TrimSuffix(domain, "."))
	for _, cat := range categories {
		group := s.groups[strings.ToLower(strings.TrimSpace(cat))]
		if group != nil && group.matches(name) {
			return cat
		}
	}
	return ""
}

func (s *GeoSiteMatcher) HasGeositeCategories(categories []string) bool {
	if s == nil {
		return false
	}
	for _, cat := range categories {
		g := s.groups[strings.ToLower(strings.TrimSpace(cat))]
		if g != nil && g.entries > 0 {
			return true
		}
	}
	return false
}

func parseGeositeData(data []byte) (*GeoSiteMatcher, error) {
	matcher := &GeoSiteMatcher{groups: make(map[string]*siteGroup)}
	if !isProtobuf(data) {
		return matcher, matcher.readText(string(data))
	}
	err := walkCategories(data, func(name string, entries wireReader, count int) error {
		g := matcher.group(name, count)
		for len(entries) > 0 {
			k, _, value, err := entries.next()
			if err != nil {
				return err
			}
			if k != 2 {
				continue
			}
			v, typ, err := recordFields(value, 2)
			if err != nil {
				return err
			}
			if err := g.add(typ, string(v)); err != nil {
				return err
			}
		}
		return nil
	})
	return matcher, err
}

func (s *GeoSiteMatcher) readText(text string) error {
	var group *siteGroup
	for line := range strings.Lines(strings.TrimPrefix(text, "\uFEFF")) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var kind uint64
		switch {
		case strings.HasPrefix(line, "keyword:"):
			kind, line = siteKeyword, strings.TrimPrefix(line, "keyword:")
		case strings.HasPrefix(line, "regexp:"):
			kind, line = siteRegexp, strings.TrimPrefix(line, "regexp:")
		case strings.HasPrefix(line, "domain:"):
			kind, line = siteRoot, strings.TrimPrefix(line, "domain:")
		case strings.HasPrefix(line, "full:"):
			kind, line = siteFull, strings.TrimPrefix(line, "full:")
		case strings.HasPrefix(line, "@") || !strings.ContainsAny(line, "./"):
			key := strings.TrimSpace(strings.TrimPrefix(line, "@"))
			if key == "" {
				return fmt.Errorf("empty category")
			}
			group = s.group(key, 0)
			continue
		case strings.HasPrefix(line, "."):
			kind = siteRoot
		default:
			kind = siteFull
		}
		if group == nil {
			return fmt.Errorf("GeoSite entry without a category")
		}
		if err := group.add(kind, line); err != nil {
			return err
		}
	}
	return nil
}
