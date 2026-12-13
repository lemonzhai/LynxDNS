package resolver

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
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

// TestRoutingModesWithGeoSite is the reproducible experiment used in the routing modes guide.
func TestRoutingModesWithGeoSite(t *testing.T) {
	var domesticCalls, remoteCalls atomic.Int64
	serveDNS := func(ip string, calls *atomic.Int64) string {
		t.Helper()
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ready := make(chan struct{})
		srv := &dns.Server{
			PacketConn:        pc,
			NotifyStartedFunc: func() { close(ready) },
			Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
				calls.Add(1)
				reply := new(dns.Msg).SetReply(m)
				reply.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: m.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.ParseIP(ip).To4(),
				}}
				_ = w.WriteMsg(reply)
			}),
		}
		done := make(chan error, 1)
		go func() { done <- srv.ActivateAndServe() }()
		t.Cleanup(func() { _ = pc.Close() })
		select {
		case <-ready:
			t.Cleanup(func() { _ = srv.Shutdown() })
		case err := <-done:
			t.Fatalf("start upstream: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("upstream did not start")
		}
		return "udp://" + pc.LocalAddr().String()
	}
	const domesticIP, remoteIP = "192.0.2.1", "192.0.2.2"
	domestic := serveDNS(domesticIP, &domesticCalls)
	remote := serveDNS(remoteIP, &remoteCalls)

	newGeoSite := func(t *testing.T, data string) *geodata.Manager {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "geosite.txt")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		m := geodata.NewManager(dir)
		if err := m.LoadGeosite(path); err != nil {
			t.Fatal(err)
		}
		return m
	}
	const domesticData = "# routing guide fixture\n@lab-domestic\n.overlap.example.com\n.domestic-only.example.com\n"
	fullGeo := newGeoSite(t, domesticData+"@lab-remote\n.overlap.example.com\n.remote-only.example.com\n")
	partialGeo := newGeoSite(t, domesticData)

	for _, tt := range []struct {
		name, mode, domain, wantGroup string
		geo                           *geodata.Manager
		wantAction                    Action
		wantRule                      string
	}{
		{"loose_overlap", "loose", "overlap.example.com.", "domestic", fullGeo, ActionDomestic, "geosite:matched"},
		{"loose_unmatched", "loose", "unmatched.example.com.", "domestic", fullGeo, ActionDefault, "default_policy"},
		{"loose_remote_only", "loose", "remote-only.example.com.", "remote", fullGeo, ActionRemote, "geosite:matched"},
		{"loose_domestic_only", "loose", "domestic-only.example.com.", "domestic", fullGeo, ActionDomestic, "geosite:matched"},
		{"standard_overlap", "standard", "overlap.example.com.", "remote", fullGeo, ActionRemote, "geosite:matched"},
		{"standard_unmatched", "standard", "unmatched.example.com.", "remote", fullGeo, ActionDefault, "leak_protection:standard"},
		{"standard_remote_only", "standard", "remote-only.example.com.", "remote", fullGeo, ActionRemote, "geosite:matched"},
		{"standard_domestic_only", "standard", "domestic-only.example.com.", "domestic", fullGeo, ActionDomestic, "geosite:matched"},
		{"strict_overlap", "strict", "overlap.example.com.", "remote", fullGeo, ActionRemote, "geosite:matched"},
		{"strict_unmatched", "strict", "unmatched.example.com.", "none", fullGeo, ActionLeakBlock, "leak_protection:strict"},
		{"strict_remote_only", "strict", "remote-only.example.com.", "remote", fullGeo, ActionRemote, "geosite:matched"},
		{"strict_domestic_only", "strict", "domestic-only.example.com.", "domestic", fullGeo, ActionDomestic, "geosite:matched"},
		{"strict_local", "strict", "printer.lan.", "domestic", fullGeo, ActionDefault, "default_policy"},
		{"standard_missing_category", "standard", "unmatched.example.com.", "domestic", partialGeo, ActionDefault, "default_policy"},
		{"strict_missing_category", "strict", "unmatched.example.com.", "domestic", partialGeo, ActionDefault, "default_policy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.DNS.Domestic, cfg.DNS.Remote = []string{domestic}, []string{remote}
			cfg.DNS.Default = "domestic"
			cfg.DNS.Bootstrap = nil
			cfg.Advanced.Cache.Enabled = false
			cfg.Advanced.LeakProtection.Enabled = true
			cfg.Advanced.LeakProtection.Mode = tt.mode
			cfg.Routing.Geosite.Domestic = []string{"lab-domestic"}
			cfg.Routing.Geosite.Remote = []string{"lab-remote"}
			cfg.Log.QueryLevel = "off" // Query history is still recorded.
			r := New(cfg, client.New(2*time.Second), cache.New(1, false), rules.NewEngine(), tt.geo)
			d0, r0 := domesticCalls.Load(), remoteCalls.Load()
			msg := new(dns.Msg).SetQuestion(tt.domain, dns.TypeA)
			reply := r.Resolve(msg, "127.0.0.1")
			if reply == nil || reply.Id != msg.Id {
				t.Fatalf("invalid DNS response: %v", reply)
			}
			d, rem := domesticCalls.Load()-d0, remoteCalls.Load()-r0
			actualGroup := "none"
			switch {
			case d == 1 && rem == 0:
				actualGroup = "domestic"
			case d == 0 && rem == 1:
				actualGroup = "remote"
			case d != 0 || rem != 0:
				t.Fatalf("unexpected upstream counts: domestic=%d remote=%d", d, rem)
			}
			if actualGroup != tt.wantGroup {
				t.Fatalf("upstream=%s, want %s", actualGroup, tt.wantGroup)
			}
			logs := r.GetRecentQueries(1)
			if len(logs) != 1 || logs[0].Action != tt.wantAction || logs[0].MatchedRule != tt.wantRule || logs[0].Cached {
				t.Fatalf("unexpected query history: %+v", logs)
			}
			answer := "-"
			if actualGroup == "none" {
				if reply.Rcode != dns.RcodeNameError || len(reply.Answer) != 0 || logs[0].ServerUsed != "" {
					t.Fatalf("expected NXDOMAIN without an upstream: %v, %+v", reply, logs[0])
				}
			} else {
				wantIP, wantServer := domesticIP, domestic
				if actualGroup == "remote" {
					wantIP, wantServer = remoteIP, remote
				}
				if reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 1 || logs[0].ServerUsed != strings.TrimPrefix(wantServer, "udp://") {
					t.Fatalf("unexpected DNS response or upstream: %v, %+v", reply, logs[0])
				}
				rr, ok := reply.Answer[0].(*dns.A)
				if !ok || rr.A.String() != wantIP {
					t.Fatalf("wrong A record: %v", reply.Answer[0])
				}
				answer = rr.A.String()
			}
			lookup, err := r.Lookup(context.Background(), tt.domain, dns.TypeA)
			if err != nil {
				t.Fatal(err)
			}
			if lookup.Action != tt.wantAction || lookup.Rcode != dns.RcodeToString[reply.Rcode] || len(lookup.Answers) != len(reply.Answer) {
				t.Fatalf("lookup and live response disagree: lookup=%+v reply=%v", lookup, reply)
			}
			if actualGroup != "none" && (lookup.ServerUsed != logs[0].ServerUsed || lookup.Answers[0].Data != answer) {
				t.Fatalf("lookup chose a different upstream: %+v", lookup)
			}
			if r.GetStats().TotalQueries != 1 || len(r.GetRecentQueries(0)) != 1 {
				t.Fatal("diagnostic lookup changed the live query statistics or history")
			}
			t.Logf("mode=%s domain=%s upstream=%s status=%s answer=%s matches=%s udp_requests=%d", tt.mode, tt.domain, actualGroup, dns.RcodeToString[reply.Rcode], answer, logs[0].MatchedRule, d+rem)
		})
	}
}
