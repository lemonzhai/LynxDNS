package rules

import (
	"errors"
	"fmt"
	"slices"
)

const RuleBundleVersion = 1

type BundleRule struct {
	Type    RuleType `json:"type"`
	Domain  string   `json:"domain"`
	Target  string   `json:"target,omitempty"`
	Enabled *bool    `json:"enabled,omitempty"`
	TTL     *uint32  `json:"ttl,omitempty"`

	sourceLine int
}

// RuleBundle stores rules in priority order and leaves identity to the destination.
type RuleBundle struct {
	Version int          `json:"version"`
	Rules   []BundleRule `json:"rules"`
}

type ImportResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

type ImportRuleError struct {
	Index  int    `json:"index"`
	Line   int    `json:"line,omitempty"`
	Reason string `json:"reason"`
}

func (e *ImportRuleError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Reason)
	}
	return fmt.Sprintf("rule %d: %s", e.Index, e.Reason)
}

func (e *Engine) ExportRules() RuleBundle {
	current := e.List("", false)
	bundle := RuleBundle{Version: RuleBundleVersion, Rules: make([]BundleRule, 0, len(current))}
	for _, rule := range current {
		bundle.Rules = append(bundle.Rules, BundleRule{
			Type: rule.Type, Domain: rule.Domain, Target: rule.Target,
			Enabled: boolPtr(boolVal(rule.Enabled)), TTL: rule.TTL,
		})
	}
	return bundle
}

// ImportRules validates the input and appends new rules in one durable update.
func (e *Engine) ImportRules(entries []BundleRule) (ImportResult, error) {
	compiled := make([]*Rule, 0, len(entries))
	for i, entry := range entries {
		enabled := entry.Enabled == nil || *entry.Enabled
		rule := newRule(entry.Type, entry.Domain, entry.Target, enabled, entry.TTL)
		// Existing snapshots can contain legacy empty patterns that were disabled on load.
		if err := rule.compile(); err != nil && (enabled || !errors.Is(err, errEmptyMatch)) {
			return ImportResult{}, &ImportRuleError{Index: i + 1, Line: entry.sourceLine, Reason: err.Error()}
		}
		compiled = append(compiled, rule)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	type ruleKey struct {
		kind   RuleType
		domain string
	}
	seen := make(map[ruleKey]struct{}, len(e.rules)+len(compiled))
	for _, rule := range e.rules {
		seen[ruleKey{rule.Type, rule.Domain}] = struct{}{}
	}
	added := make([]*Rule, 0, len(compiled))
	for _, rule := range compiled {
		key := ruleKey{rule.Type, rule.Domain}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		rule.ID = fmt.Sprintf("rule_%03d", e.nextID+len(added))
		added = append(added, rule)
	}

	result := ImportResult{Added: len(added), Skipped: len(entries) - len(added)}
	if result.Added == 0 {
		return result, nil
	}
	oldRules, oldNextID := e.rules, e.nextID
	e.rules = append(slices.Clone(oldRules), added...)
	e.nextID += result.Added
	if err := e.persistLocked(); err != nil {
		e.rules, e.nextID = oldRules, oldNextID
		return ImportResult{}, err
	}
	return result, nil
}
