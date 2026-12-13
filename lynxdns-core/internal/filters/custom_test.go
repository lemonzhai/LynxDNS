package filters

import (
	"errors"
	"testing"

	"github.com/miekg/dns"
)

func TestCustomSyntaxAndPriority(t *testing.T) {
	const text = `! comment
||ads.example.org^
@@||safe.ads.example.org^
||force.ads.example.org^$important
@@||force.ads.example.org^
@@||vip.force.ads.example.org^$important
192.0.2.9 device.example.org
2001:db8::9 device.example.org
/^track[0-9]+\./
|masked.*.example.net|
exact.example.net
192.0.2.9 device.ads.example.org
2001:db8::9 device.ads.example.org
`
	rules, issue := CompileCustomRules(text)
	if issue != nil {
		t.Fatal(issue)
	}
	for _, tc := range []struct {
		name   string
		typ    uint16
		action FilterAction
		line   int
		ip     string
	}{
		{"ads.example.org", dns.TypeA, ActionBlock, 2, ""},
		{"cdn.ads.example.org", dns.TypeCNAME, ActionBlock, 2, ""},
		{"notads.example.org", dns.TypeA, ActionNone, 0, ""},
		{"safe.ads.example.org", dns.TypeA, ActionAllow, 3, ""},
		{"force.ads.example.org", dns.TypeA, ActionBlock, 4, ""},
		{"vip.force.ads.example.org", dns.TypeA, ActionAllow, 6, ""},
		{"device.example.org", dns.TypeA, ActionRewrite, 7, "192.0.2.9"},
		{"device.example.org", dns.TypeAAAA, ActionRewrite, 8, "2001:db8::9"},
		{"device.ads.example.org", dns.TypeA, ActionBlock, 2, ""},
		{"device.ads.example.org", dns.TypeAAAA, ActionBlock, 2, ""},
		{"sub.device.ads.example.org", dns.TypeA, ActionBlock, 2, ""},
		{"track42.example.net", dns.TypeA, ActionBlock, 9, ""},
		{"masked.test.example.net", dns.TypeA, ActionBlock, 10, ""},
		{"exact.example.net", dns.TypeAAAA, ActionBlock, 11, ""},
		{"sub.exact.example.net", dns.TypeA, ActionNone, 0, ""},
	} {
		t.Run(tc.name+dns.TypeToString[tc.typ], func(t *testing.T) {
			d := (*Store)(nil).Decide(tc.name, tc.typ, rules)
			if d.Action != tc.action || d.Line != tc.line || d.Address != tc.ip {
				t.Fatalf("unexpected decision: %+v", d)
			}
		})
	}
}

func TestCustomDraftDoesNotChangeLiveRulesAndValidationIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const saved = "# keep this comment\r\n||switch.example.org^\r\n"
	if err := s.SaveCustom(saved); err != nil {
		t.Fatal(err)
	}
	var validation *RuleError
	if err := s.SaveCustom("@@||switch.example.org^\n||example.org^$script"); !errors.As(err, &validation) || validation.Line != 2 || validation.Reason != "unsupported_modifier" {
		t.Fatalf("expected a line-specific unsupported modifier: %v", err)
	}
	draft, issue := CompileCustomRules("@@||switch.example.org^$important")
	if issue != nil {
		t.Fatal(issue)
	}
	if preview := s.Decide("Switch.Example.Org.", dns.TypeA, draft); preview.Action != ActionAllow || !preview.Important {
		t.Fatalf("unexpected draft result: %+v", preview)
	}
	if live := s.Decide("switch.example.org", dns.TypeA, nil); live.Action != ActionBlock {
		t.Fatalf("preview or invalid save changed active rules: %+v", live)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := s.Custom(); cfg.Text != saved || cfg.Count != 1 || cfg.Issue != nil {
		t.Fatalf("saved rule text did not round-trip: %+v", cfg)
	}
	if live := s.Decide("switch.example.org", dns.TypeA, nil); live.Action != ActionBlock || live.Line != 2 {
		t.Fatalf("restart lost rules: %+v", live)
	}
}
