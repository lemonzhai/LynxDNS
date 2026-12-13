package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
)

func TestUnverifiedDNSLabelNeverAuthenticates(t *testing.T) {
	ctx := context.Background()
	e := &encryptedListeners{options: config.EncryptedDNSConfig{ClientIDHost: "dns.test"}, requests: make(chan struct{}, 1)}
	for _, test := range []struct{ sni, label, want string }{
		{"phone.dns.test", "", "phone"}, {"wrong.test", "", ""}, {"too.many.dns.test", "", ""},
		{"phone.dns.test", "tablet", "tablet"}, {"DNS.TEST", "", ""}, {"device.dns.test.example", "", ""},
	} {
		got := e.identity(ctx, &tls.ConnectionState{ServerName: test.sni}, test.label)
		if config.DNSLabel(got) != test.want || config.VerifiedClientID(got) != "" {
			t.Error(test)
		}
	}
	cert := &x509.Certificate{}
	cert.Subject.CommonName = "verified"
	got := e.identity(ctx, &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}, "unverified")
	if config.VerifiedClientID(got) != "verified" || config.DNSLabel(got) != "" {
		t.Fatal("label overrode verified identity")
	}
	msg := new(dns.Msg).SetQuestion("example.net.", dns.TypeA)
	data, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	label := ""
	e.handler = func(ctx context.Context, m *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		label = config.DNSLabel(ctx)
		return new(dns.Msg).SetReply(m)
	}
	for _, test := range []struct {
		path string
		code int
		want string
	}{
		{"/dns-query/tablet", 200, "tablet"}, {"/dns-query", 200, ""}, {"/dns-query/", 404, ""},
		{"/dns-query/abc/def", 404, ""}, {"/dns-query/%74ablet", 404, ""}, {"/dns-query/a.b", 404, ""},
	} {
		label = ""
		r := httptest.NewRequest(http.MethodPost, "https://dns.test"+test.path, bytes.NewReader(data))
		r.Header.Set("Content-Type", dnsMediaType)
		response := httptest.NewRecorder()
		e.serveHTTPS(response, r)
		if label != test.want || response.Code != test.code {
			t.Errorf("%s got %s %d", test.path, label, response.Code)
		}
	}
	e.options.ClientIDHost = ""
	if config.DNSLabel(e.identity(ctx, &tls.ConnectionState{ServerName: "phone.dns.test"}, "phone")) != "" {
		t.Fatal("DNS labels enabled by default")
	}
}

func TestDoTLabelDoesNotRequireMutualTLS(t *testing.T) {
	cert, key, roots := encryptedTestCertificate(t)
	e, err := prepareEncrypted(context.Background(), config.EncryptedDNSConfig{
		DoT: "127.0.0.1:0", CertFile: cert, KeyFile: key, ClientIDHost: "dns.example",
	}, func(ctx context.Context, request *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		reply := new(dns.Msg).SetReply(request)
		reply.Answer = []dns.RR{&dns.TXT{Hdr: dns.RR_Header{Name: request.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET}, Txt: []string{config.DNSLabel(ctx), config.VerifiedClientID(ctx)}}}
		return reply
	})
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	defer e.stop()
	c := &dns.Client{Net: "tcp-tls", Timeout: 3 * time.Second, TLSConfig: &tls.Config{RootCAs: roots, ServerName: "tablet.dns.example", MinVersion: tls.VersionTLS12}}
	msg, _, err := c.Exchange(new(dns.Msg).SetQuestion("example.test.", dns.TypeTXT), e.dot.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Answer[0].(*dns.TXT).Txt; len(got) != 2 || got[0] != "tablet" || got[1] != "" {
		t.Fatalf("unexpected identity: %v", got)
	}
}
