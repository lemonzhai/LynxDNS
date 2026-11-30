package client

import (
	"context"
	"encoding/base64"
	"github.com/miekg/dns"
	"net"
	"testing"
	"time"
)

func localDNS(t *testing.T, delay time.Duration) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	s := &dns.Server{PacketConn: pc, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		time.Sleep(delay)
		r := new(dns.Msg).SetReply(m)
		rr, _ := dns.NewRR(m.Question[0].Name + " 60 IN A 192.0.2.10")
		r.Answer = []dns.RR{rr}
		w.WriteMsg(r)
	})}
	go s.ActivateAndServe()
	<-ready
	t.Cleanup(func() { s.Shutdown() })
	return "udp://" + pc.LocalAddr().String()
}
func TestUDPQueryAndUnknownUpstream(t *testing.T) {
	c := New(time.Second)
	a := localDNS(t, 0)
	c.AddUpstream(a)
	m := new(dns.Msg).SetQuestion("example.test.", dns.TypeA)
	r := c.Query(context.Background(), m, a)
	if r.Error != nil || len(r.Msg.Answer) != 1 {
		t.Fatalf("query failed: %+v", r)
	}
	if c.Query(context.Background(), m, "unknown").Error == nil {
		t.Fatal("unknown upstream accepted")
	}
}
func TestBase64URL(t *testing.T) {
	for n := 0; n < 100; n++ {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i * 37)
		}
		if dnsMsgToBase64URL(b) != base64.RawURLEncoding.EncodeToString(b) {
			t.Fatalf("length %d", n)
		}
	}
}
