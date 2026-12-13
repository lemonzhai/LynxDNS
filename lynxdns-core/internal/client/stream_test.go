package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

type countedListener struct {
	net.Listener
	accepts atomic.Int32
}

func (l *countedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.accepts.Add(1)
	}
	return c, err
}

// Both the transport and the certificate trust store are local to this test.
func streamPeer(t *testing.T, encrypted bool, handler dns.HandlerFunc) (*DNSClient, string, *countedListener) {
	t.Helper()
	raw, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := &countedListener{Listener: raw}
	prefix := "tcp://"
	var roots *x509.CertPool
	if encrypted {
		prefix = "tls://"
		s := httptest.NewTLSServer(nil)
		roots = x509.NewCertPool()
		roots.AddCert(s.Certificate())
		listener.Listener = tls.NewListener(raw, &tls.Config{Certificates: s.TLS.Certificates})
		s.Close()
	}
	ready := make(chan struct{})
	server := &dns.Server{Listener: listener, Handler: handler, NotifyStartedFunc: func() { close(ready) }}
	go func() { _ = server.ActivateAndServe() }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream failed to start")
	}
	t.Cleanup(func() { _ = server.Shutdown() })
	addr := prefix + raw.Addr().String()
	client := New(3 * time.Second)
	client.AddUpstream(addr)
	t.Cleanup(client.Close)
	if encrypted {
		client.upstreams[addr].dnsClient.TLSConfig.RootCAs = roots
	}
	return client, addr, listener
}

func streamQuery(name string) *dns.Msg {
	m := new(dns.Msg).SetQuestion(name+".example.", dns.TypeA)
	m.Id = 700
	m.SetEdns0(1232, true)
	return m
}

func TestStreamReuseAndIsolation(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(fmt.Sprintf("TLS_%t", encrypted), func(t *testing.T) {
			c, addr, ln := streamPeer(t, encrypted, func(w dns.ResponseWriter, m *dns.Msg) {
				_ = w.WriteMsg(new(dns.Msg).SetReply(m))
			})
			for i := range 10 {
				ctx, cancel := context.WithCancel(t.Context())
				query := streamQuery(fmt.Sprintf("req-%d", i))
				reply := c.Query(ctx, query, addr)
				cancel()
				if reply.Error != nil || reply.Msg.Question[0] != query.Question[0] {
					t.Fatalf("request %d: %+v", i, reply)
				}
			}
			t.Logf("10 sequential queries used %d connection(s)", ln.accepts.Load())
			if ln.accepts.Load() != 1 {
				t.Fatal("stream was not reused")
			}
			if got, _ := c.InspectGroup(t.Context(), streamQuery("inspect"), []string{addr}, 1, true); got.Error != nil || ln.accepts.Load() != 2 {
				t.Fatal("diagnostic should open an independent stream", got.Error)
			}
			// Multiple clients may use the same DNS ID simultaneously.
			var wg sync.WaitGroup
			for i := range 32 {
				wg.Go(func() {
					query := streamQuery(fmt.Sprintf("client-%d", i))
					got := c.Query(t.Context(), query, addr)
					if got.Error != nil || got.Msg.Question[0] != query.Question[0] {
						t.Errorf("crossed responses: %+v", got)
					}
				})
			}
			wg.Wait()
			pool := c.upstreams[addr].streams
			if got := idleCount(pool); got == 0 || got > maxIdleStreams {
				t.Fatalf("%d idle sockets", got)
			}
			c.SetTimeout(2 * time.Second)
			if idleCount(pool) != 0 {
				t.Fatal("old pool survived timeout change")
			}
			if got := c.Query(t.Context(), streamQuery("new-timeout"), addr); got.Error != nil {
				t.Fatal(got.Error)
			}
			pool = c.upstreams[addr].streams
			c.RemoveUpstream(addr)
			if idleCount(pool) != 0 {
				t.Fatal("removed upstream retained idle sockets")
			}
		})
	}
}

func idleCount(pool *streamPool) int {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return len(pool.idle)
}

func TestExpiredStreamIsRetired(t *testing.T) {
	p := &streamPool{}
	left, right := net.Pipe()
	defer right.Close()
	p.put(&dns.Conn{Conn: left}, 20*time.Millisecond)
	_ = right.SetReadDeadline(time.Now().Add(2 * time.Second))
	var scratch [1]byte
	if _, err := right.Read(scratch[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("idle timer failed: %v", err)
	}
	if p.take() != nil || idleCount(p) != 0 {
		t.Fatal("expired connection was reusable")
	}
}

func TestStreamRecoversAfterPeerClose(t *testing.T) {
	var received atomic.Int32
	done := make(chan struct{})
	c, addr, ln := streamPeer(t, true, func(w dns.ResponseWriter, m *dns.Msg) {
		n := received.Add(1)
		_ = w.WriteMsg(new(dns.Msg).SetReply(m))
		if n == 1 {
			_ = w.Close()
			close(done)
		}
	})
	first := c.Query(t.Context(), streamQuery("first"), addr)
	if first.Error != nil {
		t.Fatal(first.Error)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not close")
	}
	second := c.Query(t.Context(), streamQuery("second"), addr)
	if second.Error != nil || received.Load() != 2 || ln.accepts.Load() != 2 {
		t.Fatalf("stale connection retry: %+v requests=%d connections=%d", second, received.Load(), ln.accepts.Load())
	}
}

func TestStreamCancellationAndMismatchedQuestion(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var wrong atomic.Int32
	c, addr, ln := streamPeer(t, true, func(w dns.ResponseWriter, m *dns.Msg) {
		reply := new(dns.Msg).SetReply(m)
		switch m.Question[0].Name {
		case "cancel.example.":
			close(started)
			<-release
		case "mismatch.example.":
			wrong.Add(1)
			reply.Question[0].Name = "different.example."
		}
		_ = w.WriteMsg(reply)
	})
	if r := c.Query(t.Context(), streamQuery("warm"), addr); r.Error != nil {
		t.Fatal(r.Error)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan *Result, 1)
	go func() { done <- c.Query(ctx, streamQuery("cancel"), addr) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("query did not start")
	}
	stop()
	select {
	case r := <-done:
		close(release)
		if !errors.Is(r.Error, context.Canceled) {
			t.Fatal(r.Error)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("canceling a query did not interrupt the stream")
	}
	mismatch := c.Query(t.Context(), streamQuery("mismatch"), addr)
	if mismatch.Error == nil || wrong.Load() != 1 {
		t.Fatal("mismatch accepted or retried")
	}
	if r := c.Query(t.Context(), streamQuery("next"), addr); r.Error != nil || ln.accepts.Load() != 3 {
		t.Fatalf("expected a new stream for next query, connections=%d, error=%v", ln.accepts.Load(), r.Error)
	}
}

func TestStreamRejectsUntrustedTLS(t *testing.T) {
	c, addr, _ := streamPeer(t, true, func(w dns.ResponseWriter, m *dns.Msg) { _ = w.WriteMsg(new(dns.Msg).SetReply(m)) })
	c.upstreams[addr].dnsClient.TLSConfig.RootCAs = x509.NewCertPool()
	r := c.Query(t.Context(), streamQuery("untrusted"), addr)
	var certErr *tls.CertificateVerificationError
	if !errors.As(r.Error, &certErr) || idleCount(c.upstreams[addr].streams) != 0 {
		t.Fatalf("unexpected result: %v", r.Error)
	}
}

func TestDoTKeepsSeparateStreamsForSeparateUpstreams(t *testing.T) {
	makeHandler := func(last byte) dns.HandlerFunc {
		return func(w dns.ResponseWriter, m *dns.Msg) {
			r := new(dns.Msg).SetReply(m)
			r.Answer = []dns.RR{&dns.A{
				Hdr: dns.RR_Header{Name: m.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET},
				A:   net.IPv4(192, 0, 2, last),
			}}
			_ = w.WriteMsg(r)
		}
	}
	c, domestic, d := streamPeer(t, true, makeHandler(1))
	other, remote, s := streamPeer(t, true, makeHandler(2))
	c.AddUpstream(remote)
	c.upstreams[remote].dnsClient.TLSConfig.RootCAs = other.upstreams[remote].dnsClient.TLSConfig.RootCAs
	for range 8 {
		for i, addr := range []string{domestic, remote} {
			r := c.QueryGroup(t.Context(), streamQuery("same"), []string{addr}, 1)
			if r.Error != nil || len(r.Msg.Answer) != 1 || !r.Msg.Answer[0].(*dns.A).A.Equal(net.IPv4(192, 0, 2, byte(i+1))) {
				t.Fatalf("wrong response for %s: %+v", addr, r)
			}
		}
	}
	if d.accepts.Load() != 1 || s.accepts.Load() != 1 {
		t.Fatalf("connection count %d/%d", d.accepts.Load(), s.accepts.Load())
	}
	c.Close()
}

func TestStreamSkipsClientSpecificMessages(t *testing.T) {
	m := streamQuery("plain")
	if !reusableQuery(m) {
		t.Fatal("ordinary EDNS query skipped")
	}
	m.IsEdns0().Option = []dns.EDNS0{&dns.EDNS0_NSID{}}
	if reusableQuery(m) {
		t.Fatal("client-specific EDNS used a shared stream")
	}
	m.Extra = nil
	m.SetTsig("key.example.", dns.HmacSHA256, 300, time.Now().Unix())
	if reusableQuery(m) {
		t.Fatal("signed message used a shared stream")
	}
	m.Extra = nil
	m.Question[0].Qtype = dns.TypeAXFR
	if reusableQuery(m) {
		t.Fatal("zone transfer used a shared stream")
	}
}
