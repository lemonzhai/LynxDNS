package filters

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestParserUpgradeRebuildsVerifiedTextAndReportsSkippedRules(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", SourceInput{Name: "upgrade", URL: "https://lists.example/block", Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	text := "! header\n||prior.example^\n/^(new|" + strings.Repeat("longchoice|", 52) + "last)[.]example$/\n||web.example^$script\nsite.example##.banner\n"
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	meta := cacheMetadata{Version: cacheVersion, URL: source.URL, Kind: Block, Count: 1, SHA256: sum, UpdatedAt: time.Now()}
	if _, err := store.writeCache(source.ID, cachedRules{cacheMetadata: meta, Text: []byte(text)}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	row := reopened.List()[0]
	if !row.Active || row.Updating || row.Count != 2 || row.Skipped != 2 || row.FirstIssue == nil ||
		row.FirstIssue.Line != 4 || row.FirstIssue.Reason != "unsupported_modifier" {
		t.Fatalf("verified upgrade: %+v", row)
	}
	for _, name := range []string{"prior.example", "new.example", "last.example"} {
		if got := reopened.Decide(name, dns.TypeA, nil); got.Action != ActionBlock {
			t.Fatalf("lost %s while reinterpreting old cache: %+v", name, got)
		}
	}
	if _, err := store.writeCache(source.ID, cachedRules{cacheMetadata: meta, Text: []byte("||wrong.example^\n")}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.readCache(source); err == nil {
		t.Fatal("accepted a changed payload with the original digest")
	}
	if _, err := store.readLegacyCache(source); err == nil {
		t.Fatal("compatibility reader accepted a changed V2 payload")
	}
}

func TestStreamedRulesMatchExistingDecisions(t *testing.T) {
	fixture := "\ufeff||ads.example^\r\n" + strings.Repeat("x", 2*bufio.MaxScanTokenSize) +
		"\n@@||allowed.ads.example^\n192.0.2.37 rewrite.example\n"
	old, err := ParseList(fixture)
	if err != nil {
		t.Fatal(err)
	}
	streamed, err := ParseListReader(strings.NewReader(fixture))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ads.example", "sub.ads.example", "allowed.ads.example", "rewrite.example", "miss.example"} {
		want := (&Store{}).Evaluation(old, nil, Client{}).Decide(name, dns.TypeA)
		got := (&Store{}).Evaluation(streamed, nil, Client{}).Decide(name, dns.TypeA)
		if got.Action != want.Action || got.Rule != want.Rule || got.Address != want.Address {
			t.Fatalf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

func TestRestartOnlyRestoresPublishedCache(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", SourceInput{Name: "cache fixture", URL: "https://lists.example/rules.txt", Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	meta := cacheMetadata{Version: cacheVersion, URL: source.URL, Kind: source.Kind, UpdatedAt: time.Now(), Count: 1}
	stage := func(domain string) func() {
		t.Helper()
		staged, err := store.stageCache(source.ID, meta, strings.NewReader("||"+domain+"^\n"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(staged.Discard)
		return func() {
			committed, err := staged.Publish()
			if err != nil || !committed {
				t.Fatalf("publish %s: %t, %v", domain, committed, err)
			}
		}
	}
	assertRestored := func(block, allow string) {
		t.Helper()
		reopened, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if reopened.Decide(block, dns.TypeA, nil).Action != ActionBlock || reopened.Decide(allow, dns.TypeA, nil).Action == ActionBlock {
			t.Fatalf("restart did not restore the published rules for %s", block)
		}
	}
	stage("current.example")()
	commit := stage("new.example")
	assertRestored("current.example", "new.example")
	commit()
	assertRestored("new.example", "current.example")
}
