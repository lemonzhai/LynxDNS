package client

import (
	"context"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestInspectGroupTracesFailoverWithoutChangingHealth(t *testing.T) {
	bad, good := groupPeer(t, dns.RcodeServerFailure), groupPeer(t, dns.RcodeSuccess)
	c := New(time.Second)
	group := []string{bad, good}
	for _, addr := range group {
		c.AddUpstream(addr)
	}
	msg := new(dns.Msg).SetQuestion("diag.test.", dns.TypeA)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, attempts := c.InspectGroup(ctx, msg, group, 1, true)
	if !usableGroupReply(result) || len(attempts) != 2 || attempts[0].Server != bad || attempts[0].Status != "rcode" || attempts[0].Rcode != "SERVFAIL" ||
		attempts[1].Server != good || attempts[1].Status != "ok" || attempts[1].Rcode != "NOERROR" {
		t.Fatalf("unexpected diagnostic exchange: %+v, %+v", result, attempts)
	}
	for _, addr := range group {
		p := c.upstreams[addr]
		_, _, failures := p.breaker.Readiness(time.Now())
		if p.stats.Snapshot().Requests != 0 || p.stats.LastAttempt().UnixNano() != 0 || failures != 0 {
			t.Fatalf("diagnostic affected upstream health: %s", addr)
		}
	}
}

func TestDiagnosticAddressDropsProviderSecrets(t *testing.T) {
	for raw, want := range map[string]string{
		"https://user:pw@dns.example/id/private?token=secret#fragment": "https://dns.example",
		"tls://[::1]:853?token=secret":                                 "tls://[::1]:853",
		"192.0.2.53:53":                                                "192.0.2.53:53",
	} {
		if got := DiagnosticAddress(raw); got != want {
			t.Errorf("unexpected diagnostic address %q, want %q", got, want)
		}
	}
}

func TestDiagnosticHedgeReportsCanceledLoser(t *testing.T) {
	slow, healthy := groupPeer(t, -1), groupPeer(t, dns.RcodeSuccess)
	c := New(2 * time.Second)
	c.AddUpstream(slow)
	c.AddUpstream(healthy)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, attempts := c.InspectGroup(ctx, new(dns.Msg).SetQuestion("hedge.test.", dns.TypeA), []string{slow, healthy}, 2, true)
	if !usableGroupReply(result) || len(attempts) != 2 || attempts[0].Status != "canceled" || attempts[1].Status != "ok" {
		t.Fatalf("incorrect hedge trace: %+v %+v", result, attempts)
	}
}
