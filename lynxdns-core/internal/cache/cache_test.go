package cache

import (
	"github.com/miekg/dns"
	"testing"
	"time"
)

func answer() *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion("example.test.", dns.TypeA)
	rr, _ := dns.NewRR("example.test. 60 IN A 192.0.2.1")
	m.Answer = []dns.RR{rr}
	return m
}

func TestCacheIsolationAndLRU(t *testing.T) {
	c := New(2, false)
	m := answer()
	c.Set("EXAMPLE.test", dns.TypeA, m, "local")
	m.Answer[0].Header().Ttl = 0
	got, ok := c.Get("example.test.", dns.TypeA)
	if !ok || got.Answer[0].Header().Ttl != 60 {
		t.Fatal("cache must own its message")
	}
	got.Answer[0].Header().Ttl = 0
	got, _ = c.Get("example.test", dns.TypeA)
	if got.Answer[0].Header().Ttl != 60 {
		t.Fatal("Get must return a copy")
	}
	c.Set("second.test", dns.TypeA, answer(), "local")
	c.Get("example.test", dns.TypeA)
	c.Set("third.test", dns.TypeA, answer(), "local")
	if _, ok := c.Get("second.test", dns.TypeA); ok {
		t.Fatal("least recently used entry retained")
	}
	if c.Clear() != 2 || c.Stats().TotalEntries != 0 {
		t.Fatal("clear failed")
	}
}

func TestCacheExpiry(t *testing.T) {
	for _, lazy := range []bool{false, true} {
		c := New(2, lazy)
		c.Set("example.test", dns.TypeA, answer(), "")
		k := NewKey("example.test", "", dns.TypeA, 0)
		c.state.Load().shard(k).entries[k].Value.(*CacheEntry).ExpireAt = time.Now().Add(-time.Second)
		_, ok := c.Get("example.test", dns.TypeA)
		if ok != lazy {
			t.Fatalf("lazy=%v hit=%v", lazy, ok)
		}
	}
}
