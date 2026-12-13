package server

import (
	"math/rand/v2"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func startTestServer(t *testing.T) *DNSServer {
	t.Helper()
	handler := func(m *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		r := new(dns.Msg).SetReply(m)
		rr, _ := dns.NewRR(m.Question[0].Name + " 60 IN A 192.0.2.5")
		r.Answer = []dns.RR{rr}
		return r
	}
	// Probe with the actual server to avoid TCP-selected UDP exclusions on
	// Windows and a close/rebind race on the chosen port.
	var s *DNSServer
	var err error
	for range 32 {
		s = New("127.0.0.1", 18000+rand.IntN(31000), handler)
		if err = s.Start(); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("could not start both DNS listeners: %v", err)
	}
	t.Cleanup(func() {
		if s.IsRunning() {
			s.Stop()
		}
	})
	for _, proto := range []string{"udp", "tcp"} {
		ready := false
		for i := 0; i < 100; i++ {
			c := &dns.Client{Net: proto, Timeout: 50 * time.Millisecond}
			if _, _, err := c.Exchange(new(dns.Msg).SetQuestion("ready.test.", dns.TypeA), s.Addr()); err == nil {
				ready = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !ready {
			t.Fatalf("%s listener not ready", proto)
		}
	}
	return s
}
func TestDNSUDPAndTCP(t *testing.T) {
	s := startTestServer(t)
	for _, proto := range []string{"udp", "tcp"} {
		t.Run(proto, func(t *testing.T) {
			m := new(dns.Msg).SetQuestion("example.test.", dns.TypeA)
			c := &dns.Client{Net: proto, Timeout: time.Second}
			r, _, err := c.Exchange(m, s.Addr())
			if err != nil {
				t.Fatal(err)
			}
			if r.Id != m.Id || len(r.Answer) != 1 {
				t.Fatal("invalid DNS response")
			}
		})
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if s.IsRunning() {
		t.Fatal("still running")
	}
}
