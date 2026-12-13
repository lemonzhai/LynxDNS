package filters

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestSubscriptionDecisionBaseline(t *testing.T) {
	parse := func(text string) *RuleSet {
		t.Helper()
		set, err := ParseList(text)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	store := &Store{}
	store.live.Store(&liveLists{lists: []liveSubscription{
		{name: "first", kind: Block, rules: parse(`||blocked.example.test^$important
||permit.example.test^$important
||canceled.example.test^
192.0.2.1 records.example.test
192.0.2.2 records.example.test
||192.0.2.99^$dnstype=HTTPS
||twice.example.test^`)},
		{name: "second", kind: Block, rules: parse("||twice.example.test^")},
		{name: "allow", kind: Allow, rules: parse("||permit.example.test^")},
	}})
	builtin := parse("||canceled.example.test^$badfilter")
	draft, issue := CompileCustomRules("||rewrite.example.test^$dnsrewrite=REFUSED;;\n||alias.example.test^$dnsrewrite=target.example.test")
	if issue != nil {
		t.Fatal(issue)
	}
	view := store.Evaluation(builtin, draft, Client{})
	for _, tc := range []struct {
		name    string
		qtype   uint16
		answer  bool
		want    Decision
		records []string
	}{
		{name: "blocked.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionBlock, Source: "subscription", SourceName: "first", Rule: "||blocked.example.test^$important", Important: true,
		}},
		{name: "permit.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionAllow, Source: "subscription", SourceName: "allow", Rule: "||permit.example.test^",
		}},
		{name: "canceled.example.test", qtype: dns.TypeA, want: Decision{Action: ActionNone}},
		{name: "records.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionRewrite, Source: "subscription", SourceName: "first", Rule: "192.0.2.1 records.example.test", Address: "192.0.2.1",
		}, records: []string{".\t0\tIN\tA\t192.0.2.1", ".\t0\tIN\tA\t192.0.2.2"}},
		{name: "192.0.2.99", qtype: dns.TypeHTTPS, answer: true, want: Decision{
			Action: ActionBlock, Source: "subscription", SourceName: "first", Rule: "||192.0.2.99^$dnstype=HTTPS",
		}},
		{name: "192.0.2.99", qtype: dns.TypeA, answer: true, want: Decision{Action: ActionNone}},
		{name: "sub.twice.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionBlock, Source: "subscription", SourceName: "first", Rule: "||twice.example.test^",
		}},
		{name: "rewrite.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionRewrite, Source: "custom", Line: 1, RCode: dns.RcodeRefused, Rule: "||rewrite.example.test^$dnsrewrite=REFUSED;;",
		}},
		{name: "alias.example.test", qtype: dns.TypeA, want: Decision{
			Action: ActionRewrite, Source: "custom", Line: 2, CanonicalName: "target.example.test.", Rule: "||alias.example.test^$dnsrewrite=target.example.test",
		}},
	} {
		match := view.Decide
		if tc.answer {
			match = view.Response
		}
		got := match(tc.name, tc.qtype)
		records := make([]string, 0, len(got.Records))
		for _, rr := range got.Records {
			records = append(records, rr.String())
		}
		got.Records = nil
		if !reflect.DeepEqual(got, tc.want) || !slices.Equal(records, tc.records) {
			t.Errorf("%s %s: got %+v %q, want %+v %q", tc.name, dns.TypeToString[tc.qtype], got, records, tc.want, tc.records)
		}
	}
}

// Matches the synthetic domain fixture used for the original engine comparison.
func benchmarkDomain(i int) string {
	return fmt.Sprintf("d%08x.g%03x.bench.test", uint32(i)*2654435761, i%1024)
}

func BenchmarkSubscriptionMatcher(b *testing.B) {
	for _, shape := range []struct{ rules, sources int }{{100_000, 1}, {500_000, 1}, {500_000, 5}} {
		b.Run(fmt.Sprintf("rules=%d/sources=%d", shape.rules, shape.sources), func(b *testing.B) {
			const seed, stride, samples = 37, 7919, 1 << 14
			names := make([]string, samples)
			for i := range names {
				index := (i*stride + seed) % shape.rules
				switch i % 4 {
				case 0:
					names[i] = benchmarkDomain(index)
				case 2:
					names[i] = "sub." + benchmarkDomain(index)
				default:
					names[i] = benchmarkDomain(shape.rules + index)
				}
			}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			live := &liveLists{}
			digest := sha256.New()
			var compileTime time.Duration
			for i := range shape.sources {
				var fixture strings.Builder
				for n := shape.rules * i / shape.sources; n < shape.rules*(i+1)/shape.sources; n++ {
					fixture.WriteString("||")
					fixture.WriteString(benchmarkDomain(n))
					fixture.WriteString("^\n")
				}
				text := fixture.String()
				digest.Write([]byte(text))
				start := time.Now()
				rules, err := ParseList(text)
				compileTime += time.Since(start)
				if err != nil {
					b.Fatal(err)
				}
				if rules.Count() != shape.rules/shape.sources {
					b.Fatalf("unexpected compiled rule count: %d", rules.Count())
				}
				live.lists = append(live.lists, liveSubscription{name: fmt.Sprintf("source-%d", i), kind: Block, rules: rules})
			}
			store := &Store{}
			store.live.Store(live)
			runtime.GC()
			runtime.ReadMemStats(&after)
			b.Logf("fixture seed=%d stride=%d sha256=%x", seed, stride, digest.Sum(nil))
			for i, name := range names {
				if blocked := store.Decide(name, dns.TypeA, nil).Action == ActionBlock; blocked != (i%2 == 0) {
					b.Fatalf("unexpected match status for %q: %t", name, blocked)
				}
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				store.Decide(names[i], dns.TypeA, nil)
				i = (i + 1) % len(names)
			}
			b.ReportMetric(compileTime.Seconds()*1000, "compile-ms")
			b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/(1<<20), "heap-MiB")
		})
	}
}
