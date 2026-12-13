package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"encoding/xml"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

func appleFixture(t *testing.T) *config.FullConfig {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.API.Secret = "fixture-secret-never-in-file"
	cfg.Server.Enabled = true
	dir := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := &x509.Certificate{SerialNumber: big.NewInt(5), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		DNSNames: []string{"dns.example.net", "*.dns.example.net"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, base, base, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	enc := &cfg.Server.Encrypted
	enc.ClientIDHost = "dns.example.net"
	enc.CertFile = filepath.Join(dir, "server.pem")
	enc.KeyFile = filepath.Join(dir, "key.pem")
	if err = os.WriteFile(enc.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(enc.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	enc.DoH = "0.0.0.0:8443"
	enc.DoT = "[::]:853"
	cfg.Advanced.FilterClients = []config.FilterClientConfig{{Name: "tablet", Label: "tablet"}}
	return cfg
}
func TestProfileValidationAndEscaping(t *testing.T) {
	cfg := appleFixture(t)
	input := profileRequest{Host: "dns.example.net", Protocol: "doh", SSID: "House <1> & 房间", Label: "tablet", Addresses: []string{"192.0.2.9", "2001:db8::9"}}
	v, err := makeProfile(cfg, input)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "LynxDNS-doh.mobileconfig" || v.Endpoint != "https://dns.example.net:8443/dns-query/tablet" || strings.Contains(v.Content, cfg.API.Secret) || strings.Contains(v.Content, "PRIVATE KEY") || strings.Contains(v.Content, cfg.Server.Encrypted.KeyFile) {
		t.Fatal("invalid DoH export or leaked credentials")
	}
	for _, want := range []string{"House &lt;1&gt; &amp; 房间", "<string>Disconnect</string>", "<string>Connect</string>", "<string>com.apple.dnsSettings.managed</string>", "<string>192.0.2.9</string>", "<string>2001:db8::9</string>"} {
		if !strings.Contains(v.Content, want) {
			t.Errorf("missing %s", want)
		}
	}
	decoder := xml.NewDecoder(strings.NewReader(v.Content))
	for {
		_, e := decoder.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	input.Protocol = "dot"
	input.All = true
	input.SSID = ""
	dot, e := makeProfile(cfg, input)
	if e != nil || dot.Endpoint != "tablet.dns.example.net" || strings.Contains(dot.Content, "SSIDMatch") || strings.Contains(dot.Content, "ServerURL") || !strings.Contains(dot.Content, "<string>TLS</string>") {
		t.Fatalf("bad DoT export %v", e)
	}
	for _, change := range []func(*profileRequest){
		func(x *profileRequest) { x.Protocol = "http" }, func(x *profileRequest) { x.Host = "other.example.net"; x.Label = "" },
		func(x *profileRequest) { x.SSID = "incompatible" }, func(x *profileRequest) { x.All = false },
		func(x *profileRequest) { x.SSID = string([]byte{0}); x.All = false },
		func(x *profileRequest) { x.Addresses = []string{"127.0.0.1"} }, func(x *profileRequest) { x.Label = "invalid/id" },
		func(x *profileRequest) { x.Label = "unknown" }, func(x *profileRequest) { x.Host = "dns.example.net:443" },
	} {
		bad := input
		change(&bad)
		if _, e := makeProfile(cfg, bad); e == nil {
			t.Errorf("should have rejected %+v", bad)
		}
	}
	cfg.Server.Encrypted.DoT = "0.0.0.0:8853"
	if _, e := makeProfile(cfg, input); e == nil {
		t.Error("accepted non-default DoT port")
	}
}
