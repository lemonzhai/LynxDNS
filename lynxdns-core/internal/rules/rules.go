package rules

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
	"golang.org/x/net/idna"
	"github.com/miekg/dns"
)

type RuleType string

const (
	TypeRemote   RuleType = "remote"
	TypeDomestic RuleType = "domestic"
	TypeRedirect RuleType = "redirect"
	TypeBlock    RuleType = "block"
)

type MatchMode string

const (
	MatchExact    MatchMode = "exact"
	MatchSuffix   MatchMode = "suffix"
	MatchWildcard MatchMode = "wildcard"
	MatchRegex    MatchMode = "regex"
	MatchKeyword  MatchMode = "keyword"
)

type Rule struct {
	ID        string    `json:"id"`
	Type      RuleType  `json:"type"`
	Domain    string    `json:"domain"`
	Target    string    `json:"target"`
	Enabled   *bool     `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	matchMode MatchMode
	regex     *regexp.Regexp
	suffix    string
	keyword   string
}

type MatchResult struct {
	Matched    bool
	RuleType   RuleType
	Target     string
	RuleID     string
	RuleDomain string
}

type Engine struct {
	mu       sync.RWMutex
	rules    []*Rule
	nextID   int
	filePath string
}

func NewEngine() *Engine {
	return &Engine{
		rules:  make([]*Rule, 0),
		nextID: 1,
	}
}

func boolPtr(b bool) *bool { return &b }

func boolVal(b *bool) bool {
	if b == nil {
		return false
	}
	return *b
}

func (e *Engine) Add(rtype RuleType, domain string, target string, enabled bool) (*Rule, error) {
	r := &Rule{

		Type:      rtype,
		Domain:    domain,
		Target:    target,
		Enabled:   boolPtr(enabled),
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}

	if err := r.compile(); err != nil {
		return nil, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	for _, old := range e.rules {
		if old.Type == r.Type && old.Domain == r.Domain {
			return nil, ErrDuplicate
		}
	}
	r.ID = fmt.Sprintf("rule_%03d", e.nextID)
	e.rules = append(e.rules, r)
	e.nextID++
	if err := e.persistLocked(); err != nil {
		e.rules = e.rules[:len(e.rules)-1]
		e.nextID--
		return nil, err
	}

	return clone(r), nil
}

func (e *Engine) Update(id string, rtype RuleType, domain string, target string, enabled *bool) (*Rule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	for i, old := range e.rules {
		if old.ID != id {
			continue
		}
		r := clone(old)
		if domain != "" {
			r.Domain = domain
		}
		if target != "" {
			r.Target = target
		}
		if rtype != "" {
			r.Type = rtype
		}
		if enabled != nil {
			r.Enabled = boolPtr(*enabled)
		}
		r.UpdatedAt = time.Now().UTC()
		if err := r.compile(); err != nil {
			return nil, err
		}
		for _, other := range e.rules {
			if other.ID != id && other.Type == r.Type && other.Domain == r.Domain {
				return nil, ErrDuplicate
			}
		}
		previous := e.rules[i]
		e.rules[i] = r
		if err := e.persistLocked(); err != nil {
			e.rules[i] = previous
			return nil, err
		}
		return clone(r), nil
	}

	return nil, fmt.Errorf("rule not found: %s", id)
}

func (e *Engine) Delete(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	for i, r := range e.rules {
		if r.ID == id {
			old := append([]*Rule(nil), e.rules...)
			e.rules = append(e.rules[:i], e.rules[i+1:]...)
			if err := e.persistLocked(); err != nil {
				e.rules = old
				return err
			}
			return nil
		}
	}

	return fmt.Errorf("rule not found: %s", id)
}

func (e *Engine) Get(id string) (*Rule, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	for _, r := range e.rules {
		if r.ID == id {
			return clone(r), true
		}
	}
	return nil, false
}

func (e *Engine) List(rtype RuleType, enabledOnly bool) []*Rule {
	e.mu.RLock()
	defer e.mu.RUnlock()

	var result []*Rule
	for _, r := range e.rules {
		if rtype != "" && r.Type != rtype {
			continue
		}
		if enabledOnly && !boolVal(r.Enabled) {
			continue
		}
		result = append(result, clone(r))
	}
	return result
}

func (e *Engine) Reorder(ids []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	ruleMap := make(map[string]*Rule)
	for _, r := range e.rules {
		ruleMap[r.ID] = r
	}

	newRules := make([]*Rule, 0, len(ids))
	for _, id := range ids {
		if r, ok := ruleMap[id]; ok {
			newRules = append(newRules, r)
			delete(ruleMap, id)
		}
	}

	for _, r := range e.rules {
		if _, ok := ruleMap[r.ID]; ok {
			newRules = append(newRules, r)
		}
	}

	old := e.rules
	e.rules = newRules
	if err := e.persistLocked(); err != nil {
		e.rules = old
		return err
	}
	return nil
}

func (e *Engine) Match(domain string) *MatchResult {
	e.mu.RLock()
	defer e.mu.RUnlock()

	for _, r := range e.rules {
		if !boolVal(r.Enabled) {
			continue
		}
		if r.match(domain) {
			return &MatchResult{
				Matched:    true,
				RuleType:   r.Type,
				Target:     r.Target,
				RuleID:     r.ID,
				RuleDomain: r.Domain,
			}
		}
	}

	return &MatchResult{Matched: false}
}

func (r *Rule) compile() error {
	switch r.Type {
	case TypeRemote, TypeDomestic, TypeBlock:
	case TypeRedirect:
		if net.ParseIP(r.Target) == nil {
			return fmt.Errorf("redirect target must be an IP address")
		}
	default:
		return fmt.Errorf("unknown rule type: %s", r.Type)
	}
	r.Domain = strings.TrimSpace(r.Domain)
	if !strings.HasPrefix(r.Domain,"regexp:") && !strings.HasPrefix(r.Domain,"keyword:") {
		prefix := ""; domain := strings.TrimSuffix(r.Domain,".")
		if strings.HasPrefix(domain,"*.") { prefix="*."; domain=domain[2:] } else if strings.HasPrefix(domain,".") { prefix="."; domain=domain[1:] }
		ascii,err := idna.Lookup.ToASCII(domain); if err != nil { return fmt.Errorf("invalid international domain: %w",err) }
		if _,ok := dns.IsDomainName(ascii); !ok || ascii == "" { return fmt.Errorf("invalid domain") }
		r.Domain = prefix + strings.ToLower(ascii)
	}
	if r.Domain == "" {
		return fmt.Errorf("domain is required")
	}
	d := r.Domain
	r.regex = nil
	r.suffix = ""
	r.keyword = ""

	switch {
	case strings.HasPrefix(d, "regexp:"):
		pattern := strings.TrimPrefix(d, "regexp:")
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("invalid regex pattern: %s", pattern)
		}
		r.matchMode = MatchRegex
		r.regex = re

	case strings.HasPrefix(d, "keyword:"):
		r.matchMode = MatchKeyword
		r.keyword = strings.ToLower(strings.TrimPrefix(d, "keyword:"))

	case strings.HasPrefix(d, "*."):
		r.matchMode = MatchWildcard
		r.suffix = strings.ToLower(d[1:])

	case strings.HasPrefix(d, "."):
		r.matchMode = MatchSuffix
		r.suffix = strings.ToLower(d)

	default:
		r.matchMode = MatchExact
	}

	return nil
}

func (r *Rule) match(domain string) bool {
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	if ascii,err := idna.Lookup.ToASCII(domain); err == nil { domain = ascii }
	target := strings.ToLower(r.Domain)

	switch r.matchMode {
	case MatchExact:
		return domain == target

	case MatchSuffix:
		return strings.HasSuffix(domain, r.suffix) || domain == target[1:]

	case MatchWildcard:
		return strings.HasSuffix(domain, r.suffix) || domain == target[2:]

	case MatchRegex:
		if r.regex != nil {
			return r.regex.MatchString(domain)
		}
		return false

	case MatchKeyword:
		return strings.Contains(domain, r.keyword)
	}

	return false
}

func (e *Engine) LoadFromConfig(rules []struct {
	Type    string `yaml:"type" json:"type"`
	Domain  string `yaml:"domain" json:"domain"`
	Target  string `yaml:"target" json:"target"`
	Enabled *bool  `yaml:"enabled" json:"enabled"`
}) error {
	for _, r := range rules {
		enabled := true
		if r.Enabled != nil {
			enabled = *r.Enabled
		}
		if _, err := e.Add(RuleType(r.Type), r.Domain, r.Target, enabled); err != nil {
			return fmt.Errorf("failed to load rule %s: %w", r.Domain, err)
		}
	}
	return nil
}

var ErrDuplicate = errors.New("rule already exists")

func clone(r *Rule) *Rule {
	cp := *r
	if r.Enabled != nil {
		cp.Enabled = boolPtr(*r.Enabled)
	}
	return &cp
}
