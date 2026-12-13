package filters

import (
	"reflect"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestSharedPlainIndexPreservesCandidateOrderAndAttribution(t *testing.T) {
	sources := []struct {
		kind Kind
		text string
	}{
		{Block, "||parent.test^\n||sub.parent.test^\n||sub.parent.test^\n||drop.test^\n||例子.test^\n||192.0.2.9^\n"},
		{Allow, "||allow.parent.test^\n||drop-allow.test^\n"},
		{Block, "||parent.test^\n@@||exception.parent.test^\n||drop.test^$badfilter\n||allow.parent.test^$important\n||literal.test^$dnsrewrite=192.0.2.8\n"},
		{Allow, "||drop-allow.test^$badfilter\n"},
		{Block, "192.0.2.7 hosts.parent.test\n||drop-allow.test^\n||blocked-alias.test^\n"},
	}
	legacy, compact := new(liveLists), new(liveLists)
	for i, source := range sources {
		before, err := ParseList(source.text)
		if err != nil {
			t.Fatal(err)
		}
		after, err := parseListReader(strings.NewReader(source.text), listBuildOptions{ruleLimit: maxRules, compact: true})
		if err != nil || before.Count() != after.Count() {
			t.Fatalf("source %d count differs: %d, %d, %v", i, before.Count(), after.Count(), err)
		}
		legacy.lists = append(legacy.lists, liveSubscription{name: source.text[:8], kind: source.kind, rules: before})
		compact.lists = append(compact.lists, liveSubscription{name: source.text[:8], kind: source.kind, rules: after})
	}
	compact.buildPlain(nil)
	if compact.plainKeys == 0 || compact.plainKeys >= 13 {
		t.Fatalf("plain keys were not consolidated: %d", compact.plainKeys)
	}
	for _, name := range []string{"parent.test", "x.sub.parent.test", "allow.parent.test", "exception.parent.test",
		"drop.test", "drop-allow.test", "xn--fsqu00a.test", "192.0.2.9", "hosts.parent.test", "literal.test", "missing.test"} {
		for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeHTTPS} {
			for _, response := range []bool{false, true} {
				want := (Evaluation{live: legacy}).decide(name, qtype, response)
				got := (Evaluation{live: compact}).decide(name, qtype, response)
				if !reflect.DeepEqual(want, got) {
					t.Fatalf("%s/%d response=%t got %+v, want %+v", name, qtype, response, got, want)
				}
			}
		}
	}
}

func TestPlainIndexSharesUnchangedBucketAndPreservesOldView(t *testing.T) {
	stable, removed, fresh := "stable.test", "old.test", "fresh.test"
	for plainBucketFor(removed) == plainBucketFor(stable) {
		removed = "a" + removed
	}
	for plainBucketFor(fresh) == plainBucketFor(stable) {
		fresh = "a" + fresh
	}
	build := func(second string, previous *liveLists) *liveLists {
		index, err := parseListReader(strings.NewReader("||"+stable+"^\n||"+second+"^\n"), listBuildOptions{ruleLimit: maxRules, compact: true})
		if err != nil {
			t.Fatal(err)
		}
		if previous != nil {
			index.reusePlainFrom(previous.lists[0].rules)
		}
		live := &liveLists{lists: []liveSubscription{{name: "test", kind: Block, rules: index}}}
		live.buildPlain(previous)
		return live
	}
	prior := build(removed, nil)
	next := build(fresh, prior)
	bucket := plainBucketFor(stable)
	if prior.plain[bucket] != next.plain[bucket] || prior.lists[0].rules.plain.buckets[bucket] != next.lists[0].rules.plain.buckets[bucket] {
		t.Fatal("unchanged rule bucket was rebuilt")
	}
	if (Evaluation{live: prior}).Decide(removed, dns.TypeA).Action != ActionBlock ||
		(Evaluation{live: next}).Decide(removed, dns.TypeA).Action != ActionNone ||
		(Evaluation{live: next}).Decide(fresh, dns.TypeA).Action != ActionBlock {
		t.Fatal("old and new snapshot decisions crossed generations")
	}
}
