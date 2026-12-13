package filters

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/miekg/dns"
)

const (
	MaxCustomBytes = 256 << 10
	maxCustomRules = 4096
	maxPatterns    = 128
)

type FilterAction string

const (
	ActionBlock   FilterAction = "block"
	ActionAllow   FilterAction = "allow"
	ActionRewrite FilterAction = "rewrite"
	ActionNone    FilterAction = "none"
)

type Decision struct {
	Action        FilterAction `json:"action"`
	Source        string       `json:"source,omitempty"`
	SourceName    string       `json:"source_name,omitempty"`
	Rule          string       `json:"rule,omitempty"`
	Line          int          `json:"line,omitempty"`
	Address       string       `json:"address,omitempty"`
	Important     bool         `json:"important,omitempty"`
	CanonicalName string       `json:"canonical_name,omitempty"`
	RCode         int          `json:"rcode,omitempty"`
	Records       []dns.RR     `json:"-"`
}

type RuleError struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

func (e *RuleError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Reason) }

// CustomRules is immutable after compilation, including in a draft preview.
type CustomRules struct{ *RuleSet }

func CompileCustomRules(text string) (*CustomRules, *RuleError) {
	return compileCustomRules(text, false)
}

func compileCustomRules(text string, saved bool) (*CustomRules, *RuleError) {
	if len(text) > MaxCustomBytes {
		return nil, &RuleError{Reason: "text_limit"}
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, &RuleError{Reason: "invalid_text"}
	}
	lines := strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n")
	set, issue := compileLinesWithLimit(lines, true, listBuildOptions{ruleLimit: maxCustomRules, savedCustom: saved})
	if issue != nil {
		return nil, issue
	}
	return &CustomRules{RuleSet: set}, nil
}
