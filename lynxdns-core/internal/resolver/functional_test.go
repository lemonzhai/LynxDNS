package resolver

import (
	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestFunctionalRoutingAndCache(t *testing.T) {
	var domesticCalls, remoteCalls atomic.Int64
	upstream := func(ip string, calls *atomic.Int64) string {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ready := make(chan struct{})
		s := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
			calls.Add(1)
			r := new(dns.Msg).SetReply(m)
			rr, _ := dns.NewRR(m.Question[0].Name + " 60 IN A " + ip)
			r.Answer = []dns.RR{rr}
			w.WriteMsg(r)
		})}
		go s.ActivateAndServe()
		<-ready
		t.Cleanup(func() { s.Shutdown() })
		return "udp://" + pc.LocalAddr().String()
	}
	cfg := config.DefaultConfig()
	cfg.Log.QueryLevel = "off"
	cfg.DNS.Domestic = []string{upstream("192.0.2.1", &domesticCalls)}
	cfg.DNS.Remote = []string{upstream("192.0.2.2", &remoteCalls)}
	cfg.DNS.Bootstrap = nil
	e := rules.NewEngine()
	e.Add(rules.TypeRemote, "remote.test", "", true)
	e.Add(rules.TypeBlock, "blocked.test", "", true)
	r := New(cfg, client.New(time.Second), cache.New(8, false), e, geodata.NewManager(t.TempDir()))
	query := func(domain, want string) {
		t.Helper()
		m := new(dns.Msg).SetQuestion(domain, dns.TypeA)
		got := r.Resolve(m, "127.0.0.1")
		if got.Id != m.Id || got.Rcode != 0 || len(got.Answer) != 1 {
			t.Fatalf("bad response: %v", got)
		}
		if got.Answer[0].(*dns.A).A.String() != want {
			t.Fatalf("wrong upstream for %s", domain)
		}
	}
	query("domestic.test.", "192.0.2.1")
	query("domestic.test.", "192.0.2.1")
	query("remote.test.", "192.0.2.2")
	got := r.Resolve(new(dns.Msg).SetQuestion("blocked.test.", dns.TypeA), "127.0.0.1")
	if len(got.Answer) != 0 || domesticCalls.Load() != 1 || remoteCalls.Load() != 1 {
		t.Fatalf("upstream counts domestic=%d remote=%d", domesticCalls.Load(), remoteCalls.Load())
	}
	stats := r.GetStats()
	if stats.TotalQueries != 4 || stats.CacheHits != 1 || stats.BlockedQueries != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}
