package client

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func groupPeer(t *testing.T, rcode int) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	s := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, msg *dns.Msg) {
		if rcode >= 0 {
			_ = w.WriteMsg(new(dns.Msg).SetRcode(msg, rcode))
		}
	})}
	go s.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = s.Shutdown() })
	return "udp://" + pc.LocalAddr().String()
}

func TestQueryGroupFailoverAndTimeoutBudget(t *testing.T) {
	working := groupPeer(t, dns.RcodeSuccess)
	for _, failure := range []struct {
		name  string
		rcode int
	}{{"servfail", dns.RcodeServerFailure}, {"silent", -1}} {
		t.Run(failure.name, func(t *testing.T) {
			first := groupPeer(t, failure.rcode)
			c := New(time.Second)
			c.AddUpstream(first)
			c.AddUpstream(working)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			result := c.QueryGroup(ctx, new(dns.Msg).SetQuestion("fallback.test.", dns.TypeA), []string{first, working}, 1)
			if result.Error != nil || result.ServerUsed != ParseUpstream(working).Address {
				t.Fatalf("backup upstream did not answer: %+v", result)
			}
		})
	}
}

func TestQueryGroupMovesPastFailingPeerAndCanReprobe(t *testing.T) {
	failing, healthy := groupPeer(t, dns.RcodeServerFailure), groupPeer(t, dns.RcodeSuccess)
	c := New(time.Second)
	c.AddUpstream(failing)
	c.AddUpstream(healthy)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	group := []string{failing, healthy}
	query := new(dns.Msg).SetQuestion("health.test.", dns.TypeA)
	for range 2 {
		if result := c.QueryGroup(ctx, query, group, 1); result.Error != nil || result.ServerUsed != ParseUpstream(healthy).Address {
			t.Fatalf("expected an answer from the healthy peer: %+v", result)
		}
	}
	peer := c.upstreams[failing]
	if stats := peer.stats.Snapshot(); stats.Failures != 1 {
		t.Fatalf("server failure kept the preferred slot: %+v", stats)
	}
	peer.stats.MarkAttempt(time.Now().Add(-3 * time.Second))
	if first := c.prioritize(group)[0]; first.address != failing {
		t.Fatalf("failed peer had no recovery opportunity: %+v", first)
	}
}
