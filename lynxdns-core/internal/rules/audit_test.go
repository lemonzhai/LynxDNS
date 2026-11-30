//go:build audit

package rules

import (
	"sync"
	"testing"
)

func TestAuditMixedCaseSuffix(t *testing.T) {
	e := NewEngine()
	e.Add(TypeBlock, ".Example.TEST", "", true)
	if !e.Match("a.example.test").Matched {
		t.Fatal("DNS suffix must be case insensitive")
	}
}
func TestAuditFailedUpdateAtomic(t *testing.T) {
	e := NewEngine()
	r, _ := e.Add(TypeBlock, "example.test", "", true)
	if _, err := e.Update(r.ID, "", "regexp:[", "", nil); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if !e.Match("example.test").Matched {
		t.Fatal("rejected update changed live rule")
	}
}
func TestAuditConcurrentIDs(t *testing.T) {
	e := NewEngine()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.Add(TypeBlock, "example.test", "", true) }()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range e.List("", false) {
		if seen[r.ID] {
			t.Errorf("duplicate ID %s", r.ID)
		}
		seen[r.ID] = true
	}
}
