package resolver

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

func TestDiagnosticTraceUsesClientGroupAndResponseFilter(t *testing.T) {
	lists, _ := responseFilterStore(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, msg *dns.Msg) {
		reply := new(dns.Msg).SetReply(msg)
		reply.Answer = []dns.RR{&dns.CNAME{Hdr: dns.RR_Header{Name: msg.Question[0].Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 60}, Target: "tracker.example."}}
		_ = w.WriteMsg(reply)
	})}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = srv.Shutdown() })
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = nil
	cfg.DNS.Bootstrap = nil
	cfg.DNS.Default = "domestic"
	cfg.DNS.Remote = []string{"udp://" + pc.LocalAddr().String()}
	cfg.Advanced.LeakProtection.Enabled = false
	cfg.Advanced.ClientGroups = []config.ClientPolicyGroup{{Name: "kids", Policy: config.ClientPolicy{Upstream: "remote"}}}
	cfg.Advanced.FilterClients = []config.FilterClientConfig{{Name: "tablet", ClientID: "child-tablet", Group: "kids", Tags: []string{"device_tablet"}}}
	geo := geodata.NewManager(t.TempDir())
	geo.SetFilterLists(lists)
	store := cache.New(8, false)
	ups := client.New(time.Second)
	r := New(cfg, ups, store, rules.NewEngine(), geo)
	opts := LookupOptions{ClientIP: "192.0.2.10", ClientID: "child-tablet", Trace: true}
	result, err := r.LookupWithOptions(context.Background(), "site.example", dns.TypeA, opts)
	if err != nil {
		t.Fatal(err)
	}
	trace := result.Trace
	if trace == nil || trace.Client.Name != "tablet" || trace.Client.Group != "kids" || trace.Client.IP != opts.ClientIP || trace.Client.ClientID != opts.ClientID ||
		trace.UpstreamGroup != "remote" || trace.UpstreamReason != "client_policy" || trace.UpstreamName != "site.example." || len(trace.Attempts) != 1 ||
		trace.Attempts[0].Status != "ok" || trace.ResponseFilter == nil || trace.ResponseFilter.SourceName != "test list" ||
		trace.ResponseFilter.Line != 1 || trace.ResponseFilter.RecordType != "CNAME" || trace.ResponseFilter.RecordValue != "tracker.example" || result.Action != ActionAdBlock {
		t.Fatalf("incorrect trace: %+v, result %+v", trace, result)
	}
	local, err := r.LookupWithOptions(context.Background(), "tracker.example", dns.TypeA, opts)
	if err != nil || local.Trace.Filter == nil || local.Trace.Filter.Line != 1 || local.Trace.FilterAction != "block" || local.Trace.UpstreamGroup != "" || len(local.Trace.Attempts) != 0 {
		t.Fatalf("incorrect local trace: %+v, %v", local, err)
	}
	stats := store.Stats()
	if stats.Hits != 0 || stats.Misses != 0 || stats.TotalEntries != 0 || r.GetStats().TotalQueries != 0 || len(r.GetRecentQueries(10)) != 0 || ups.UpstreamStatuses()[cfg.DNS.Remote[0]].Requests != 0 {
		t.Fatal("diagnostic changed live telemetry or cache")
	}
}
