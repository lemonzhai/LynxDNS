//go:build audit

package client

import (
	"context"
	"github.com/miekg/dns"
	"net"
	"testing"
	"time"
)

func TestAuditFirstSuccessfulUpstream(t *testing.T) {
	c := New(time.Second)
	fast := localDNS(t, 0)
	slow := localDNS(t, 300*time.Millisecond)
	c.AddUpstream(fast)
	c.AddUpstream(slow)
	m := new(dns.Msg).SetQuestion("example.test.", dns.TypeA)
	start := time.Now()
	r := c.QueryGroup(context.Background(), m, []string{fast, slow}, 2)
	if r.Error != nil {
		t.Fatal(r.Error)
	}
	if elapsed := time.Since(start); elapsed >= 200*time.Millisecond {
		t.Fatalf("fast upstream available but response waited %v", elapsed)
	}
}
func TestAuditZeroConcurrency(t *testing.T) {
	c := New(time.Second)
	r := c.QueryGroup(context.Background(), new(dns.Msg).SetQuestion("example.test.", dns.TypeA), []string{"unused"}, 0)
	if r == nil || r.Error == nil {
		t.Fatal("zero concurrency must return explicit error or use safe default")
	}
}
func TestAuditDoTDefaultPort(t *testing.T) {
	cfg := ParseUpstream("tls://dns.example.test")
	if got := ensurePort(cfg.Address, "53"); got != "dns.example.test:853" {
		t.Fatalf("DoT default port = %s, want :853", got)
	}
}

func TestAuditStatusDoesNotDeadlockWithWriter(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		w.WriteMsg(new(dns.Msg).SetReply(m))
	})}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { srv.Shutdown() })
	c := New(time.Second)
	a := "udp://" + pc.LocalAddr().String()
	c.AddUpstream(a)
	// Two distinct registry keys using the same local UDP listener.
	c.AddUpstream(pc.LocalAddr().String())
	done := make(chan struct{})
	go func() { c.UpstreamStatuses(); close(done) }()
	writerStarted := make(chan struct{})
	go func() { close(writerStarted); c.AddUpstream("udp://127.0.0.1:9") }()
	<-writerStarted
	// Allow the writer to queue behind the status reader before completing DNS.
	time.Sleep(30 * time.Millisecond)
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("status holds read lock, queued writer prevents Query's nested read lock")
	}
	select {
	case <-started:
		t.Fatal("reading status must not probe or change business statistics")
	default:
	}
}
