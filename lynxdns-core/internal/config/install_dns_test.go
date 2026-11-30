package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFillEmptyDNS(t *testing.T) {
	defaults := DefaultConfig().DNS
	domestic := []string{"tcp://192.0.2.4:53", "udp://192.0.2.1:53"}
	remote := []string{"tls://192.0.2.5:853", "https://example.test/dns-query"}
	bootstrap := []string{"udp://192.0.2.6:53", "udp://192.0.2.7:53"}
	const domesticYAML = "  domestic: [tcp://192.0.2.4:53, udp://192.0.2.1:53]\n"
	const remoteYAML = "  remote: [tls://192.0.2.5:853, https://example.test/dns-query]\n"
	const bootstrapYAML = "  bootstrap: [udp://192.0.2.6:53, udp://192.0.2.7:53]\n"
	for _, tc := range []struct {
		name, groups                string
		domestic, remote, bootstrap []string
	}{
		{"configured", domesticYAML + remoteYAML + bootstrapYAML, domestic, remote, bootstrap},
		{"empty domestic", "  domestic: []\n" + remoteYAML + bootstrapYAML, defaults.Domestic, remote, bootstrap},
		{"missing remote", domesticYAML + bootstrapYAML, domestic, defaults.Remote, bootstrap},
		{"null bootstrap", domesticYAML + remoteYAML + "  bootstrap: null\n", domestic, remote, defaults.Bootstrap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			raw := "# Preserve configured DNS during upgrades.\nserver:\n  listen_port: 5533\ndns:\n  default: remote\n" + tc.groups
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if err := FillEmptyDNS(path); err != nil {
				t.Fatal(err)
			}
			got, err := ReadValidated(path)
			if err != nil {
				t.Fatal(err)
			}
			want := DNSConfig{Domestic: tc.domestic, Remote: tc.remote, Bootstrap: tc.bootstrap, Default: "remote"}
			if !reflect.DeepEqual(want, got.DNS) || got.Server.ListenPort != 5533 {
				t.Fatalf("got DNS %+v and port %d; want %+v and port 5533", got.DNS, got.Server.ListenPort, want)
			}
			if tc.name == "configured" {
				written, err := os.ReadFile(path)
				if err != nil || string(written) != raw {
					t.Fatal("fully configured YAML was rewritten")
				}
			}
		})
	}
}
