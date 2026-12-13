package rules

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRuleTransferPreservesOrderAndOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	engine := NewEngine()
	if err := engine.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	first, err := engine.Add(TypeRedirect, "keep.test", "192.0.2.1", true)
	if err != nil {
		t.Fatal(err)
	}
	zero := uint32(0)
	result, err := engine.ImportRules([]BundleRule{
		{Type: TypeRedirect, Domain: "KEEP.TEST.", Target: "192.0.2.99"},
		{Type: TypeBlock, Domain: "regexp:", Enabled: boolPtr(false)},
		{Type: TypeRedirect, Domain: "new.test", Target: "2001:db8::25", TTL: &zero},
		{Type: TypeBlock, Domain: ".example.test", Enabled: boolPtr(false)},
		{Type: TypeAllow, Domain: "example.test"},
		{Type: TypeAllow, Domain: "EXAMPLE.TEST."},
	})
	if err != nil || result != (ImportResult{Added: 4, Skipped: 2}) {
		t.Fatalf("import: %+v, %v", result, err)
	}
	if got := engine.List("", false)[0]; got.ID != first.ID || got.Target != first.Target {
		t.Fatalf("duplicate changed existing rule: %+v", got)
	}
	zero = 10
	if match := engine.Match("new.test"); !match.Matched || match.TTL == nil || *match.TTL != 0 {
		t.Fatalf("explicit TTL was lost: %+v", match)
	}
	if engine.Match("unrelated.test").Matched || engine.Match("child.example.test").Matched {
		t.Fatal("disabled imported rule affected resolution")
	}
	bundle := engine.ExportRules()
	names := []string{"keep.test", "regexp:", "new.test", ".example.test", "example.test"}
	for i, name := range names {
		if bundle.Rules[i].Domain != name {
			t.Fatalf("rule %d changed priority: %+v", i+1, bundle.Rules)
		}
	}
	reopened := NewEngine()
	if err := reopened.OpenStore(path); err != nil || !reflect.DeepEqual(reopened.ExportRules(), bundle) {
		t.Fatalf("import did not survive reopening: %v", err)
	}
	destination := NewEngine()
	if result, err := destination.ImportRules(bundle.Rules); err != nil || result.Added != len(names) || !reflect.DeepEqual(bundle, destination.ExportRules()) {
		t.Fatalf("export could not be imported without changes: %+v %v", result, err)
	}
}

func TestRuleImportRollsBackInvalidInputAndFailedSave(t *testing.T) {
	engine := NewEngine()
	if _, err := engine.Add(TypeBlock, "existing.test", "", true); err != nil {
		t.Fatal(err)
	}
	before := engine.ExportRules()
	first := BundleRule{Type: TypeBlock, Domain: "ready.test"}
	_, err := engine.ImportRules([]BundleRule{first, {Type: TypeBlock, Domain: "keyword:"}})
	var issue *ImportRuleError
	if !errors.As(err, &issue) || issue.Index != 2 || !reflect.DeepEqual(before, engine.ExportRules()) {
		t.Fatalf("invalid import changed rules or lost the rule number: %v", err)
	}
	engine.filePath = filepath.Join(t.TempDir(), "missing", "rules.json")
	if _, err := engine.ImportRules([]BundleRule{first}); err == nil || !reflect.DeepEqual(before, engine.ExportRules()) || engine.nextID != 2 {
		t.Fatalf("failed persistence changed rules or sequence: %v", err)
	}
}
