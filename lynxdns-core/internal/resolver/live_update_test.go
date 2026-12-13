package resolver

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

func TestSharedColdLookupKeepsEachRequestFilterSnapshot(t *testing.T) {
	lists, source := responseFilterStore(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready, received, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	srv := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, msg *dns.Msg) {
		if calls.Add(1) == 1 {
			close(received)
		}
		<-finish
		reply := new(dns.Msg).SetReply(msg)
		target, _ := dns.NewRR(msg.Question[0].Name + " 60 IN CNAME tracker.example.")
		reply.Answer = []dns.RR{target}
		_ = w.WriteMsg(reply)
	})}
	go srv.ActivateAndServe()
	<-ready
	var released sync.Once
	release := func() { released.Do(func() { close(finish) }) }
	t.Cleanup(func() { release(); _ = srv.Shutdown() })
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = []string{"udp://" + pc.LocalAddr().String()}
	cfg.DNS.Remote = cfg.DNS.Domestic
	cfg.DNS.Bootstrap = nil
	cfg.Log.QueryLevel = "off"
	data := geodata.NewManager(t.TempDir())
	data.SetFilterLists(lists)
	r := New(cfg, client.New(time.Second), cache.New(8, true), rules.NewEngine(), data)
	a, b := make(chan *dns.Msg, 1), make(chan *dns.Msg, 1)
	go func() {
		query := new(dns.Msg).SetQuestion("coalesced.example.", dns.TypeA)
		query.Id = 123
		a <- r.Resolve(query, "192.0.2.10")
	}()
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the first query")
	}
	source.Enabled = false
	if _, err := lists.Save(source.ID, source.SourceInput); err != nil {
		t.Fatal(err)
	}
	go func() {
		query := new(dns.Msg).SetQuestion("coalesced.example.", dns.TypeA)
		query.Id = 456
		b <- r.Resolve(query, "192.0.2.11")
	}()
	joined := false
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		r.flights.mu.Lock()
		for _, call := range r.flights.calls {
			joined = joined || call.waiters == 2
		}
		r.flights.mu.Unlock()
		if joined {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !joined {
		t.Fatal("the cold queries did not share one upstream request")
	}
	release()
	oldReply, newReply := <-a, <-b
	if calls.Load() != 1 || oldReply.Id != 123 || len(oldReply.Answer) != 0 || newReply.Id != 456 || len(newReply.Answer) != 1 {
		t.Fatalf("requests crossed filter generations: old=%v new=%v upstream=%d", oldReply, newReply, calls.Load())
	}
}

func TestFamilyPolicyBlocksAndRewritesOnlySelectedClients(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		reply := new(dns.Msg).SetReply(q)
		address, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 192.0.2.42")
		reply.Answer = []dns.RR{address}
		_ = w.WriteMsg(reply)
	})}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = srv.Shutdown() })
	on := true
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = []string{"udp://" + pc.LocalAddr().String()}
	cfg.DNS.Remote, cfg.DNS.Bootstrap = cfg.DNS.Domestic, nil
	cfg.Advanced.ClientGroups = []config.ClientPolicyGroup{{Name: "family", Policy: config.ClientPolicy{Family: &on}}}
	cfg.Advanced.FilterClients = []config.FilterClientConfig{{Name: "child", Group: "family", Addresses: []string{"192.0.2.10"}}}
	cfg.Advanced.Family = config.FamilyPolicyConfig{BlockedDomains: []string{"games.example"}, SafeSearch: true}
	cfg.Log.QueryLevel = "off"
	r := New(cfg, client.New(time.Second), cache.New(8, true), rules.NewEngine(), geodata.NewManager(t.TempDir()))
	query := func(domain, peer string) *dns.Msg {
		return r.Resolve(new(dns.Msg).SetQuestion(domain, dns.TypeA), peer)
	}
	if reply := query("sub.games.example.", "192.0.2.10"); reply.Rcode != dns.RcodeNameError {
		t.Fatalf("family block: %s", reply)
	}
	if reply := query("sub.games.example.", "192.0.2.11"); len(reply.Answer) != 1 {
		t.Fatalf("family block also affected another client: %s", reply)
	}
	reply := query("www.google.com.", "192.0.2.10")
	if len(reply.Answer) != 2 {
		t.Fatalf("expected SafeSearch CNAME and address: %s", reply)
	}
	alias, ok := reply.Answer[0].(*dns.CNAME)
	if !ok || alias.Target != "forcesafesearch.google.com." || reply.Answer[1].Header().Name != alias.Target {
		t.Fatalf("incorrect SafeSearch response: %s", reply)
	}
	cfg.Advanced.FilterClients[0].Group = ""
	r.UpdateConfig(cfg)
	if reply := query("www.google.com.", "192.0.2.10"); len(reply.Answer) != 1 || reply.Answer[0].Header().Name != "www.google.com." {
		t.Fatalf("family rewrite persisted after removing the policy: %s", reply)
	}
}
