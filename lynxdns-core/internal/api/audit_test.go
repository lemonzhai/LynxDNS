//go:build audit

package api

import (
	"net/http/httptest"
	"testing"
)

func TestAuditWebSocketOrigin(t *testing.T) {
	r := httptest.NewRequest("GET", "http://router.test/api/v1/stream/logs", nil)
	r.Header.Set("Origin", "http://router.test.attacker.invalid")
	if upgrader.CheckOrigin(r) {
		t.Fatal("attacker origin sharing host prefix accepted")
	}
}
func TestAuditNegativePagination(t *testing.T) {
	s := testAPI(t)
	if w := request(s, "GET", "/api/v1/dns/cache?page=-1&page_size=20", "", s.cfg.Get().API.Secret); w.Code != 400 {
		t.Fatalf("invalid pagination returned %d; want 400", w.Code)
	}
}
func TestAuditRejectUnknownRuleType(t *testing.T) {
	s := testAPI(t)
	if w := request(s, "POST", "/api/v1/rules", `{"type":"invalid","domain":"example.test"}`, s.cfg.Get().API.Secret); w.Code != 400 {
		t.Fatalf("unknown rule type returned %d", w.Code)
	}
}
