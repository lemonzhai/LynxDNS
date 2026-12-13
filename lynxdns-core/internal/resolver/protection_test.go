package resolver

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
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

func testPolicyResolver(t *testing.T) (*Resolver, *config.FullConfig, *filters.Store, *atomic.Int64) {
	t.Helper()
	const geoText = "@category-porn\n.restricted.fixture.example\n@category-phishing\n.fake-login.fixture.example\n"
	dir := t.TempDir()
	m := geodata.NewManager(dir)
	if err := os.WriteFile(m.GeositePath(), []byte(geoText), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeosite(m.GeositePath()); err != nil {
		t.Fatal(err)
	}
	store, err := filters.Open(filepath.Join(dir, "lists"))
	if err != nil {
		t.Fatal(err)
	}
	m.SetFilterLists(store)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	counter := new(atomic.Int64)
	ready := make(chan struct{})
	server := dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		counter.Add(1)
		r := new(dns.Msg).SetReply(m)
		name := m.Question[0].Name
		for _, rule := range []struct{ owner, target string }{{"embedded.example.", "www.youtube.com."}, {"bad.example.", "fake-login.fixture.example."}, {"parent.example.", "restricted.fixture.example."}} {
			if name == rule.owner {
				r.Answer = append(r.Answer, &dns.CNAME{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeCNAME, Class: 1, Ttl: 60}, Target: rule.target})
				name = rule.target
				break
			}
		}
		h := dns.RR_Header{Name: name, Rrtype: m.Question[0].Qtype, Class: 1, Ttl: 60}
		switch h.Rrtype {
		case dns.TypeA:
			r.Answer = append(r.Answer, &dns.A{Hdr: h, A: net.ParseIP("192.0.2.43").To4()})
		case dns.TypeAAAA:
			r.Answer = append(r.Answer, &dns.AAAA{Hdr: h, AAAA: net.ParseIP("2001:db8::43")})
		case dns.TypeSVCB, dns.TypeHTTPS:
			record := dns.SVCB{Hdr: h, Priority: 1, Target: ".", Value: []dns.SVCBKeyValue{&dns.SVCBIPv4Hint{Hint: []net.IP{net.ParseIP("192.0.2.43").To4()}}, &dns.SVCBIPv6Hint{Hint: []net.IP{net.ParseIP("2001:db8::43")}}}}
			if h.Rrtype == dns.TypeHTTPS {
				r.Answer = []dns.RR{&dns.HTTPS{SVCB: record}}
			} else {
				r.Answer = []dns.RR{&record}
			}
		}
		_ = w.WriteMsg(r)
	})}
	go func() { _ = server.ActivateAndServe() }()
	select {
	case <-ready:
	case <-time.After(4 * time.Second):
		t.Fatal("test upstream failed to start")
	}
	t.Cleanup(func() { _ = server.Shutdown(); _ = pc.Close() })
	cfg := config.DefaultConfig()
	cfg.API.Secret = config.GenerateSecret()
	cfg.DNS.Domestic = []string{"udp://" + pc.LocalAddr().String()}
	cfg.DNS.Remote = nil
	cfg.DNS.Bootstrap = nil
	cfg.Log.QueryLevel = "off"
	r := New(cfg, client.New(2*time.Second), cache.New(512, false), rules.NewEngine(), m)
	return r, cfg, store, counter
}

func questionFor(name string, typ uint16) *dns.Msg {
	return new(dns.Msg).SetQuestion(dns.Fqdn(name), typ)
}
func TestUnifiedBlockModes(t *testing.T) {
	r, cfg, store, count := testPolicyResolver(t)
	err := store.SaveCustom("||blocked.example^\n||mapped.example^$dnsrewrite=192.0.2.92\n||explicit.example^$dnsrewrite=REFUSED")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ruleEngine.Add(rules.TypeBlock, "rule.example", "", true); err != nil {
		t.Fatal(err)
	}
	ttl := uint32(27)
	for _, mode := range []string{"empty", "default", "null_ip", "custom_ip", "refused", "nxdomain"} {
		cfg.Advanced.Protection = config.ProtectionConfig{Mode: mode, TTL: &ttl, IPv4: "192.0.2.9", IPv6: "2001:db8::9"}
		r.UpdateConfig(cfg)
		for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeHTTPS, dns.TypeTXT} {
			for _, name := range []string{"blocked.example", "rule.example"} {
				q := questionFor(name, typ)
				q.SetEdns0(1232, true)
				msg := r.Resolve(q, "192.0.2.10")
				got, err := r.Lookup(context.Background(), name, typ)
				if err != nil {
					t.Fatal(err)
				}
				if msg.Id != q.Id || got.Rcode != dns.RcodeToString[msg.Rcode] || len(got.Answers) != len(msg.Answer) || count.Load() != 0 {
					t.Fatalf("%s: %v %#v", mode, msg, got)
				}
				switch {
				case mode == "refused":
					if msg.Rcode != dns.RcodeRefused || len(msg.Answer) != 0 || len(msg.Ns) != 0 {
						t.Fatal(msg)
					}
				case mode == "nxdomain" || mode == "empty" || typ == dns.TypeHTTPS || typ == dns.TypeTXT:
					if (msg.Rcode == dns.RcodeNameError) != (mode == "nxdomain") || len(msg.Answer) != 0 || len(msg.Ns) != 1 || msg.Ns[0].(*dns.SOA).Minttl != ttl {
						t.Fatal(msg)
					}
				default:
					want := "0.0.0.0"
					if typ == dns.TypeAAAA {
						want = "::"
					}
					if mode == "custom_ip" {
						want = cfg.Advanced.Protection.IPv4
						if typ == dns.TypeAAAA {
							want = cfg.Advanced.Protection.IPv6
						}
					}
					if len(got.Answers) != 1 || got.Answers[0].Data != want || got.Answers[0].TTL != ttl || msg.Rcode != 0 {
						t.Fatal(mode, want, msg)
					}
				}
			}
		}
		if msg := r.Resolve(questionFor("mapped.example", dns.TypeA), ""); len(msg.Answer) != 1 || msg.Answer[0].(*dns.A).A.String() != "192.0.2.92" {
			t.Fatal(msg)
		}
		if msg := r.Resolve(questionFor("explicit.example", dns.TypeA), ""); msg.Rcode != dns.RcodeRefused {
			t.Fatal(msg)
		}
	}
}

func TestClientFilteredAnswerNeverPollutesCache(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	enabled := true
	cfg.Advanced.Protection.Mode = "refused"
	cfg.Advanced.FilterClients = []config.FilterClientConfig{{Name: "limited", Addresses: []string{"192.0.2.11"}, Policy: config.ClientPolicy{
		Services: &config.ServicePolicy{IDs: []string{"youtube", "icloud_private_relay"}}, Parental: &enabled, SafeBrowsing: &enabled,
	}}}
	r.UpdateConfig(cfg)
	const a, b = "192.0.2.11", "192.0.2.12"
	for i, name := range []string{"embedded.example", "bad.example", "parent.example"} {
		before := calls.Load()
		peers := []string{a, b, a, b}
		if i%2 == 1 {
			peers = []string{b, a, b, a}
		}
		for _, peer := range peers {
			reply := r.Resolve(questionFor(name, dns.TypeA), peer)
			if (reply.Rcode == dns.RcodeRefused) != (peer == a) || (len(reply.Answer) == 2) != (peer == b) {
				t.Fatalf("%s %s: %s", peer, name, reply)
			}
		}
		if calls.Load()-before != 1 {
			t.Fatalf("response policy lost cache sharing for %s", name)
		}
		ql, err := r.LookupWithOptions(context.Background(), name, dns.TypeA, LookupOptions{ClientIP: a, Trace: true})
		if err != nil || ql.Trace.ResponseFilter == nil || ql.Rcode != "REFUSED" {
			t.Fatalf("%s: %+v %v", name, ql, err)
		}
	}
	before := calls.Load()
	for _, name := range []string{"mask.icloud.com", "mask-canary.icloud.com", "mask-h2.icloud.com"} {
		for _, typ := range []uint16{1, 28, 65} {
			got := r.Resolve(questionFor(name, typ), a)
			if got.Rcode != dns.RcodeNameError || len(got.Answer) > 0 {
				t.Fatal(got)
			}
		}
	}
	if calls.Load() != before {
		t.Error("relay query reached upstream")
	}
	if reply := r.Resolve(questionFor("mask.icloud.com", 1), b); len(reply.Answer) != 1 {
		t.Fatal("unrelated client affected")
	}
}

func TestIPv6AndBogusProtection(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	cfg.Advanced.Protection = config.ProtectionConfig{DisableAAAA: true, Bogus: []string{"192.0.2.0/24"}}
	r.UpdateConfig(cfg)
	if m := r.Resolve(questionFor("ipv6.example", 28), ""); len(m.Answer) != 0 || m.Rcode != 0 || calls.Load() != 0 {
		t.Fatal(m)
	}
	for _, typ := range []uint16{1, 64, 65} {
		for range 2 {
			if m := r.Resolve(questionFor("test.example", typ), ""); m.Rcode != dns.RcodeNameError || len(m.Answer) != 0 {
				t.Fatalf("bogus %d %s", typ, m)
			}
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
	cfg.Advanced.Protection.Bogus = nil
	r.UpdateConfig(cfg)
	for _, typ := range []uint16{64, 65} {
		for range 2 {
			m := r.Resolve(questionFor("hint.example", typ), "")
			if len(m.Answer) != 1 || !strings.Contains(m.Answer[0].String(), "ipv4hint") || strings.Contains(m.Answer[0].String(), "ipv6hint") {
				t.Fatal(m)
			}
		}
	}
	x, _ := dns.NewRR("hint.example. 90 IN HTTPS 1 . mandatory=alpn,ipv6hint alpn=h2 ipv6hint=2001:db8::5")
	m := &dns.Msg{Answer: []dns.RR{x}, MsgHdr: dns.MsgHdr{AuthenticatedData: true}}
	stripIPv6Hints(m)
	params := m.Answer[0].(*dns.HTTPS).Value
	if m.AuthenticatedData || len(params) != 2 || len(params[0].(*dns.SVCBMandatory).Code) != 1 || params[0].(*dns.SVCBMandatory).Code[0] != dns.SVCB_ALPN || params[1].Key() != dns.SVCB_ALPN {
		t.Fatal(m)
	}
}

func TestAccessAndClientLimits(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	bits := 24
	cfg.Advanced.Access = config.AccessConfig{Allowed: []string{"192.0.2.0/24", "tablet"}, Denied: []string{"192.0.2.9"}, RefuseAny: true, Rate: 1, IPv4Bits: &bits, RateIgnore: []string{"192.0.2.50"}, BlockedHosts: []string{"||internal.example^"}}
	r.UpdateConfig(cfg)
	for _, q := range []*dns.Msg{questionFor("sub.internal.example", 1), questionFor("a.example", 255)} {
		if reply := r.Resolve(q, "192.0.2.9"); reply.Rcode != dns.RcodeRefused {
			t.Fatal(reply)
		}
	}
	ctx := config.WithDNSLabel(context.Background(), "tablet")
	if m := r.ResolveMeasuredContext(ctx, questionFor("a.example", 1), "198.51.100.2", nil); m.Rcode != dns.RcodeRefused {
		t.Fatal("unverified label granted access")
	}
	if calls.Load() != 0 || r.GetStats().TotalQueries != 0 || len(r.GetRecentQueries(0)) != 0 {
		t.Fatal("denied queries leaked into statistics or upstream")
	}
	verified := config.WithVerifiedClientID(context.Background(), "tablet")
	if m := r.ResolveMeasuredContext(verified, questionFor("a.example", 1), "198.51.100.2", nil); m.Rcode != 0 {
		t.Fatal(m)
	}
	if m := r.Resolve(questionFor("a.example", 1), "192.0.2.9:9999"); m.Rcode != 0 {
		t.Fatal(m)
	}
	for range 4 {
		r.Resolve(questionFor("a.example", 1), "192.0.2.10")
	}
	if r.ingress.limited.Load() == 0 {
		t.Fatal("rate limit ignored")
	}
	for range 2 {
		if m := r.Resolve(questionFor("a.example", 1), "192.0.2.50"); m.Rcode != 0 {
			t.Fatal(m)
		}
	}
	before := r.ingress.denied.Load()
	info, err := r.LookupWithOptions(context.Background(), "a.example", 1, LookupOptions{Trace: true, ClientIP: "198.51.100.2"})
	if err != nil || info.Rcode != "REFUSED" || info.Match.Source != "access" || before != r.ingress.denied.Load() {
		t.Fatalf("diagnostic side effect %v %+v", err, info)
	}
}

func TestProtectionPauseAndPriority(t *testing.T) {
	r, cfg, s, _ := testPolicyResolver(t)
	yes := true
	cfg.Advanced.ClientDefaults.Family = &yes
	cfg.Advanced.Family = config.FamilyPolicyConfig{SafeSearch: true, BlockedDomains: []string{"locked.example"}}
	r.UpdateConfig(cfg)
	if err := s.SaveCustom("||www.google.com^$important\n@@||www.bing.com^\n@@||locked.example^"); err != nil {
		t.Fatal(err)
	}
	if m := r.Resolve(questionFor("www.google.com", 1), ""); len(m.Answer) != 0 {
		t.Fatal(m)
	}
	if m := r.Resolve(questionFor("www.bing.com", 1), ""); len(m.Answer) != 1 || m.Answer[0].Header().Rrtype != 1 {
		t.Fatal(m)
	}
	if m := r.Resolve(questionFor("locked.example", 1), ""); m.Rcode != dns.RcodeNameError {
		t.Fatal(m)
	}
	cfg.Advanced.Family.ForceSearch = true
	r.UpdateConfig(cfg)
	if m := r.Resolve(questionFor("www.bing.com", 1), ""); len(m.Answer) != 2 || m.Answer[0].Header().Rrtype != dns.TypeCNAME {
		t.Fatal(m)
	}
	cfg.Advanced.Protection.PausedUntil = time.Now().Unix() + 5
	r.UpdateConfig(cfg)
	if m := r.Resolve(questionFor("www.google.com", 1), ""); len(m.Answer) != 1 {
		t.Fatal(m)
	}
	cfg.Advanced.Protection.PausedUntil = time.Now().Unix() - 1
	r.UpdateConfig(cfg)
	if m := r.Resolve(questionFor("www.google.com", 1), ""); len(m.Answer) != 0 {
		t.Fatal(m)
	}
}

func TestLocalHostsAndLeases(t *testing.T) {
	r, cfg, _, _ := testPolicyResolver(t)
	cfg.Advanced.Protection.SystemHosts = true
	cfg.Advanced.Discovery.DHCPLeases = true
	cfg.Advanced.FilterClients = []config.FilterClientConfig{{Name: "tablet", MACs: []string{"00:11:22:33:44:55"}}}
	r.UpdateConfig(cfg)
	file := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(file, []byte("192.0.2.1 office.lab desk # alias\n2001:db8::2 office.lab\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.hosts.refresh(file, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		kind     uint16
		expected string
	}{{"office.lab", 1, "192.0.2.1"}, {"office.lab", 28, "2001:db8::2"}, {"desk", 1, "192.0.2.1"}, {"1.2.0.192.in-addr.arpa", 12, "office.lab."}} {
		m := r.Resolve(questionFor(tc.name, tc.kind), "")
		if len(m.Answer) == 0 || !strings.Contains(m.Answer[0].String(), tc.expected) {
			t.Fatal(m)
		}
	}
	l, err := scanLeases(strings.NewReader(fmt.Sprintf("%d 00:11:22:33:44:55 192.0.2.50 tablet *\n1 00:11:22:33:44:55 192.0.2.51 expired *", time.Now().Unix()+30)))
	if err != nil {
		t.Fatal(err)
	}
	r.leases.Store(&l)
	if r.clientPolicy(r.getConfig(), "192.0.2.50:80", "", "").Client.Name != "tablet" || r.clientPolicy(r.getConfig(), "192.0.2.51", "", "").Client.Name != "" {
		t.Fatal("lease did not expire")
	}
	if _, ok := l[netip.MustParseAddr("192.0.2.50")]; !ok {
		t.Fatal("new lease missing")
	}
}
