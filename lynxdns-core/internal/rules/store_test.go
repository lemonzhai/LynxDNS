package rules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPersistRedirectTTLAndIsolateCallerPointers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	e := NewEngine()
	if err := e.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	var ttl uint32
	rule, err := e.AddWithTTL(TypeRedirect, "example.test", "192.0.2.1", true, &ttl)
	if err != nil {
		t.Fatal(err)
	}
	ttl = 10
	*rule.TTL = 20
	reopened := NewEngine()
	if err := reopened.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	match := e.Match("example.test")
	if match.TTL == nil || *match.TTL != 0 || *reopened.Match("example.test").TTL != 0 {
		t.Fatal("zero-valued override did not survive storing and reopening")
	}
	*match.TTL = 30
	if *e.Match("example.test").TTL != 0 {
		t.Fatal("Match exposed a mutable TTL pointer")
	}
	updated, err := e.UpdateWithTTL(rule.ID, "", "", "", nil, TTLUpdate{Present: true, Value: &ttl})
	if err != nil || updated.TTL == nil || *updated.TTL != 10 {
		t.Fatalf("set override: %+v, %v", updated, err)
	}
	ttl = 90
	*updated.TTL = 60
	if *e.Match("example.test").TTL != 10 {
		t.Fatal("UpdateWithTTL shared a mutable TTL pointer")
	}
	if _, err := e.Update(rule.ID, TypeBlock, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := reopened.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	after := reopened.Match("example.test")
	if after.RuleType != TypeBlock || after.TTL != nil || after.Target != "" {
		t.Fatalf("stale override or target after switching action: %+v", after)
	}
}

func TestOpenStoreMakesLegacyEmptyPatternsInactive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	data := `{"version":1,"next_id":5,"rules":[
		{"id":"rule_001","type":"block","domain":"regexp:","enabled":true},
		{"id":"rule_002","type":"block","domain":"keyword: ","enabled":true},
		{"id":"rule_003","type":"block","domain":"valid.test","target":"192.0.2.9","enabled":true},
		{"id":"rule_004","type":"redirect","domain":"redirect.test","target":"192.0.2.10","enabled":true}
	]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	e := NewEngine()
	if err := e.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	if e.Match("unrelated.test").Matched {
		t.Fatal("legacy empty rule matched an unrelated domain")
	}
	list := e.List("", false)
	if len(list) != 4 || boolVal(list[0].Enabled) || boolVal(list[1].Enabled) || list[2].Target != "" {
		t.Fatalf("unexpected rules after loading: %+v", list)
	}
	if result := e.Match("redirect.test"); result.RuleType != TypeRedirect || result.Target != "192.0.2.10" {
		t.Fatalf("loaded redirect did not keep its target: %+v", result)
	}
	if _, err := e.Update("rule_002", TypeBlock, "keyword:fixed", "", boolPtr(true)); err != nil {
		t.Fatal(err)
	}
	if result := e.Match("fixed.test"); result.RuleID != "rule_002" {
		t.Fatalf("corrected rule was not applied: %+v", result)
	}
}

func TestRulesPersistEveryMutationAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	e := NewEngine()
	if err := e.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	a, err := e.Add(TypeBlock, "one.test", "", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.Add(TypeBlock, "two.test", "", true)
	if err != nil {
		t.Fatal(err)
	}
	a.Domain = "changed.test"
	*a.Enabled = false
	if !e.Match("one.test").Matched {
		t.Fatal("returned rule shares mutable state")
	}
	if err := e.Reorder([]string{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Update(a.ID, TypeBlock, "three.test", "", nil); err != nil {
		t.Fatal(err)
	}
	n := NewEngine()
	if err := n.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	if n.List("", false)[0].ID != b.ID || !n.Match("three.test").Matched {
		t.Fatal("rules or order lost on restart")
	}
	if err := n.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	last := NewEngine()
	if err := last.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	if len(last.List("", false)) != 1 {
		t.Fatal("delete not persisted")
	}
	c, err := last.Add(TypeBlock, "four.test", "", true)
	if err != nil || c.ID == a.ID || c.ID == b.ID {
		t.Fatal("ID reused after restart")
	}
	last.filePath = filepath.Join(t.TempDir(), "missing", "rules.json")
	if _, err := last.Update(c.ID, TypeBlock, "five.test", "", nil); err == nil {
		t.Fatal("save error ignored")
	}
	if !last.Match("four.test").Matched {
		t.Fatal("failed update changed memory")
	}
	if err := last.Delete(c.ID); err == nil || !last.Match("four.test").Matched {
		t.Fatal("failed deletion changed memory")
	}
}
