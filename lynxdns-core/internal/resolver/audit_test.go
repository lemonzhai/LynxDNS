//go:build audit

package resolver

import (
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
	"testing"
)

func TestAuditNewBlockOverridesCache(t *testing.T) {
	r, e, c := fixture(t)
	m := new(dns.Msg).SetQuestion("example.test.", dns.TypeA)
	rr, _ := dns.NewRR("example.test. 60 IN A 192.0.2.1")
	m.Answer = []dns.RR{rr}
	c.Set("example.test", dns.TypeA, m, "")
	e.Add(rules.TypeBlock, "example.test", "", true)
	got := r.Resolve(new(dns.Msg).SetQuestion("example.test.", dns.TypeA), "local")
	if len(got.Answer) != 0 {
		t.Fatal("cached response bypassed newly added block rule")
	}
}
func TestAuditCacheDisabled(t *testing.T) {
	r, _, c := fixture(t)
	cfg := r.getConfig()
	cfg.Advanced.Cache.Enabled = false
	r.UpdateConfig(cfg)
	m := new(dns.Msg).SetQuestion("example.test.", dns.TypeA)
	rr, _ := dns.NewRR("example.test. 60 IN A 192.0.2.1")
	m.Answer = []dns.RR{rr}
	c.Set("example.test", dns.TypeA, m, "")
	if got := r.Resolve(m, "local"); got.Rcode != dns.RcodeServerFailure {
		t.Fatal("disabled cache still served response without upstream")
	}
}
func TestAuditRedirectTXT(t *testing.T) {
	r, e, _ := fixture(t)
	e.Add(rules.TypeRedirect, "example.test", "192.0.2.1", true)
	got := r.Resolve(new(dns.Msg).SetQuestion("example.test.", dns.TypeTXT), "local")
	if len(got.Answer) > 0 && got.Answer[0].Header().Rrtype != dns.TypeTXT {
		t.Fatal("TXT query received an A answer")
	}
}
