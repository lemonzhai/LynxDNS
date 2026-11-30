package rules

import (
	"path/filepath"
	"testing"
)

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
