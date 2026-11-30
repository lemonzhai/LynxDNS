package api

import (
	"encoding/json"
	"github.com/lynxdns/lynxdns-core/internal/cache"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func testAPI(t *testing.T) *Server {
	t.Helper()
	cfg := config.NewManager(filepath.Join(t.TempDir(), "config.yaml"))
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	return NewServer(cfg, nil, rules.NewEngine(), nil, cache.New(8, false), nil, nil, "test", nil)
}
func request(s *Server, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, r)
	return w
}
func TestAPIAuthAndRedaction(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	for _, bad := range []string{"", "incorrect"} {
		if w := request(s, "GET", "/api/v1/version", "", bad); w.Code != http.StatusUnauthorized {
			t.Fatal("missing/wrong token accepted")
		}
	}
	if w := request(s, "GET", "/api/v1/version", "", token); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w := request(s, "GET", "/api/v1/config", "", token)
	if w.Code != 200 || strings.Contains(w.Body.String(), token) {
		t.Fatal("secret exposed")
	}
	if s.cfg.Get().API.Secret != token {
		t.Fatal("redaction changed live secret")
	}
}
func TestAPIRuleLifecycle(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	body := `{"type":"block","domain":"example.test"}`
	w := request(s, "POST", "/api/v1/rules", body, token)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/v1/rules", body, token); w.Code != 409 {
		t.Fatal("duplicate not rejected")
	}
	if w := request(s, "PUT", "/api/v1/rules/"+resp.Data.ID, `{"enabled":false}`, token); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if s.ruleEngine.Match("example.test").Matched {
		t.Fatal("disabled rule matched")
	}
	if w := request(s, "DELETE", "/api/v1/rules/"+resp.Data.ID, "", token); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if len(s.ruleEngine.List("", false)) != 0 {
		t.Fatal("rule retained")
	}
	if w := request(s, "POST", "/api/v1/rules", "{", token); w.Code != 400 {
		t.Fatal("invalid JSON accepted")
	}
}
