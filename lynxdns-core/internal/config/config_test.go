package config

import (
	"path/filepath"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	m := NewManager(p)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	secret := m.Get().API.Secret
	if len(secret) != 64 {
		t.Fatal("secret not generated")
	}
	if err := m.Update(map[string]interface{}{"dns": map[string]interface{}{"default": "remote"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	n := NewManager(p)
	if err := n.Load(); err != nil {
		t.Fatal(err)
	}
	if n.Get().DNS.Default != "remote" || n.Get().API.Secret != secret {
		t.Fatal("round trip changed config")
	}
	cp := n.Get()
	cp.DNS.Domestic[0] = "changed"
	if n.Get().DNS.Domestic[0] == "changed" {
		t.Fatal("snapshot shares DNS slice")
	}
}

func TestConsoleListenConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name string
		web  WebConfig
		ok   bool
	}{
		{"default loopback HTTP", WebConfig{Addr: "127.0.0.1", Port: 8088}, true},
		{"private IPv4 HTTP", WebConfig{Addr: "172.16.1.254", Port: 8088}, true},
		{"private IPv6 HTTP", WebConfig{Addr: "fd00::1", Port: 8088}, true},
		{"IPv4 wildcard HTTP", WebConfig{Addr: "0.0.0.0", Port: 8088}, false},
		{"IPv6 wildcard HTTP", WebConfig{Addr: "::", Port: 8088}, false},
		{"public HTTP", WebConfig{Addr: "203.0.113.8", Port: 8088}, false},
		{"public HTTPS", WebConfig{Addr: "203.0.113.8", Port: 8088, TLSCert: "cert.pem", TLSKey: "key.pem"}, true},
		{"missing TLS key", WebConfig{Addr: "172.16.1.254", Port: 8088, TLSCert: "cert.pem"}, false},
		{"loopback HTTPS proxy", WebConfig{Addr: "127.0.0.1", Port: 8088, ProxyHTTPS: true}, true},
		{"non-loopback HTTPS proxy", WebConfig{Addr: "172.16.1.254", Port: 8088, ProxyHTTPS: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			c.API.Secret = "fixture-only-api-secret"
			c.Web = tc.web
			if err := Validate(c); (err == nil) != tc.ok {
				t.Fatalf("accepted=%v, want %v: %v", err == nil, tc.ok, err)
			}
		})
	}
}
