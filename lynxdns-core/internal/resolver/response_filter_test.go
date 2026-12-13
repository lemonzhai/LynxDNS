package resolver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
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

func responseFilterStore(t *testing.T) (*filters.Store, filters.Source) {
	t.Helper()
	raw := "||tracker.example^\n@@||allowed.tracker.example^\n||103.179.189.35^\n||2001:db8::bad^\n||203.0.113.10^\n@@||203.0.113.10^\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, raw) }))
	t.Cleanup(server.Close)
	store, err := filters.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", filters.SourceInput{URL: server.URL, Name: "test list", Kind: filters.Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	store.RefreshIfNeeded(source.ID)
	requireResponseFilterActive(t, store)
	return store, source
}

func requireResponseFilterActive(t *testing.T, store *filters.Store) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		s := store.List()[0]
		if !s.Updating && s.Active && s.Count == 6 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("list did not load: %+v", store.List())
}

func TestFilterDNSAnswerTargets(t *testing.T) {
	lists, _ := responseFilterStore(t)
	for _, test := range []struct {
		name string
		kind uint16
		rrs  []string
		want string
	}{
		{"cname", dns.TypeA, []string{"www.test. 60 IN CNAME hidden.tracker.example."}, "CNAME hidden.tracker.example"},
		{"out_of_order", dns.TypeA, []string{"edge.test. 60 IN A 103.179.189.35", "WWW.test. 60 IN CNAME EdGe.test."}, "A 103.179.189.35"},
		{"multihop", dns.TypeA, []string{"edge.test. 60 IN CNAME tracker.example.", "www.test. 60 IN CNAME edge.test."}, "CNAME tracker.example"},
		{"ipv6", dns.TypeAAAA, []string{"www.test. 60 IN AAAA 2001:db8::bad"}, "AAAA 2001:db8::bad"},
		{"exception_cname", dns.TypeA, []string{"www.test. 60 IN CNAME allowed.tracker.example.", "allowed.tracker.example. 60 IN A 203.0.113.10"}, ""},
		{"mixed_ip", dns.TypeA, []string{"www.test. 60 IN A 203.0.113.10", "www.test. 60 IN A 103.179.189.35"}, "A 103.179.189.35"},
		{"https_alias", dns.TypeHTTPS, []string{"www.test. 60 IN HTTPS 0 hidden.tracker.example."}, "HTTPS hidden.tracker.example"},
		{"https_service_target", dns.TypeHTTPS, []string{"www.test. 60 IN HTTPS 1 tracker.example. alpn=h2"}, ""},
		{"https_service_address", dns.TypeHTTPS, []string{"edge.test. 60 IN A 103.179.189.35", "www.test. 60 IN HTTPS 1 edge.test. alpn=h2"}, "A 103.179.189.35"},
		{"https_hint", dns.TypeHTTPS, []string{"www.test. 60 IN HTTPS 1 . ipv4hint=203.0.113.10,103.179.189.35"}, "HTTPS 103.179.189.35"},
		{"svcb_hint", dns.TypeSVCB, []string{"www.test. 60 IN SVCB 1 edge.test. ipv6hint=2001:db8::bad"}, "SVCB 2001:db8::bad"},
		{"unrelated", dns.TypeA, []string{"www.test. 60 IN A 192.0.2.11", "unrelated.test. 60 IN CNAME tracker.example.", "tracker.example. 60 IN A 103.179.189.35"}, ""},
		{"cycle", dns.TypeCNAME, []string{"www.test. 60 IN CNAME edge.test.", "edge.test. 60 IN CNAME www.test."}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			msg := new(dns.Msg).SetQuestion("www.test.", test.kind)
			reply := new(dns.Msg).SetReply(msg)
			for _, text := range test.rrs {
				record, err := dns.NewRR(text)
				if err != nil {
					t.Fatal(err)
				}
				reply.Answer = append(reply.Answer, record)
			}
			glue, err := dns.NewRR("www.test. 60 IN A 103.179.189.35")
			if err != nil {
				t.Fatal(err)
			}
			reply.Extra = append(reply.Extra, glue)
			rule := blockedAnswerRule(msg.Question[0], reply, lists.Evaluation(nil, nil, filters.Client{})).logRule()
			if (test.want == "" && rule != "") || (test.want != "" && !strings.Contains(rule, test.want)) {
				t.Fatalf("got %q, wanted %q", rule, test.want)
			}
		})
	}
}

func TestFilterUpstreamAndCachedAnswers(t *testing.T) {
	lists, source := responseFilterStore(t)
	enable := func(value bool) {
		t.Helper()
		source.Enabled = value
		if _, err := lists.Save(source.ID, source.SourceInput); err != nil {
			t.Fatal(err)
		}
		if value {
			requireResponseFilterActive(t, lists)
		}
	}
	var calls atomic.Int64
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: conn, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, msg *dns.Msg) {
		calls.Add(1)
		reply := new(dns.Msg).SetReply(msg)
		name := msg.Question[0].Name
		if name == "rewrite-target.test." || name == "rewrite-peer.test." {
			ip := net.IPv4(192, 0, 2, 44)
			if name == "rewrite-peer.test." {
				ip = net.IPv4(192, 0, 2, 45)
			}
			reply.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: ip}}
			_ = w.WriteMsg(reply)
			return
		}
		reply.Answer = []dns.RR{
			&dns.CNAME{Hdr: dns.RR_Header{Name: msg.Question[0].Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 60}, Target: "tracker.example."},
			&dns.A{Hdr: dns.RR_Header{Name: "tracker.example.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("103.179.189.35")},
		}
		_ = w.WriteMsg(reply)
	})}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = srv.Shutdown() })
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = []string{"udp://" + conn.LocalAddr().String()}
	cfg.DNS.Remote, cfg.DNS.Bootstrap = cfg.DNS.Domestic, nil
	cfg.Log.QueryLevel = "off"
	cfg.Advanced.FilterClients = []config.FilterClientConfig{
		{Name: "Local subnet", Addresses: []string{"127.0.0.0/8"}},
		{Name: "Audit PC", Addresses: []string{"127.0.0.1"}, Tags: []string{"device_pc"}},
	}
	data := geodata.NewManager(t.TempDir())
	data.SetFilterLists(lists)
	engine := rules.NewEngine()
	r := New(cfg, client.New(2*time.Second), cache.New(32, false), engine, data)
	query := func(name string, wantAction Action, answers int) {
		t.Helper()
		msg := new(dns.Msg).SetQuestion(dns.Fqdn(name), dns.TypeA)
		var sample ResolutionSample
		resp := r.ResolveMeasured(msg, "127.0.0.1", &sample)
		log := r.GetRecentQueries(1)[0]
		if len(resp.Answer) != answers || resp.Rcode != dns.RcodeSuccess || log.Action != wantAction || sample.Action != wantAction {
			t.Fatalf("%s returned %v; log=%+v; sample=%+v", name, resp, log, sample)
		}
		if wantAction == ActionAdBlock && (len(log.ResultIPs) != 0 || !strings.Contains(log.MatchedRule, "CNAME tracker.example")) {
			t.Fatalf("wrong response block diagnostic: %+v", log)
		}
	}
	enable(false)
	query("warm.test", ActionDefault, 2)
	enable(true)
	query("warm.test", ActionAdBlock, 0)
	if calls.Load() != 1 {
		t.Fatal("blocked cached response was fetched again")
	}
	query("cold.test", ActionAdBlock, 0)
	entry, err := r.Lookup(context.Background(), "cold.test", dns.TypeA)
	if err != nil || entry.Action != ActionAdBlock || !strings.Contains(entry.MatchedRule, "CNAME tracker.example") || len(entry.ResultIPs) != 0 {
		t.Fatalf("lookup disagrees with wire filter: %+v %v", entry, err)
	}
	if entry.Rcode != "NOERROR" || entry.Answers == nil || len(entry.Answers) != 0 || entry.Match == nil || *entry.Match != (LookupMatch{
		Source: "subscription", SourceName: "test list", Rule: "||tracker.example^", RecordType: "CNAME", RecordValue: "tracker.example",
	}) {
		t.Fatalf("unexpected response block details: %+v, match=%+v", entry, entry.Match)
	}
	entry, err = r.Lookup(context.Background(), "Tracker.Example.", dns.TypeHTTPS)
	if err != nil || entry.Rcode != "NOERROR" || entry.Action != ActionAdBlock || entry.Match == nil || *entry.Match != (LookupMatch{
		Source: "subscription", SourceName: "test list", Rule: "||tracker.example^",
	}) {
		t.Fatalf("unexpected direct block details: %+v, %v", entry, err)
	}
	if got := r.GetStats(); got.BlockedQueries != 2 || got.ByAction[string(ActionAdBlock)] != 2 {
		t.Fatalf("incorrect block counts: %+v", got)
	}
	enable(false)
	query("warm.test", ActionCacheHit, 2)
	query("cold.test", ActionCacheHit, 2)
	if calls.Load() != 3 {
		t.Fatal("removing the filter lost the cached original answers")
	}
	enable(true)
	if err := lists.SaveCustom("@@||custom-allow.example^"); err != nil {
		t.Fatal(err)
	}
	query("custom-allow.example", ActionDefault, 2)
	for _, tc := range []struct {
		name   string
		kind   rules.RuleType
		action Action
		count  int
	}{
		{"allow.test", rules.TypeAllow, ActionDefault, 2},
		{"domestic.test", rules.TypeDomestic, ActionAdBlock, 0},
		{"remote.test", rules.TypeRemote, ActionAdBlock, 0},
	} {
		if _, err := engine.Add(tc.kind, tc.name, "", true); err != nil {
			t.Fatal(err)
		}
		query(tc.name, tc.action, tc.count)
		entry, err := r.Lookup(context.Background(), tc.name, dns.TypeA)
		if err != nil || entry.Action != tc.action || len(entry.Answers) != tc.count {
			t.Fatalf("lookup ignored explicit policy: %+v %v", entry, err)
		}
	}
	if _, err := engine.Add(rules.TypeDomestic, "tracker.example", "", true); err != nil {
		t.Fatal(err)
	}
	entry, err = r.Lookup(context.Background(), "tracker.example", dns.TypeA)
	if err != nil || entry.Action != ActionAdBlock || len(entry.Answers) != 0 || entry.Match == nil || entry.Match.Source != "subscription" {
		t.Fatalf("an explicit upstream route bypassed the request filter: %+v %v", entry, err)
	}
	if _, err := engine.Add(rules.TypeRedirect, "redirect.test", "103.179.189.35", true); err != nil {
		t.Fatal(err)
	}
	query("redirect.test", ActionRedirect, 1)

	if err := lists.SaveCustom("||rewrite-peer.test^$client='Audit PC',ctag=device_pc,dnsrewrite=rewrite-target.test"); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	for range 2 {
		msg := new(dns.Msg).SetQuestion("rewrite-peer.test.", dns.TypeA)
		reply := r.Resolve(msg, "127.0.0.1:15432")
		ips := extractIPsFromMsg(reply)
		if len(reply.Question) != 1 || reply.Question[0] != msg.Question[0] || len(reply.Answer) != 2 || len(ips) != 2 || ips[1] != "192.0.2.44" {
			t.Fatalf("incorrect client-scoped CNAME reply: %v", reply)
		}
		alias, ok := reply.Answer[0].(*dns.CNAME)
		if !ok || alias.Target != "rewrite-target.test." || alias.Hdr.Ttl != cfg.Advanced.Cache.RedirectTTL {
			t.Fatalf("incorrect CNAME record: %v", reply.Answer[0])
		}
	}
	direct := r.Resolve(new(dns.Msg).SetQuestion("rewrite-target.test.", dns.TypeA), "127.0.0.2:15432")
	if len(direct.Answer) != 1 || calls.Load() != before+1 {
		t.Fatalf("CNAME rewrite polluted the cached answer for its target: %v", direct)
	}
	excluded := r.Resolve(new(dns.Msg).SetQuestion("rewrite-peer.test.", dns.TypeA), "127.0.0.2:15432")
	if ips := extractIPsFromMsg(excluded); len(excluded.Answer) != 1 || len(ips) != 1 || ips[0] != "192.0.2.45" {
		t.Fatalf("CNAME rewrite leaked into another client context: %v", excluded)
	}
}
