package rules

import "testing"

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
