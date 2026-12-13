package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestAdGuardListenerMigrationKeepsCompatibleEndpointsAndCredentials(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{SerialNumber: big.NewInt(13), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	raw, err := x509.CreateCertificate(rand.Reader, leaf, leaf, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	encodedKey, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encodedKey})

	for _, fromFiles := range []bool{false, true} {
		base := t.TempDir()
		settings := map[string]any{"enabled": true, "port_https": 18443, "port_dns_over_tls": 18853, "port_dns_over_quic": 18853}
		if fromFiles {
			if err := os.WriteFile(filepath.Join(base, "source.crt"), cert, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(base, "source.key"), key, 0600); err != nil {
				t.Fatal(err)
			}
			settings["certificate_path"], settings["private_key_path"] = "source.crt", "source.key"
		} else {
			settings["certificate_chain"], settings["private_key"] = string(cert), string(key)
		}
		source, err := yaml.Marshal(map[string]any{"http": map[string]any{"address": "127.0.0.1:3000"}, "tls": settings,
			"dns": map[string]any{"bind_hosts": []string{"127.0.0.1"}, "port": 15353, "serve_http3": true, "upstream_dns": []string{"127.0.0.1:15553"}}})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := PreviewAdGuardWithListeners(bytes.NewReader(source), base)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(base, "new")
		path, err := plan.WriteNewProfile(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadValidated(path)
		if err != nil {
			t.Fatal(err)
		}
		e := got.Server.Encrypted
		if got.Server.ListenPort != 15353 || e.DoT != "127.0.0.1:18853" || e.DoQ != e.DoT || e.DoH != "127.0.0.1:18443" || e.DoH3 != e.DoH {
			t.Fatalf("wrong imported listeners: %+v", got.Server)
		}
		if fromFiles && e.KeyFile != filepath.Join(base, "source.key") || !fromFiles && e.KeyFile != filepath.Join(dir, "tls.key") {
			t.Fatal("unexpected certificate reference")
		}
		actual, err := os.ReadFile(e.KeyFile)
		if err != nil || !bytes.Equal(actual, key) {
			t.Fatal("key did not round-trip")
		}
		report, err := json.Marshal(plan)
		if err != nil || bytes.Contains(report, []byte("BEGIN PRIVATE KEY")) || bytes.Contains(report, []byte(base)) {
			t.Fatal("report exposed source material")
		}
	}
}

func TestAdGuardListenerMigrationFlagsNonEquivalentSettings(t *testing.T) {
	if _, err := PreviewAdGuardWithListeners(strings.NewReader("dns:\n  bind_hosts: ['::ffff:127.0.0.1']\n  port: 8088\n  upstream_dns: ['127.0.0.1:15553']\n"), t.TempDir()); err == nil {
		t.Fatal("accepted a mapped local address conflicting with the management listener")
	}
	source := "dns:\n  bind_hosts: [192.0.2.1]\n  port: 5353\n  upstream_dns: [127.0.0.1:15553]\n  allowed_clients: [192.0.2.10]\n"
	p, err := PreviewAdGuardWithListeners(strings.NewReader(source), t.TempDir())
	if err != nil || p.cfg.Server.Enabled || p.cfg.Server.ListenAddr != "192.0.2.1" {
		t.Fatalf("source access policy lost: %v", err)
	}
	if _, err := PreviewAdGuardWithListeners(strings.NewReader(source+"  serve_plain_dns: false\n"), t.TempDir()); err == nil {
		t.Fatal("accepted encrypted-only profile")
	}
	if _, err := PreviewAdGuardWithListeners(strings.NewReader(source+"tls:\n  enabled: true\n  strict_sni_check: true\n"), t.TempDir()); err == nil {
		t.Fatal("accepted unsupported SNI policy")
	}
	httpsOnly := source + "tls:\n  enabled: true\n  port_dns_over_tls: 0\n  port_dns_over_quic: 0\nhttp:\n  address: 127.0.0.1:3000\n  doh:\n    routes: "
	for _, empty := range []string{"[]", "null"} {
		noDoH, err := PreviewAdGuardWithListeners(strings.NewReader(httpsOnly+empty+"\n"), t.TempDir())
		if err != nil || noDoH.cfg.Server.Encrypted.DoH != "" || noDoH.cfg.Server.Encrypted.DoH3 != "" {
			t.Fatalf("DoH routes %s must leave DoH disabled: %v", empty, err)
		}
	}
	if _, err := PreviewAdGuardWithListeners(strings.NewReader(httpsOnly+"['POST /dns-query']\n"), t.TempDir()); err == nil {
		t.Fatal("DoH method restriction lost during import")
	}
}
