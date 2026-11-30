package server

import (
	"github.com/miekg/dns"
	"net"
	"testing"
	"time"
)

func startTestServer(t *testing.T) *DNSServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	// Windows may reserve a TCP-selected ephemeral port for UDP. Verify both.
	var pc net.PacketConn
	for attempt := 0; attempt < 100; attempt++ {
		pc, err = net.ListenPacket("udp", ln.Addr().String())
		if err == nil {
			break
		}
		ln.Close()
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port = ln.Addr().(*net.TCPAddr).Port
	}
	if pc == nil {
		ln.Close()
		t.Fatal("could not reserve a port for both UDP and TCP")
	}
	pc.Close()
	ln.Close()
	s := New("127.0.0.1", port, func(m *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		r := new(dns.Msg).SetReply(m)
		rr, _ := dns.NewRR(m.Question[0].Name + " 60 IN A 192.0.2.5")
		r.Answer = []dns.RR{rr}
		return r
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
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
