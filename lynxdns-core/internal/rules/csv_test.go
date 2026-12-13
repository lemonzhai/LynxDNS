package rules

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRuleCSVRoundTrip(t *testing.T) {
	zero := uint32(0)
	source := NewEngine()
	if _, err := source.ImportRules([]BundleRule{
		{Type: TypeBlock, Domain: `regexp:^ad,"en"\.test$`, Enabled: boolPtr(false)},
		{Type: TypeAllow, Domain: ".例子.test"},
		{Type: TypeDomestic, Domain: "local.test"},
		{Type: TypeRemote, Domain: "remote.test"},
		{Type: TypeRedirect, Domain: "rewrite.test", Target: "2001:db8::7", TTL: &zero},
		{Type: TypeRedirect, Domain: "inherited.test", Target: "192.0.2.53"},
	}); err != nil {
		t.Fatal(err)
	}
	want := source.ExportRules()
	for _, test := range []struct {
		name, header string
		chinese      bool
	}{
		{"English", "domain,type,target,enabled,ttl", false},
		{"Chinese", "域名模式,动作,目标,启用,TTL（秒）", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			csv, err := EncodeCSV(want.Rules, test.chinese)
			if err != nil || !strings.HasPrefix(csv, "\uFEFF"+test.header+"\r\n") {
				t.Fatalf("CSV header: %q, %v", csv, err)
			}
			entries, err := DecodeCSV(csv)
			if err != nil {
				t.Fatal(err)
			}
			destination := NewEngine()
			if result, err := destination.ImportRules(entries); err != nil || result.Added != len(want.Rules) || !reflect.DeepEqual(destination.ExportRules(), want) {
				t.Fatalf("CSV import changed rules or order: %+v, %v", result, err)
			}
		})
	}
}

func TestDecodeCSVEditedColumnsAndLineErrors(t *testing.T) {
	entries, err := DecodeCSV("启用,动作,域名模式\n,放行,.example.test\n,,\nfalse,remote,off.test\n")
	if err != nil || len(entries) != 2 || entries[0].Type != TypeAllow || entries[0].Enabled != nil ||
		entries[0].TTL != nil || entries[1].Domain != "off.test" || entries[1].Enabled == nil || *entries[1].Enabled {
		t.Fatalf("edited CSV: %+v, %v", entries, err)
	}
	for _, test := range []struct {
		file string
		line int
	}{
		{"domain,ttl\na.test,0\n", 1},
		{"domain,type,type\na.test,block,block\n", 1},
		{"domain,type,enabled\na.test,block,yes\n", 2},
		{"domain,type,ttl\na.test,block,0\n\nb.test,redirect,1.5\n", 4},
		{"domain,type\na.test,block,unexpected\n", 2},
	} {
		var issue *ImportRuleError
		if _, err := DecodeCSV(test.file); !errors.As(err, &issue) || issue.Line != test.line {
			t.Errorf("bad CSV line not reported for %q: %v", test.file, err)
		}
	}
}

func TestCSVFormulaLikeDomainStaysText(t *testing.T) {
	const domain = "=sample"
	csv, err := EncodeCSV([]BundleRule{{Domain: domain, Type: TypeBlock}}, false)
	if err != nil || !strings.Contains(csv, "'"+domain+",block,") {
		t.Fatalf("formula-like cell was not quoted as text: %q, %v", csv, err)
	}
	entries, err := DecodeCSV(csv)
	if err != nil || len(entries) != 1 || entries[0].Domain != domain {
		t.Fatalf("escaped domain did not round-trip: %+v, %v", entries, err)
	}
}
