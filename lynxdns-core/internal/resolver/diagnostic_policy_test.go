package resolver

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
)

func TestOrdinaryNamesFollowClientPolicyAndLogging(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	const name = "lx-0123456789abcdef.example.com"
	cfg.Advanced.Access.BlockedHosts = []string{"||" + name + "^"}
	r.UpdateConfig(cfg)
	if msg := r.Resolve(questionFor(name, dns.TypeA), "192.0.2.7"); msg.Rcode != dns.RcodeRefused || calls.Load() != 0 {
		t.Fatalf("expected access control before forwarding, reply %s, calls %d", msg, calls.Load())
	}
	cfg.Advanced.Access.BlockedHosts = nil
	r.UpdateConfig(cfg)
	if msg := r.Resolve(questionFor(name, dns.TypeA), "192.0.2.7"); msg.Rcode != dns.RcodeSuccess || calls.Load() != 1 || r.GetStats().TotalQueries != 1 {
		t.Fatalf("ordinary domain skipped forwarding or accounting, reply %s, calls %d", msg, calls.Load())
	}
}

func TestDDRDisabledDoesNotAdvertiseUpstream(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	for _, enabled := range []bool{false, true} {
		cfg.Advanced.Discovery.Firefox = enabled
		r.UpdateConfig(cfg)
		for _, host := range []string{"_DNS.ReSolver.ARPA", "a.b.resolver.arpa", "resolver.arpa"} {
			for _, kind := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeHTTPS, dns.TypeSVCB} {
				reply := r.Resolve(questionFor(host, kind), "192.0.2.4")
				if reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 0 || calls.Load() != 0 {
					t.Fatalf("inactive DDR leaked %s/%d, upstream calls %d: %s", host, kind, calls.Load(), reply)
				}
			}
		}
	}
	for _, host := range []string{"notresolver.arpa", "resolver.arpa.test"} {
		if reply := r.Resolve(questionFor(host, dns.TypeA), "192.0.2.4"); len(reply.Answer) != 1 {
			t.Fatalf("unrelated host affected: %s", reply)
		}
	}
}

func TestDDRAndFirefoxLocalSignals(t *testing.T) {
	r, cfg, _, calls := testPolicyResolver(t)
	cfg.Server.Encrypted = config.EncryptedDNSConfig{DoH: "0.0.0.0:8443", DoT: "[::]:853", DoQ: "0.0.0.0:853", DoH3: "0.0.0.0:8443", CertFile: "fixture", KeyFile: "fixture"}
	cfg.Advanced.Discovery = config.DiscoveryConfig{DDR: true, Hostname: "dns.example.net", Firefox: true}
	if err := config.Validate(cfg); err != nil {
		t.Fatal(err)
	}
	r.UpdateConfig(cfg)
	reply := r.Resolve(questionFor("_DNS.Resolver.Arpa", dns.TypeSVCB), "192.0.2.4")
	if len(reply.Answer) != 4 {
		t.Fatal(reply)
	}
	wire, e := reply.Pack()
	if e != nil {
		t.Fatal(e)
	}
	decoded := new(dns.Msg)
	if e := decoded.Unpack(wire); e != nil {
		t.Fatal(e)
	}
	for i, proto := range []string{"h2", "h3", "dot", "doq"} {
		rr := decoded.Answer[i].(*dns.SVCB)
		if rr.Target != "dns.example.net." || rr.Value[0].(*dns.SVCBAlpn).Alpn[0] != proto {
			t.Fatalf("service %d: %s", i, rr)
		}
		if i < 2 && rr.Value[2].(*dns.SVCBDoHPath).Template != "/dns-query{?dns}" {
			t.Fatal(rr)
		}
	}
	for _, host := range []string{"_dns.resolver.arpa", "child.resolver.arpa", "resolver.arpa"} {
		if reply := r.Resolve(questionFor(host, 1), "192.0.2.4"); len(reply.Answer) != 0 || reply.Rcode != 0 {
			t.Fatal(reply)
		}
	}
	for _, kind := range []uint16{1, 28} {
		if reply := r.Resolve(questionFor("USE-APPLICATION-DNS.NET", kind), "192.0.2.4"); reply.Rcode != dns.RcodeNameError {
			t.Fatal(reply)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("discovery sent upstream")
	}
	if reply := r.Resolve(questionFor("use-application-dns.net", 65), "192.0.2.4"); len(reply.Answer) != 1 {
		t.Fatal(reply)
	}
}

func TestResponsePolicyPinsGeoSiteDuringReload(t *testing.T) {
	r, cfg, _, _ := testPolicyResolver(t)
	enabled := true
	cfg.Advanced.ClientDefaults.Parental = &enabled
	r.UpdateConfig(cfg)
	msg := questionFor("parent.example", 1)
	prev := r.selectQueryPolicy(msg, "parent.example", r.getConfig(), "127.0.0.1", "", "", nil)
	path := filepath.Join(t.TempDir(), "category.dat")
	if err := os.WriteFile(path, []byte("@category-porn\n.different.example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.geoManager.LoadGeosite(path); err != nil {
		t.Fatal(err)
	}
	if v := prev.responseFilter.extra("restricted.fixture.example", 5); v.Source != "adult" {
		t.Fatalf("in-flight classification changed: %+v", v)
	}
	fresh := r.selectQueryPolicy(msg, "parent.example", r.getConfig(), "127.0.0.1", "", "", nil)
	if v := fresh.responseFilter.extra("restricted.fixture.example", 5); v.Source != "" {
		t.Fatal("stale classification")
	}
}

func TestGeoSiteReloadUsesNewRouteBeforeCache(t *testing.T) {
	r, cfg, _, domestic := testPolicyResolver(t)
	_, other, _, remote := testPolicyResolver(t)
	cfg.DNS.Remote = other.DNS.Domestic
	cfg.Routing.Geosite.Domestic = []string{"d"}
	cfg.Routing.Geosite.Remote = []string{"s"}
	cfg.Advanced.LeakProtection.Enabled = true
	cfg.Advanced.LeakProtection.Mode = "strict"
	r.UpdateConfig(cfg)

	load := func(data string) {
		t.Helper()
		path := r.geoManager.GeositePath()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := r.geoManager.LoadGeosite(path); err != nil {
			t.Fatal(err)
		}
	}
	check := func(code int, d, s int64) {
		t.Helper()
		reply := r.Resolve(questionFor("moving.example.net", dns.TypeA), "192.0.2.31")
		if reply.Rcode != code || domestic.Load() != d || remote.Load() != s {
			t.Fatalf("rcode %d, upstream queries %d/%d, want %d and %d/%d",
				reply.Rcode, domestic.Load(), remote.Load(), code, d, s)
		}
	}

	load("@d\n.moving.example.net\n@s\n.other.example\n")
	check(dns.RcodeSuccess, 1, 0)
	check(dns.RcodeSuccess, 1, 0)
	load("@d\n.other.example\n@s\n.moving.example.net\n")
	check(dns.RcodeSuccess, 1, 1)
	check(dns.RcodeSuccess, 1, 1)
	load("@d\n.a.example\n@s\n.b.example\n")
	check(dns.RcodeNameError, 1, 1)
}

func TestServiceDirectorySwapAndRecovery(t *testing.T) {
	file := os.Getenv("LYNX_TEST_SERVICE_CATALOG")
	if file == "" {
		t.Skip("optional service registry fixture")
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	r, cfg, _, _ := testPolicyResolver(t)
	cfg.Advanced.ClientDefaults.Services = &config.ServicePolicy{IDs: []string{"youtube"}}
	cfg.Advanced.Discovery.ExtendedServices = true
	r.UpdateConfig(cfg)
	dir := t.TempDir()
	if err := r.publishRegistry(dir, raw); err != nil {
		t.Fatal(err)
	}
	valid := r.Registry()
	if err := r.publishRegistry(dir, []byte("{}")); err == nil || valid != r.Registry() {
		t.Fatal("invalid update replaced active service directory")
	}
	restarted, _, _, _ := testPolicyResolver(t)
	if err := restarted.LoadRegistry(dir); err != nil || restarted.Registry().SHA256 != valid.SHA256 {
		t.Fatal("offline restore failed")
	}
	if v, err := r.LookupWithOptions(context.Background(), "youtube.com", 1, LookupOptions{Trace: true}); err != nil || v.Trace.Filter.Source != "service" {
		t.Fatalf("registry match: %v %v", v, err)
	}
}
