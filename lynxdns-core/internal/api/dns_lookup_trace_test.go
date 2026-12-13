package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"github.com/lynxdns/lynxdns-core/internal/resolver"
	"github.com/lynxdns/lynxdns-core/internal/rules"
)

func TestDiagnosticAPIRejectsInvalidIdentityAndRedactsUpstreamFailures(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	const path = "/api/v1/dns/lookup"
	if w := request(s, http.MethodPost, path, `{"domain":"test.example","trace":true}`, ""); w.Code != 401 {
		t.Fatal("unauthenticated trace accepted")
	}
	for _, invalid := range []string{`"client_id":"Not A Valid ID"`, `"client_ip":"192.0.2.0/24"`, `"client_ip":"192.0.2.2:345"`} {
		if w := request(s, http.MethodPost, path, `{"domain":"test.example","trace":true,`+invalid+`}`, token); w.Code != 400 {
			t.Fatalf("invalid identity accepted: %s", w.Body)
		}
	}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private-failure-body", http.StatusUnauthorized)
	}))
	defer peer.Close()
	cfg := s.cfg.Get()
	cfg.DNS.Domestic = []string{strings.Replace(peer.URL, "http:", "https:", 1) + "/private-path?key=private-token"}
	cfg.DNS.Default = "domestic"
	cfg.DNS.Remote = nil
	cfg.DNS.Bootstrap = nil
	cfg.Advanced.LeakProtection.Enabled = false
	s.resolver = resolver.New(cfg, client.New(time.Second), cache.New(4, false), rules.NewEngine(), geodata.NewManager(t.TempDir()))
	const body = `{"domain":"test.example","trace":true,"client_id":"test-client"}`
	w := request(s, http.MethodPost, path, body, token)
	var result struct{ Data resolver.LookupResult }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	trace := result.Data.Trace
	if w.Code != 200 || result.Data.Action != resolver.ActionFailed || result.Data.Rcode != "SERVFAIL" || trace == nil || trace.Error != "upstream_failed" ||
		len(trace.Attempts) != 1 || trace.Attempts[0].Status != "failed" || trace.Client.ClientID != "test-client" || strings.Contains(w.Body.String(), "private-") {
		t.Fatalf("wrong error trace: %d %s", w.Code, w.Body)
	}
	w = request(s, http.MethodPost, path, `{"domain":"test.example"}`, token)
	if w.Code != 500 || strings.Contains(w.Body.String(), "private-") {
		t.Fatalf("unexpected legacy lookup failure: %d %s", w.Code, w.Body)
	}
}
