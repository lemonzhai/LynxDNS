package cache

import (
	"testing"

	"github.com/miekg/dns"
)

func BenchmarkParallelCacheHit(b *testing.B) {
	c := New(1024, true)
	msg := new(dns.Msg).SetQuestion("cached.example.", dns.TypeA)
	msg.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: "cached.example.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
		A: []byte{192, 0, 2, 42}}}
	c.Set("cached.example", dns.TypeA, msg, "fixture")
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, ok := c.Get("cached.example", dns.TypeA); !ok {
				b.Error("running benchmark missed its warmed cache entry")
			}
		}
	})
}
