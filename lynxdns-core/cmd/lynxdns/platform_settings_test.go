package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

func TestPlatformSettingsCanClearHTTPS(t *testing.T) {
	plan := []struct {
		name, web string
	}{
		{"explicit TLS", `{"addr":"172.16.1.254","port":8088,"tls_cert":"/etc/cert.pem","tls_key":"/etc/key.pem"}`},
		{"reverse proxy", `{"addr":"127.0.0.1","port":8088,"proxy_https":true}`},
	}
	for _, tc := range plan {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			apply := func(body string) {
				t.Helper()
				if err := offlineSettings("set", path, strings.NewReader(body)); err != nil {
					t.Fatal(err)
				}
			}
			apply(`{"server":{"enabled":true,"listen_addr":"127.0.0.1","listen_port":5354},"web":` + tc.web + `}`)
			before, err := config.ReadValidated(path)
			if err != nil {
				t.Fatal(err)
			}
			if before.Web.TLSCert == "" && !before.Web.ProxyHTTPS {
				t.Fatal("test must start with HTTPS enabled")
			}
			apply(`{"web":{"addr":"172.16.1.254","port":8088,"tls_cert":"","tls_key":"","proxy_https":false}}`)
			after, err := config.ReadValidated(path)
			if err != nil {
				t.Fatal(err)
			}
			if after.Web != (config.WebConfig{Addr: "172.16.1.254", Port: 8088}) {
				t.Fatalf("not configured for LAN HTTP: %+v", after.Web)
			}
			if !reflect.DeepEqual(before.Server, after.Server) || before.API != after.API {
				t.Fatal("DNS or internal API settings changed")
			}
		})
	}
}

func TestPlatformSettingsPortChangePreservesListener(t *testing.T) {
	cases := []string{
		`{"addr":"127.0.0.1","interface":"lan","port":8088}`,
		`{"addr":"127.0.0.1","port":8088,"proxy_https":true,"fixed_listener":true}`,
		`{"addr":"192.168.1.1","port":8088,"tls_cert":"/etc/cert.pem","tls_key":"/etc/key.pem","fixed_listener":true}`,
	}
	for _, web := range cases {
		path := filepath.Join(t.TempDir(), "config.yaml")
		apply := func(body string) error { return offlineSettings("set", path, strings.NewReader(body)) }
		if err := apply(`{"api":{"addr":"192.168.1.1","port":6335},"web":` + web + `}`); err != nil {
			t.Fatal(err)
		}
		want, err := config.ReadValidated(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := apply(`{"web_port":8090}`); err != nil {
			t.Fatal(err)
		}
		want.Web.Port = 8090
		if err := apply(`{"web_port":65536}`); err == nil {
			t.Fatal("invalid control console port was accepted")
		}
		got, err := config.ReadValidated(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.Web != want.Web || got.API != want.API || !reflect.DeepEqual(got.Server, want.Server) {
			t.Fatal("port-only update altered another listener setting")
		}
	}
}
