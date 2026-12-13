//go:build audit

package cache

import (
	"github.com/miekg/dns"
	"sync"
	"testing"
	"time"
)

func TestAuditTTLCountsDown(t *testing.T) {
	c := New(2, false)
	c.Set("example.test", dns.TypeA, answer(), "")
	k := NewKey("example.test", "", dns.TypeA, 0)
	e := c.state.Load().shard(k).entries[k].Value.(*CacheEntry)
	e.CreatedAt = time.Now().Add(-30 * time.Second)
	e.ExpireAt = time.Now().Add(30 * time.Second)
	m, _ := c.Get("example.test", dns.TypeA)
	if m.Answer[0].Header().Ttl > 30 {
		t.Fatalf("remaining TTL <=30 required, got %d", m.Answer[0].Header().Ttl)
	}
}
func TestAuditUnknownQtypeIsolation(t *testing.T) {
	c := New(2, false)
	c.Set("example.test", 65280, answer(), "")
	if _, ok := c.Get("example.test", 65281); ok {
		t.Fatal("different private qtypes collide")
	}
}
func TestAuditCacheConcurrent(t *testing.T) {
	c := New(8, false)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				c.Set("example.test", dns.TypeA, answer(), "")
				c.Get("example.test", dns.TypeA)
				c.IsExpired("example.test", dns.TypeA)
				if j%7 == 0 {
					c.Clear()
				}
			}
		}()
	}
	wg.Wait()
}
