package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
)

func TestForwardedDNSPeerUsesTrustedProxyChain(t *testing.T) {
	e := encryptedListeners{proxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}
	for _, scenario := range []struct{ remote, chain, want string }{
		{"192.0.2.2:443", "198.51.100.2, 192.0.2.1", "198.51.100.2"},
		{"192.0.2.2:443", "203.0.113.1, 198.51.100.2, 192.0.2.1", "198.51.100.2"},
		{"198.51.100.2:443", "203.0.113.1", "198.51.100.2:443"},
		{"192.0.2.2:443", "invalid", "192.0.2.2:443"},
	} {
		req := httptest.NewRequest(http.MethodGet, "https://localhost/dns-query", nil)
		req.RemoteAddr = scenario.remote
		req.Header.Set("X-Forwarded-For", scenario.chain)
		if got := e.forwardedPeer(req).String(); got != scenario.want {
			t.Errorf("peer %s, chain %s, got %s want %s", scenario.remote, scenario.chain, got, scenario.want)
		}
	}
}

func TestDoTClientIdentityComesFromVerifiedCertificate(t *testing.T) {
	serverCert, serverKey, roots := encryptedTestCertificate(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	profile := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "family-phone"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	da, err := x509.CreateCertificate(rand.Reader, profile, profile, public, private)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "clients.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: da}), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := prepareEncrypted(context.Background(), config.EncryptedDNSConfig{
		DoT: "127.0.0.1:0", CertFile: serverCert, KeyFile: serverKey, ClientCAFile: ca,
	}, func(ctx context.Context, request *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		reply := new(dns.Msg).SetReply(request)
		reply.Answer = []dns.RR{&dns.TXT{Hdr: dns.RR_Header{Name: request.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET},
			Txt: []string{config.VerifiedClientID(ctx)}}}
		return reply
	})
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	defer e.stop()
	for _, want := range []string{"", "family-phone"} {
		client := &dns.Client{Net: "tcp-tls", Timeout: time.Second, TLSConfig: &tls.Config{RootCAs: roots}}
		if want != "" {
			client.TLSConfig.Certificates = []tls.Certificate{{Certificate: [][]byte{da}, PrivateKey: private}}
		}
		reply, _, err := client.Exchange(new(dns.Msg).SetQuestion("identity.test.", dns.TypeTXT), e.dot.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if len(reply.Answer) != 1 || reply.Answer[0].(*dns.TXT).Txt[0] != want {
			t.Fatalf("wanted verified ID %q: %s", want, reply)
		}
	}
}
