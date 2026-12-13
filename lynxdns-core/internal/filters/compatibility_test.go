package filters

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestTerminalRewritesRespectSourceOrder(t *testing.T) {
	for _, test := range []struct {
		first, second string
		action        FilterAction
		rcode         int
		alias         string
	}{
		{"alias.example", "REFUSED,important", ActionRewrite, 0, "alias.example."},
		{"REFUSED", "alias.example", ActionRewrite, dns.RcodeRefused, ""},
		{"192.0.2.1", "alias.example", ActionRewrite, 0, "alias.example."},
		{"self.example", "alias.example", ActionBlock, 0, ""},
		{"192.0.2.1", "self.example", ActionBlock, 0, ""},
	} {
		const prefix = "||self.example^$dnsrewrite="
		rules, issue := CompileCustomRules(prefix + test.first + "\n" + prefix + test.second + "\n||self.example^")
		if issue != nil {
			t.Fatal(issue)
		}
		got := (*Store)(nil).Decide("self.example", dns.TypeA, rules)
		if got.Action != test.action || got.RCode != test.rcode || got.CanonicalName != test.alias || len(got.Records) != 0 {
			t.Errorf("%s then %s: %+v", test.first, test.second, got)
		}
	}
}

func TestRewriteTargetValidation(t *testing.T) {
	for _, good := range []string{
		"EX123", "NODE-ONE", "NOERROR;PTR;target.example.", "NOERROR;SRV;0 0 0 .",
		"NOERROR;HTTPS;1 . alpn=h3", "NOERROR;SVCB;1 server.example", "NOERROR;MX;10 mx.example",
	} {
		if _, issue := CompileCustomRules("||host.example^$dnsrewrite=" + good); issue != nil {
			t.Errorf("%s was rejected: %v", good, issue)
		}
	}
	for _, bad := range []string{
		"BADCODE", "host_name.local", "NOERROR;CNAME;192", "NOERROR;CNAME;-invalid.example",
		"NOERROR;CNAME;host-.example", "NOERROR;MX;10 mail_host.example", "NOERROR;SRV;0 0 0 bad.example.",
		"NOERROR;SVCB;1 _service.example", "NOERROR;PTR;bad..example",
	} {
		if _, issue := CompileCustomRules("||host.example^$dnsrewrite=" + bad); issue == nil || issue.Reason != "invalid_rewrite" {
			t.Errorf("%s: want invalid_rewrite, got %v", bad, issue)
		}
	}
}

func TestAdblockDotAndClientFamily(t *testing.T) {
	rules, issue := CompileCustomRules(`track.example.
||suffix.example^
@@||suffix.example.^
||mapped.example^$client=~::ffff:192.0.2.1
||raw.example^$client=::ffff:192.0.2.0/120
||local.example^$client=192.0.2.0/24
||full.example^$dnsrewrite=NOERROR;CNAME;target.example`)
	if issue != nil {
		t.Fatal(issue)
	}
	view := (*Store)(nil).Evaluation(nil, rules, Client{IP: netip.MustParseAddr("192.0.2.1")})
	for name, want := range map[string]FilterAction{
		"track.example": ActionNone, "sub.track.example.org": ActionBlock,
		"suffix.example": ActionBlock, "sub.suffix.example": ActionBlock,
		"mapped.example": ActionBlock, "raw.example": ActionNone, "local.example": ActionBlock,
		"full.example": ActionRewrite,
	} {
		if got := view.Decide(name, dns.TypeA); got.Action != want {
			t.Errorf("%s: %+v, want %s", name, got, want)
		}
	}
	if got, ok := ClientPrefix("::ffff:192.0.2.1/120"); !ok || got.String() != "192.0.2.0/24" {
		t.Fatalf("client profile mapping changed: %v", got)
	}
}

func TestLegacyAliasesAndDiagnostics(t *testing.T) {
	const previous = "||retained.example^\n192.0.2.77 mapped.example. good.example\n" +
		"||bad.example^$denyallow=sub.bad.example.\n||old.example^$dnsrewrite=target.example.\n" +
		"||other.example^$dnsrewrite=NOERROR;CNAME;target.example.\n"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "custom-rules.txt"), []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := store.Custom(); cfg.Count != 2 || cfg.Skipped != 4 || cfg.FirstIssue == nil ||
		cfg.FirstIssue.Line != 2 || cfg.FirstIssue.Reason != "trailing_dot" || cfg.Text != previous {
		t.Fatalf("saved rules: %+v", cfg)
	}
	if _, issue := CompileCustomRules(previous); issue == nil || issue.Line != 2 || issue.Reason != "trailing_dot" {
		t.Fatalf("new drafts should reject a malformed alias: %v", issue)
	}
	if store.Decide("retained.example", dns.TypeA, nil).Action != ActionBlock ||
		store.Decide("good.example", dns.TypeA, nil).Address != "192.0.2.77" {
		t.Fatal("reopening a profile lost unrelated rules")
	}
	set, err := ParseList("192.0.2.40 good.example ~invalid\nzero.example\n192.0.2.40 zero.example")
	if err != nil {
		t.Fatal(err)
	}
	view := (*Store)(nil).Evaluation(set, nil, Client{})
	if got := view.Decide("good.example", dns.TypeA); got.Address != "192.0.2.40" || set.skipped != 1 {
		t.Fatalf("lost a valid Hosts alias: %+v", got)
	}
	if got := view.Decide("zero.example", dns.TypeA); len(got.Records) != 2 ||
		got.Records[0].(*dns.A).A.String() != "0.0.0.0" || got.Records[1].(*dns.A).A.String() != "192.0.2.40" {
		t.Fatalf("unexpected bare and explicit Hosts answer: %+v", got)
	}
}

func TestImportantRewriteExceptionsAcrossSources(t *testing.T) {
	strong, err := ParseList("||choice.example^$dnsrewrite=192.0.2.8,important\n||choice.example^$dnsrewrite=192.0.2.9")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ exception, want string }{
		{"dnsrewrite", "192.0.2.8"},
		{"dnsrewrite=192.0.2.8", "192.0.2.8,192.0.2.9"},
		{"dnsrewrite=NOERROR;;", "192.0.2.8"},
		{"dnsrewrite=192.0.2.8,important", "192.0.2.9"},
		{"important,dnsrewrite", ""},
	} {
		t.Run(tc.exception, func(t *testing.T) {
			draft, issue := CompileCustomRules("@@||choice.example^$" + tc.exception)
			if issue != nil {
				t.Fatal(issue)
			}
			got := (*Store)(nil).Evaluation(strong, draft, Client{}).Decide("choice.example", dns.TypeA)
			if tc.want == "" {
				if got.Action != ActionNone {
					t.Fatalf("important exception left a rewrite: %+v", got)
				}
				return
			}
			var addresses []string
			for _, rr := range got.Records {
				addresses = append(addresses, rr.(*dns.A).A.String())
			}
			if got.Action != ActionRewrite || strings.Join(addresses, ",") != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, got)
			}
		})
	}
}

func TestRegexpShortcutsAreRequiredForEveryAlternative(t *testing.T) {
	var text strings.Builder
	for i := range maxSubscriptionSlowPatterns + 100 {
		fmt.Fprintf(&text, "/^tracker%d[0-9]+[.]example$/\n", i)
	}
	text.WriteString("/^(alpha|bravo)[.]test$/\n/^(optional)?node[.]test$/\n/^(prefix)+[0-9]+[.]test$/\n")
	rules, err := parseListReader(strings.NewReader(text.String()), listBuildOptions{limitPatterns: true, ruleLimit: maxRules, compact: true})
	if err != nil {
		t.Fatal(err)
	}
	view := (*Store)(nil).Evaluation(rules, nil, Client{})
	for _, name := range []string{"tracker6008.example", "ALPHA.test", "bravo.test", "node.test", "optionalnode.test", "prefix123.test"} {
		if got := view.Decide(name, dns.TypeA); got.Action != ActionBlock {
			t.Fatalf("mandatory-literal lookup missed %s: %+v", name, got)
		}
	}
	if view.Decide("xtracker6008.example", dns.TypeA).Action != ActionNone {
		t.Fatal("a shortcut hit skipped the full regexp check")
	}
}

func TestMixedListFiltering(t *testing.T) {
	text := `printer
hosts.test##.banner
@@||ad.shield.test^
||shield.test^
||legacy.test/*
http://old.test^
https://unmatched.test^
tail.test|
||open.test
||ad*.wild.test^
/^re[0-9]+[.]test$/$dnstype=A
||negative.test^$~script
||browser.test^$script
198.51.100.93
2001:db8:1::93`
	set, err := ParseList(text)
	if err != nil {
		t.Fatal(err)
	}
	view := (*Store)(nil).Evaluation(set, nil, Client{})
	for _, tc := range []struct {
		name string
		typ  uint16
		want FilterAction
	}{
		{"printer", dns.TypeA, ActionBlock},
		{"sub.printer", dns.TypeA, ActionNone},
		{"hosts.test", dns.TypeA, ActionNone},
		{"ad.shield.test", dns.TypeA, ActionAllow},
		{"sub.legacy.test", dns.TypeA, ActionBlock},
		{"old.test", dns.TypeA, ActionBlock},
		{"unmatched.test", dns.TypeA, ActionNone},
		{"xtail.test", dns.TypeA, ActionBlock},
		{"open.test-more.example", dns.TypeA, ActionBlock},
		{"ad32.wild.test", dns.TypeA, ActionBlock},
		{"re32.test", dns.TypeA, ActionBlock},
		{"re32.test", dns.TypeAAAA, ActionNone},
		{"negative.test", dns.TypeA, ActionBlock},
		{"browser.test", dns.TypeA, ActionNone},
	} {
		if got := view.Decide(tc.name, tc.typ); got.Action != tc.want {
			t.Errorf("%s %d = %+v, want %s", tc.name, tc.typ, got, tc.want)
		}
	}
	for _, tc := range []struct {
		addr string
		typ  uint16
	}{{"198.51.100.93", dns.TypeA}, {"2001:db8:1::93", dns.TypeAAAA}} {
		if got := view.Response(tc.addr, tc.typ); got.Action != ActionBlock {
			t.Errorf("bare address %s = %+v", tc.addr, got)
		}
	}
}

func TestClientContextAndRulePriority(t *testing.T) {
	block := `||scoped.test^$dnstype=~AAAA,denyallow=keep.scoped.test,client=192.0.2.0/24|~192.0.2.8|'Desk\, PC\|Upstairs',ctag=device_pc|~os_android
||priority.test^$important
||cancel.test^
||split-type.test^$dnstype=A
||split-type.test^$dnstype=AAAA
||tracker.test^$dnstype=CNAME`
	set, err := ParseList(block)
	if err != nil {
		t.Fatal(err)
	}
	white, err := ParseList("||priority.test^")
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := ParseList("||cancel.test^$badfilter\n||split-type.test^$badfilter,dnstype=AAAA")
	if err != nil {
		t.Fatal(err)
	}
	draft, issue := CompileCustomRules("||priority.test^$important\n||192.0.2.80^$dnstype=HTTPS")
	if issue != nil {
		t.Fatal(issue)
	}
	store := &Store{}
	store.live.Store(&liveLists{lists: []liveSubscription{
		{name: "block", kind: Block, rules: set},
		{name: "allow", kind: Allow, rules: white},
	}})
	client := Client{IP: netip.MustParseAddr("192.0.2.10"), Tags: []string{"device_pc"}}
	for _, tc := range []struct {
		name   string
		typ    uint16
		client Client
		want   FilterAction
	}{
		{"scoped.test", dns.TypeA, client, ActionBlock},
		{"scoped.test", dns.TypeAAAA, client, ActionNone},
		{"deep.keep.scoped.test", dns.TypeA, client, ActionNone},
		{"scoped.test", dns.TypeA, Client{IP: netip.MustParseAddr("192.0.2.8"), Tags: client.Tags}, ActionNone},
		{"scoped.test", dns.TypeA, Client{IP: client.IP, Tags: []string{"device_pc", "os_android"}}, ActionNone},
		{"scoped.test", dns.TypeA, Client{Name: "Desk, PC|Upstairs", Tags: client.Tags}, ActionBlock},
		{"priority.test", dns.TypeA, Client{}, ActionAllow},
		{"cancel.test", dns.TypeA, Client{}, ActionNone},
		{"split-type.test", dns.TypeAAAA, Client{}, ActionNone},
		{"split-type.test", dns.TypeA, Client{}, ActionBlock},
	} {
		if got := store.Evaluation(builtin, draft, tc.client).Decide(tc.name, tc.typ); got.Action != tc.want {
			t.Errorf("%s %d for %+v = %+v, want %s", tc.name, tc.typ, tc.client, got, tc.want)
		}
	}
	view := store.Evaluation(builtin, draft, client)
	if view.Decide("tracker.test", dns.TypeA).Action != ActionNone || view.Response("tracker.test", dns.TypeCNAME).Action != ActionBlock {
		t.Fatal("CNAME filter did not use the answer record type")
	}
	if view.Response("192.0.2.80", dns.TypeA).Action != ActionNone || view.Response("192.0.2.80", dns.TypeHTTPS).Action != ActionBlock {
		t.Fatal("custom HTTPS address rule did not use the answer record type")
	}
}

func TestHostsAndDNSRewrites(t *testing.T) {
	text := `192.0.2.2 mapped.test printer
192.0.2.3 mapped.test
2001:db8::2 mapped.test
||txt.test^$dnsrewrite=NOERROR;TXT;contains ## and \, characters
||alias.test^$dnsrewrite=target.test
||denied.test^$dnsrewrite=REFUSED;;
||record.test^$dnsrewrite=192.0.2.90
||record.test^$dnsrewrite=192.0.2.91
@@||record.test^$dnsrewrite=192.0.2.90
||untouched.test^$dnsrewrite=192.0.2.90
@@||untouched.test^$dnsrewrite`
	rules, issue := CompileCustomRules(text)
	if issue != nil {
		t.Fatal(issue)
	}
	view := (*Store)(nil).Evaluation(nil, rules, Client{})
	got := view.Decide("mapped.test", dns.TypeA)
	if got.Action != ActionRewrite || len(got.Records) != 2 || got.Records[0].(*dns.A).A.String() != "192.0.2.2" ||
		got.Records[1].(*dns.A).A.String() != "192.0.2.3" {
		t.Fatalf("wrong host records: %+v", got)
	}
	got = view.Decide("printer", dns.TypeAAAA)
	if got.Action != ActionBlock || len(got.Records) != 1 || got.Records[0].(*dns.AAAA).AAAA.String() != "::" {
		t.Fatalf("wrong host result for other family: %+v", got)
	}
	got = view.Decide("txt.test", dns.TypeTXT)
	if got.Action != ActionRewrite || len(got.Records) != 1 ||
		got.Records[0].(*dns.TXT).Txt[0] != "contains ## and , characters" {
		t.Fatalf("wrong TXT rewrite: %+v", got)
	}
	if got := view.Decide("denied.test", dns.TypeA); got.Action != ActionRewrite || got.RCode != dns.RcodeRefused {
		t.Fatalf("wrong RCODE rewrite: %+v", got)
	}
	if got := view.Decide("alias.test", dns.TypeA); got.CanonicalName != "target.test." {
		t.Fatalf("wrong CNAME rewrite: %+v", got)
	}
	if got := view.Decide("record.test", dns.TypeA); got.Address != "192.0.2.91" || len(got.Records) != 1 {
		t.Fatalf("specific rewrite exception failed: %+v", got)
	}
	if got := view.Decide("untouched.test", dns.TypeA); got.Action != ActionNone {
		t.Fatalf("global rewrite exception failed: %+v", got)
	}
}
