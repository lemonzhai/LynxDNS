package resolver

import (
	"reflect"
	"testing"
	"time"
)

func TestQuerySummaryCountsAndRanksRecentRecords(t *testing.T) {
	now := time.Now()
	r := &Resolver{}
	for _, row := range []QueryLog{
		{Timestamp: now.Add(-time.Hour), Domain: "old.test", Action: ActionAdBlock},
		{Timestamp: now, Domain: "Example.TEST.", ClientIP: "[2001:db8::1]:5300", Action: ActionAdBlock},
		{Timestamp: now, Domain: "example.test", ClientIP: "2001:db8::1", Action: ActionCacheHit, LatencyMs: 2},
		{Timestamp: now, Domain: "one.test", ClientIP: "192.0.2.5:1234", Action: ActionRuleBlock, LatencyMs: 1},
		{Timestamp: now, Domain: "two.test", ClientIP: "192.0.2.5:4321", Action: ActionLeakBlock, LatencyMs: 1},
		{Timestamp: now, Domain: "timeout.test", Action: ActionFailed, LatencyMs: 6},
	} {
		r.recordQuery(row)
	}
	got := r.SummarizeQueries(now.Add(-time.Minute), now)
	if got.Queries != 5 || got.AdBlocked != 1 || got.RuleBlocked != 1 || got.LeakBlocked != 1 || got.AverageMs == nil || *got.AverageMs != 2 {
		t.Fatalf("unexpected counters: %+v", got)
	}
	if want := []QueryRank{{"192.0.2.5", 2}, {"2001:db8::1", 2}}; !reflect.DeepEqual(got.Clients, want) {
		t.Fatalf("clients = %+v, want %+v", got.Clients, want)
	}
	if got.Domains[0] != (QueryRank{"example.test", 2}) || len(got.BlockedDomains) != 3 || got.BlockedDomains[0] != (QueryRank{"example.test", 1}) {
		t.Fatalf("unexpected domain rankings: %+v / %+v", got.Domains, got.BlockedDomains)
	}
}

func TestQuerySummaryReportsRetentionAndEmptyRange(t *testing.T) {
	now := time.Now()
	r := &Resolver{}
	for i := 0; i <= QueryHistoryCapacity; i++ {
		r.recordQuery(QueryLog{Timestamp: now, Domain: "example.test"})
	}
	got := r.SummarizeQueries(now.Add(-time.Minute), now)
	if got.Queries != QueryHistoryCapacity || !got.HistoryLimited || got.HistoryLimit != QueryHistoryCapacity {
		t.Fatalf("unexpected retention: %+v", got)
	}
	empty := r.SummarizeQueries(now.Add(time.Second), now.Add(time.Minute))
	if empty.Queries != 0 || empty.HistoryLimited || empty.AverageMs != nil || len(empty.Domains) != 0 {
		t.Fatalf("unexpected empty range: %+v", empty)
	}
}
