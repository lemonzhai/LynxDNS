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

func TestAPIRuleBundleTransfer(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	const importPath, exportPath = "/api/v1/rules/import", "/api/v1/rules/export"
	const bundle = `{"version":1,"rules":[{"type":"redirect","domain":"first.test","target":"192.0.2.8","ttl":0,"enabled":true},{"type":"block","domain":"second.test","enabled":false}]}`
	if w := request(s, http.MethodPost, importPath, bundle, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated import: %d", w.Code)
	}
	if w := request(s, http.MethodGet, exportPath, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated export: %d", w.Code)
	}
	var imported struct{ Data rules.ImportResult }
	if w := request(s, http.MethodPost, importPath, bundle, token); w.Code != http.StatusOK ||
		json.Unmarshal(w.Body.Bytes(), &imported) != nil || imported.Data != (rules.ImportResult{Added: 2}) {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	var exported struct{ Data rules.RuleBundle }
	if w := request(s, http.MethodGet, exportPath, "", token); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &exported) != nil {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	if data := exported.Data; data.Version != rules.RuleBundleVersion || len(data.Rules) != 2 ||
		data.Rules[0].Domain != "first.test" || data.Rules[0].TTL == nil || *data.Rules[0].TTL != 0 ||
		data.Rules[1].Domain != "second.test" || data.Rules[1].Enabled == nil || *data.Rules[1].Enabled {
		t.Fatalf("exported data changed: %+v", data)
	}
	serialized, err := json.Marshal(exported.Data)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(s, http.MethodPost, importPath, string(serialized), token); w.Code != http.StatusOK ||
		json.Unmarshal(w.Body.Bytes(), &imported) != nil || imported.Data != (rules.ImportResult{Skipped: 2}) {
		t.Fatalf("repeat import: %d %s", w.Code, w.Body.String())
	}
	invalid := `{"version":1,"rules":[{"type":"allow","domain":"ready.test"},{"type":"redirect","domain":"wrong.test","target":"hostname.test"}]}`
	var failure struct{ Data rules.ImportRuleError }
	if w := request(s, http.MethodPost, importPath, invalid, token); w.Code != http.StatusBadRequest ||
		json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Data.Index != 2 || s.ruleEngine.Match("ready.test").Matched {
		t.Fatalf("invalid import: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{`{"version":2,"rules":[]}`, `{"version":1,"rules":null}`, bundle + ` {}`} {
		if w := request(s, http.MethodPost, importPath, body, token); w.Code != http.StatusBadRequest {
			t.Fatalf("accepted invalid bundle: %d %s", w.Code, w.Body.String())
		}
	}
	if w := request(s, http.MethodPost, importPath, bundle+strings.Repeat(" ", (1<<20)+1), token); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized import: %d %s", w.Code, w.Body.String())
	}
}

func TestAPIRuleCSVTransfer(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	const path = "/api/v1/rules/import?format=csv"
	const header = "域名模式,动作,目标,启用,TTL（秒）\r\n"
	const csv = header + "rewrite.test,重定向,192.0.2.17,启用,0\r\nads.test,拦截,,停用,\r\n"
	send := func(text string) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(csvRulesFile{CSV: text})
		if err != nil {
			t.Fatal(err)
		}
		return request(s, http.MethodPost, path, string(payload), token)
	}
	var result struct{ Data rules.ImportResult }
	if w := send(csv); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Data.Added != 2 {
		t.Fatalf("CSV import: %d %s", w.Code, w.Body.String())
	}
	var exported struct{ Data csvRulesFile }
	if w := request(s, http.MethodGet, "/api/v1/rules/export?format=csv&lang=zh-CN", "", token); w.Code != http.StatusOK ||
		json.Unmarshal(w.Body.Bytes(), &exported) != nil || exported.Data.CSV != "\uFEFF"+csv {
		t.Fatalf("CSV export: %d %s", w.Code, w.Body.String())
	}
	if w := send(exported.Data.CSV); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Data != (rules.ImportResult{Skipped: 2}) {
		t.Fatalf("CSV reimport: %d %s", w.Code, w.Body.String())
	}
	var failure struct{ Data rules.ImportRuleError }
	if w := send(header + "ready.test,放行,,启用,\r\nwrong.test,重定向,hostname.test,启用,\r\n"); w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Data.Line != 3 || s.ruleEngine.Match("ready.test").Matched {
		t.Fatalf("invalid CSV import: %d %s", w.Code, w.Body.String())
	}
}

func TestAPIRedirectTTLInheritance(t *testing.T) {
	s := testAPI(t)
	token := s.cfg.Get().API.Secret
	w := request(s, "POST", "/api/v1/rules", `{"type":"redirect","domain":"ttl.test","target":"192.0.2.1","ttl":0}`, token)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	match := s.ruleEngine.Match("ttl.test")
	if match.TTL == nil || *match.TTL != 0 {
		t.Fatalf("zero override was lost: %+v", match)
	}
	path := "/api/v1/rules/" + match.RuleID
	updates := []struct {
		body string
		want string
	}{
		{`{"target":"192.0.2.2"}`, "0"},
		{`{"ttl":2147483647}`, "2147483647"},
		{`{"ttl":null}`, ""},
		{`{"ttl":30}`, "30"},
		{`{"type":"allow"}`, ""},
	}
	for _, test := range updates {
		w := request(s, "PUT", path, test.body, token)
		var response struct {
			Data struct{ TTL json.RawMessage } `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || string(response.Data.TTL) != test.want {
			t.Fatalf("update %s: %d %s", test.body, w.Code, w.Body.String())
		}
	}
	for _, value := range []string{"-1", "1.5", "2147483648", `"30"`} {
		w := request(s, "PUT", path, `{"type":"redirect","target":"192.0.2.1","ttl":`+value+`}`, token)
		if w.Code != 400 || s.ruleEngine.Match("ttl.test").RuleType != rules.TypeAllow {
			t.Fatalf("invalid override %s: %d %s", value, w.Code, w.Body.String())
		}
	}
}
