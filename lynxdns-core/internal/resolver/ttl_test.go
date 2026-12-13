package resolver

import (
	"context"
	"crypto"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

func TestClientTTLMaxPreservesDNSSECAndEDNS(t *testing.T) {
	zone := dns.RR_Header{Name: "example.", Class: dns.ClassINET, Ttl: 7200}
	key := &dns.DNSKEY{Hdr: zone, Flags: dns.ZONE, Protocol: 3, Algorithm: dns.ECDSAP256SHA256}
	key.Hdr.Rrtype = dns.TypeDNSKEY
	private, err := key.Generate(256)
	if err != nil {
		t.Fatal(err)
	}
	soa := &dns.SOA{Hdr: zone, Ns: "ns.example.", Mbox: "admin.example.", Minttl: 900}
	soa.Hdr.Rrtype = dns.TypeSOA
	sig := &dns.RRSIG{Hdr: zone, Algorithm: key.Algorithm, KeyTag: key.KeyTag(), SignerName: zone.Name}
	if err := sig.Sign(private.(crypto.Signer), []dns.RR{soa}); err != nil {
		t.Fatal(err)
	}
	msg := new(dns.Msg).SetQuestion("missing.example.", dns.TypeA)
	msg.Rcode = dns.RcodeNameError
	msg.AuthenticatedData = true
	msg.Ns = []dns.RR{soa, sig}
	glue := &dns.A{Hdr: dns.RR_Header{Name: "ns.example.", Class: dns.ClassINET, Rrtype: dns.TypeA, Ttl: 10}, A: net.IPv4(192, 0, 2, 42)}
	msg.Extra = []dns.RR{glue}
	msg.SetEdns0(1232, true)
	limitClientTTL(msg, nil)
	if soa.Hdr.Ttl != 7200 {
		t.Fatal("upstream TTL changed with no cap")
	}
	limit := uint32(60)
	limitClientTTL(msg, &limit)
	if soa.Hdr.Ttl != limit || sig.Hdr.Ttl != limit || soa.Minttl != 900 || sig.OrigTtl != 7200 || glue.Hdr.Ttl != 10 {
		t.Fatalf("unexpected TTLs after limiting a negative reply: %+v", msg)
	}
	if err := sig.Verify(key, []dns.RR{soa}); err != nil {
		t.Fatalf("DNSSEC proof no longer verifies: %v", err)
	}
	if !msg.AuthenticatedData || !msg.IsEdns0().Do() || msg.IsEdns0().UDPSize() != 1232 {
		t.Fatal("DNSSEC/EDNS flags changed")
	}
	msg.SetTsig("key.example.", dns.HmacSHA256, 300, time.Now().Unix())
	limit = 0
	limitClientTTL(msg, &limit)
	if soa.Hdr.Ttl != 60 {
		t.Fatal("changed the contents of a transaction-signed reply")
	}
}

func TestResolverClientTTLAndImmediateRedirect(t *testing.T) {
	var calls atomic.Int32
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	refreshed := make(chan struct{}, 1)
	srv := &dns.Server{PacketConn: conn, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		calls.Add(1)
		h := dns.RR_Header{Name: m.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 600}
		if h.Name == "stale.test." {
			h.Ttl = 1
		}
		reply := new(dns.Msg).SetReply(m)
		reply.Answer = []dns.RR{&dns.A{Hdr: h, A: net.IPv4(192, 0, 2, 1)}}
		if err := w.WriteMsg(reply); err != nil {
			t.Error(err)
		}
		if h.Name == "stale.test." {
			refreshed <- struct{}{}
		}
	})}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = srv.Shutdown() })

	zero := uint32(0)
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = []string{"udp://" + conn.LocalAddr().String()}
	cfg.DNS.Bootstrap, cfg.DNS.Remote = nil, nil
	cfg.Advanced.Cache.ClientTTLMax = &zero
	cfg.Advanced.Cache.Lazy = true
	cfg.Log.QueryLevel = "off"
	engine := rules.NewEngine()
	r := New(cfg, client.New(time.Second), cache.New(8, true), engine, geodata.NewManager(t.TempDir()))
	query := func(domain string, typ uint16, wantIP string, wantTTL uint32) {
		t.Helper()
		reply := r.Resolve(new(dns.Msg).SetQuestion(domain, typ), "127.0.0.1")
		if reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 1 {
			t.Fatalf("query %s/%d: %v", domain, typ, reply)
		}
		ips := extractIPsFromMsg(reply)
		if len(ips) != 1 || ips[0] != wantIP || reply.Answer[0].Header().Ttl != wantTTL {
			t.Fatalf("query %s/%d: want %s TTL %d, got %v", domain, typ, wantIP, wantTTL, reply.Answer)
		}
		logs := r.GetRecentQueries(1)
		if logs[0].TTL != wantTTL {
			t.Fatalf("query history TTL %d, wire TTL %d", logs[0].TTL, wantTTL)
		}
	}

	// Upstream records remain cached even when the client should never cache them.
	const name = "switch.test."
	query(name, dns.TypeA, "192.0.2.1", 0)
	query(name, dns.TypeA, "192.0.2.1", 0)
	if calls.Load() != 1 || r.GetStats().CacheHits != 1 {
		t.Fatal("client TTL changed the resolver cache lifetime")
	}
	short := uint32(30)
	cfg.Advanced.Cache.ClientTTLMax = &short
	r.UpdateConfig(cfg)
	query(name, dns.TypeA, "192.0.2.1", 30)
	if calls.Load() != 1 || r.GetRecentQueries(1)[0].Action != ActionCacheHit {
		t.Fatal("saving the client TTL cap discarded the existing cached response")
	}
	cfg.Advanced.Cache.ClientTTLMax = &zero
	r.UpdateConfig(cfg)
	entry, err := r.Lookup(context.Background(), name, dns.TypeA)
	if err != nil || entry.TTL != 0 || entry.Action != ActionDefault {
		t.Fatalf("ordinary lookup TTL: %+v, %v", entry, err)
	}
	if _, err := engine.Add(rules.TypeRedirect, name, "192.0.2.2", true); err != nil {
		t.Fatal(err)
	}
	query(name, dns.TypeA, "192.0.2.2", 60)
	entry, err = r.Lookup(context.Background(), name, dns.TypeA)
	if err != nil || entry.TTL != 60 || entry.Action != ActionRedirect {
		t.Fatalf("redirect lookup TTL: %+v, %v", entry, err)
	}
	if calls.Load() != 2 { // one network query plus one manual lookup
		t.Fatal("redirect went upstream")
	}
	query("stale.test.", dns.TypeA, "192.0.2.1", 0)
	<-refreshed
	time.Sleep(1100 * time.Millisecond)
	query("stale.test.", dns.TypeA, "192.0.2.1", 0)
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("lazy cached reply did not trigger a refresh")
	}
	if r.GetStats().CacheHits != 3 {
		t.Fatal("expected a stale hit")
	}

	cfg.Advanced.Cache.Enabled = false
	cfg.Advanced.Cache.ClientTTLMax = nil
	r.UpdateConfig(cfg)
	query("uncached.test.", dns.TypeA, "192.0.2.1", 600)
	sixty := uint32(60)
	cfg.Advanced.Cache.ClientTTLMax = &sixty
	r.UpdateConfig(cfg)
	query("uncached.test.", dns.TypeA, "192.0.2.1", 60)
	entry, err = r.Lookup(context.Background(), "uncached.test.", dns.TypeA)
	if err != nil || entry.TTL != 60 {
		t.Fatalf("capped lookup with the response cache off: %+v, %v", entry, err)
	}
}

func TestLookupReplyIncludesAuthorityAndAdditionalRecords(t *testing.T) {
	message := new(dns.Msg).SetQuestion("missing.example.", dns.TypeHTTPS)
	reply := new(dns.Msg).SetRcode(message, dns.RcodeNameError)
	soa, err := dns.NewRR("example. 600 IN SOA ns.example. hostmaster.example. 1 60 60 600 90")
	if err != nil {
		t.Fatal(err)
	}
	address, err := dns.NewRR("ns.example. 30 IN A 192.0.2.18")
	if err != nil {
		t.Fatal(err)
	}
	reply.Ns = []dns.RR{soa}
	reply.Extra = []dns.RR{address}
	reply.SetEdns0(1232, false)
	capTTL := uint32(60)
	limitClientTTL(reply, &capTTL)
	result := new(LookupResult).withReply(reply)
	if result.Rcode != "NXDOMAIN" || result.Answers == nil || len(result.Answers) != 0 ||
		len(result.Authority) != 1 || result.Authority[0] != (LookupRecord{
		Name: "example.", Type: "SOA", TTL: 60, Data: "ns.example. hostmaster.example. 1 60 60 600 90",
	}) || len(result.Additional) != 1 || result.Additional[0] != (LookupRecord{
		Name: "ns.example.", Type: "A", TTL: 30, Data: "192.0.2.18",
	}) {
		t.Fatalf("unexpected DNS reply: %+v", result)
	}
}

func TestResolverKeepsCacheWhenSavingTTLAfterReload(t *testing.T) {
	manager := config.NewManager(filepath.Join(t.TempDir(), "config.yaml"))
	if err := manager.Load(); err != nil {
		t.Fatal(err)
	}
	if err := manager.Load(); err != nil {
		t.Fatal(err)
	}
	cfg := manager.Get()
	answerCache := cache.New(cfg.Advanced.Cache.Size, cfg.Advanced.Cache.Lazy)
	r := New(cfg, client.New(time.Second), answerCache, rules.NewEngine(), geodata.NewManager(t.TempDir()))
	manager.OnChange(r.UpdateConfig)
	msg := new(dns.Msg).SetQuestion("warm.example.", dns.TypeA)
	reply := new(dns.Msg).SetReply(msg)
	reply.Answer = []dns.RR{&dns.A{
		Hdr: dns.RR_Header{Name: msg.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 600},
		A:   net.IPv4(192, 0, 2, 20),
	}}
	answerCache.Set(msg.Question[0].Name, dns.TypeA, reply, "fixture")
	if err := manager.Update(map[string]any{"advanced": map[string]any{"cache": map[string]any{"client_ttl_max": 7}}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := answerCache.Get(msg.Question[0].Name, dns.TypeA); !ok {
		t.Fatal("saving a client TTL cap after reload cleared the upstream cache")
	}
	if cap := r.getConfig().Advanced.Cache.ClientTTLMax; cap == nil || *cap != 7 {
		t.Fatalf("client TTL cap was not loaded: %v", cap)
	}
}

func TestRedirectTTLOverridesAndHosts(t *testing.T) {
	r, engine, _ := fixture(t)
	cfg := config.Clone(r.getConfig())
	cfg.Advanced.Cache.RedirectTTL = 120
	r.UpdateConfig(cfg)
	zero, thirty := uint32(0), uint32(30)
	for _, tc := range []struct {
		name   string
		target string
		typ    uint16
		ttl    *uint32
		want   uint32
	}{
		{"inherit.test", "192.0.2.2", dns.TypeA, nil, 120},
		{"zero.test", "192.0.2.3", dns.TypeA, &zero, 0},
		{"v6.test", "2001:db8::3", dns.TypeAAAA, &thirty, 30},
	} {
		if _, err := engine.AddWithTTL(rules.TypeRedirect, tc.name, tc.target, true, tc.ttl); err != nil {
			t.Fatal(err)
		}
		reply := r.Resolve(new(dns.Msg).SetQuestion(dns.Fqdn(tc.name), tc.typ), "local")
		if len(reply.Answer) != 1 || reply.Answer[0].Header().Ttl != tc.want || extractIPsFromMsg(reply)[0] != tc.target {
			t.Fatalf("redirect %s: %v", tc.name, reply)
		}
		log, err := r.Lookup(context.Background(), tc.name, tc.typ)
		if err != nil || log.TTL != tc.want {
			t.Fatalf("lookup %s: %+v, %v", tc.name, log, err)
		}
		if log.Match == nil || log.Match.Rule != tc.name || log.Match.Source != "routing_rule" ||
			log.Rcode != "NOERROR" || len(log.Answers) != 1 || log.Answers[0] != (LookupRecord{
			Name: dns.Fqdn(tc.name), Type: dns.Type(tc.typ).String(), Data: tc.target, TTL: tc.want,
		}) {
			t.Fatalf("lookup details for %s: %+v, match=%+v", tc.name, log, log.Match)
		}
	}
	lists, err := filters.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.geoManager.SetFilterLists(lists)
	if err := lists.SaveCustom("192.0.2.7 hosts.test"); err != nil {
		t.Fatal(err)
	}
	msg := new(dns.Msg).SetQuestion("hosts.test.", dns.TypeA)
	if reply := r.Resolve(msg, "local"); len(reply.Answer) != 1 || firstAnswerTTL(reply) != 120 {
		t.Fatalf("hosts rewrite TTL: %v", reply)
	}
	cfg.Advanced.Cache.RedirectTTL = 0
	r.UpdateConfig(cfg)
	log, err := r.Lookup(context.Background(), "hosts.test", dns.TypeA)
	if err != nil || log.Action != ActionRedirect || len(log.ResultIPs) != 1 || log.TTL != 0 {
		t.Fatalf("updated hosts rewrite TTL: %+v, %v", log, err)
	}
}
