package resolver

import (
	"fmt"
	"testing"
)

func TestQueryHistoryFilterAndCursor(t *testing.T) {
	r := &Resolver{}
	for i := 1; i <= 12; i++ {
		q := QueryLog{Domain: fmt.Sprintf("test-%d.example", i), ClientIP: "[2001:db8::1]:5300", Type: "AAAA", Action: ActionRemote, ServerUsed: "https://dns.google/dns-query"}
		if i%2 != 0 {
			q.Type = "A"
		}
		r.recordQuery(q)
	}
	filter := QueryHistoryFilter{Domain: "EXAMPLE.", Client: "2001:DB8::1", Type: "aaaa", Action: "remote", Upstream: "DNS.GOOGLE"}
	first := r.GetQueryHistory(0, 3, filter)
	if len(first.Entries) != 3 || first.Entries[0].ID != 12 || first.NextBefore != 8 {
		t.Fatalf("unexpected first page: %+v", first)
	}
	r.recordQuery(QueryLog{Domain: "new.example", ClientIP: "[2001:db8::1]:5300", Type: "AAAA", Action: ActionRemote, ServerUsed: "https://dns.google/dns-query"})
	older := r.GetQueryHistory(first.NextBefore, 3, filter)
	if len(older.Entries) != 3 || older.Entries[0].ID != 6 || older.Entries[2].ID != 2 || older.NextBefore != 0 {
		t.Fatalf("cursor shifted after new traffic: %+v", older)
	}
	filter.Action = "cache_hit"
	if page := r.GetQueryHistory(0, 3, filter); len(page.Entries) != 0 || page.NextBefore != 0 {
		t.Fatalf("unexpected non-matching records: %+v", page)
	}
}

func TestQueryHistoryBoundedRetentionAndLegacyOrder(t *testing.T) {
	r := &Resolver{}
	for i := 1; i <= QueryHistoryCapacity+20; i++ {
		r.recordQuery(QueryLog{Domain: fmt.Sprint(i)})
	}
	for _, cursor := range []uint64{20, 21, QueryHistoryCapacity + 21} {
		if page := r.GetQueryHistory(cursor, 10, QueryHistoryFilter{}); len(page.Entries) != 0 || page.NextBefore != 0 {
			t.Fatalf("cursor %d returned records outside its range: %+v", cursor, page)
		}
	}
	old := r.GetQueryHistory(23, 100, QueryHistoryFilter{})
	if len(old.Entries) != 2 || old.Entries[0].Domain != "22" || old.Entries[1].Domain != "21" || old.NextBefore != 0 {
		t.Fatalf("unexpected end of history: %+v", old)
	}
	latest := r.GetRecentQueries(500)
	if len(latest) != legacyHistoryLimit || latest[0].Domain != "821" || latest[len(latest)-1].Domain != "1020" {
		t.Fatalf("legacy history order or limit changed: count %d", len(latest))
	}
}
