package rules

import (
	"errors"
	"testing"
)

func TestMatchModes(t *testing.T) {
	for _, tc := range []struct{ pattern, yes, no string }{
		{"example.test", "EXAMPLE.test", "badexample.test"},
		{".example.test", "a.example.test", "badexample.test"},
		{"*.example.test", "a.example.test", "badexample.test"},
		{`regexp:^ad[0-9]+\.test$`, "ad12.test", "xad12.test"},
		{"keyword:advert", "myadvert.test", "good.test"},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			e := NewEngine()
			if _, err := e.Add(TypeBlock, tc.pattern, "", true); err != nil {
				t.Fatal(err)
			}
			if !e.Match(tc.yes).Matched || e.Match(tc.no).Matched {
				t.Fatal("incorrect matching")
			}
		})
	}
}
func TestRulePriorityAndDisable(t *testing.T) {
	e := NewEngine()
	a, _ := e.Add(TypeBlock, "example.test", "", true)
	b, _ := e.Add(TypeRemote, "example.test", "", true)
	if e.Match("example.test").RuleID != a.ID {
		t.Fatal("priority")
	}
	e.Reorder([]string{b.ID, a.ID})
	if e.Match("example.test").RuleID != b.ID {
		t.Fatal("reorder")
	}
	disabled := false
	e.Update(b.ID, "", "", "", &disabled)
	if e.Match("example.test").RuleID != a.ID {
		t.Fatal("disabled rule matched")
	}
	e.Delete(a.ID)
	if e.Match("example.test").Matched {
		t.Fatal("deleted rule matched")
	}
}

func TestRuleChangesRejectEmptyPatternsAndClearStaleTargets(t *testing.T) {
	for _, action := range []RuleType{TypeBlock, TypeAllow, TypeDomestic, TypeRemote} {
		t.Run(string(action), func(t *testing.T) {
			e := NewEngine()
			r, err := e.Add(TypeRedirect, "valid.test", "192.0.2.8", true)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"regexp:", "keyword:  "} {
				if _, err := e.Add(action, bad, "", true); !errors.Is(err, errEmptyMatch) {
					t.Fatalf("add %q: %v", bad, err)
				}
				if _, err := e.Update(r.ID, action, bad, "", nil); !errors.Is(err, errEmptyMatch) {
					t.Fatalf("update to %q: %v", bad, err)
				}
			}
			if result := e.Match("valid.test"); result.RuleType != TypeRedirect || result.Target != "192.0.2.8" {
				t.Fatalf("invalid update changed the rule: %+v", result)
			}
			updated, err := e.Update(r.ID, action, "", "", nil)
			if err != nil || updated.Type != action || updated.Target != "" {
				t.Fatalf("stale target after switching to %s: %+v %v", action, updated, err)
			}
		})
	}
}
