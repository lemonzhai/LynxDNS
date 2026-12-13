package cache

import (
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestNegativeCacheRequiresAuthorityAndDoesNotServeStale(t *testing.T) {
	for _, item := range []struct {
		name   string
		rcode  int
		zone   string
		cached bool
	}{
		{"name error", dns.RcodeNameError, "example.", true},
		{"no data", dns.RcodeSuccess, "example.", true},
		{"server failure", dns.RcodeServerFailure, "example.", false},
		{"missing authority", dns.RcodeNameError, "", false},
		{"unrelated authority", dns.RcodeNameError, "other.", false},
	} {
		t.Run(item.name, func(t *testing.T) {
			cache := New(4096, true)
			query := new(dns.Msg).SetQuestion("missing.example.", dns.TypeA)
			reply := new(dns.Msg).SetRcode(query, item.rcode)
			if item.zone != "" {
				soa, err := dns.NewRR(item.zone + " 300 IN SOA ns.example. admin.example. 1 60 60 3600 9")
				if err != nil {
					t.Fatal(err)
				}
				reply.Ns = []dns.RR{soa}
			}
			key := NewKey(query.Question[0].Name, "group", dns.TypeA, 0)
			cache.SetKey(key, reply, "fixture")
			got, stale, ok := cache.GetKey(key)
			if ok != item.cached || stale {
				t.Fatalf("cache hit=%t stale=%t, want hit=%t", ok, stale, item.cached)
			}
			if !ok {
				return
			}
			if got.Rcode != item.rcode || got.Ns[0].Header().Ttl != 9 || reply.Ns[0].Header().Ttl != 300 {
				t.Fatalf("cached authority differs: %s", got)
			}
			if _, _, ok := cache.GetKey(NewKey(query.Question[0].Name, "other", dns.TypeA, 0)); ok {
				t.Fatal("negative answer escaped its upstream group")
			}
			entry := cache.state.Load().shard(key).entries[key].Value.(*CacheEntry)
			entry.ExpireAt = time.Now().Add(-time.Millisecond)
			if _, _, ok := cache.GetKey(key); ok {
				t.Fatal("expired negative answer served via lazy cache")
			}
		})
	}
}
