package resolver

import (
	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Resolver, *rules.Engine, *cache.DNSCache) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.DNS.Domestic = nil
	cfg.DNS.Remote = nil
	cfg.DNS.Bootstrap = nil
	cfg.Log.QueryLevel = "off"
	e := rules.NewEngine()
	c := cache.New(8, false)
	return New(cfg, client.New(time.Second), c, e, geodata.NewManager(t.TempDir())), e, c
}
func TestResolveBlockRedirectAndMalformed(t *testing.T) {
	r, e, _ := fixture(t)
	e.Add(rules.TypeBlock, "blocked.test", "", true)
	e.Add(rules.TypeRedirect, "redirect.test", "192.0.2.8", true)
	if got := r.Resolve(new(dns.Msg), "local"); got.Rcode != dns.RcodeFormatError {
		t.Fatal("missing question")
	}
	if got := r.Resolve(new(dns.Msg).SetQuestion("blocked.test.", dns.TypeA), "local"); got.Rcode != 0 || len(got.Answer) != 0 {
		t.Fatal("block failed")
	}
	if got := r.Resolve(new(dns.Msg).SetQuestion("redirect.test.", dns.TypeA), "local"); len(got.Answer) != 1 {
		t.Fatal("redirect failed")
	}
	if got := r.Resolve(new(dns.Msg).SetQuestion("redirect.test.", dns.TypeAAAA), "local"); len(got.Answer) != 0 {
		t.Fatal("IPv4 redirect incorrectly answered an AAAA query")
	}
	logs := r.GetRecentQueries(2)
	if len(logs) != 2 || len(logs[0].ResultIPs) != 1 || logs[0].ResultIPs[0] != "192.0.2.8" || len(logs[1].ResultIPs) != 0 {
		t.Fatalf("redirect history does not match the response: %+v", logs)
	}
	if got := r.Resolve(new(dns.Msg).SetQuestion("other.test.", dns.TypeA), "local"); got.Rcode != dns.RcodeServerFailure {
		t.Fatal("missing upstream must SERVFAIL")
	}
}
