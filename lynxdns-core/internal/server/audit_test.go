//go:build audit

package server

import (
	"github.com/miekg/dns"
	"net"
	"testing"
	"time"
)

func TestAuditRestartTwice(t *testing.T) {
	s := startTestServer(t)
	s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	c := &dns.Client{Net: "tcp", Timeout: 50 * time.Millisecond}
	for i := 0; i < 100; i++ {
		if _, _, err := c.Exchange(new(dns.Msg).SetQuestion("ready.test.", dns.TypeA), s.Addr()); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("second Stop panicked: %v", v)
		}
	}()
	s.Stop()
}
func TestAuditBindFailureReported(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := New("127.0.0.1", ln.Addr().(*net.TCPAddr).Port, nil)
	if err := s.Start(); err == nil {
		time.Sleep(30 * time.Millisecond)
		s.Stop()
		t.Fatal("Start reports success despite occupied TCP port")
	}
}
