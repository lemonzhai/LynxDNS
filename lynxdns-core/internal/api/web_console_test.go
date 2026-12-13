package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

func TestIndependentSessionsAndConfigurationBoundary(t *testing.T) {
	dir := t.TempDir()
	m := config.NewManager(filepath.Join(dir, "config.yaml"))
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	w := NewWebServer(NewServer(m, nil, nil, nil, nil, nil, nil, "1.2.3", nil), dir, NewMetrics())
	const pass = "short"
	const observerPass = "only-observer-fixture"
	const origin = "http://127.0.0.1:8088"
	if err := SaveConsolePassword(dir, pass); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "line\nbreak", "nul\x00byte", strings.Repeat("x", 129)} {
		if err := SaveConsolePassword(dir, invalid); err == nil {
			t.Fatalf("accepted an invalid credential: %q", invalid)
		}
	}
	requests := w.Handler(m.Get().Web)
	send := func(method, path, body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:8088/web/api/v1"+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.Header.Set("X-LynxDNS-Request", "1")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		requests.ServeHTTP(out, r)
		return out
	}
	if r := send("GET", "/config", "", "", nil); r.Code != 401 {
		t.Fatalf("unauthenticated: %d", r.Code)
	}
	rootLogin := `{"username":"root","password":"` + pass + `"}`
	observerLogin := `{"username":"observer","password":"` + observerPass + `"}`
	if r := send("POST", "/login", rootLogin, "http://wrong.example", nil); r.Code != 403 {
		t.Fatalf("cross origin: %d", r.Code)
	}
	if r := send("POST", "/login", observerLogin, origin, nil); r.Code != 401 {
		t.Fatalf("unconfigured observer: %d", r.Code)
	}
	if err := SaveConsoleCredential(dir, observerPass, true); err != nil {
		t.Fatal(err)
	}
	for _, credentials := range []string{
		`{"username":"other","password":"` + pass + `"}`,
		`{"username":"observer","password":"` + pass + `"}`,
		`{"username":"root","password":"` + observerPass + `"}`,
	} {
		if r := send("POST", "/login", credentials, origin, nil); r.Code != 401 {
			t.Fatalf("invalid credentials: %d", r.Code)
		}
	}
	if r := send("POST", "/login", strings.TrimSuffix(observerLogin, "}")+`,"observer":false}`, origin, nil); r.Code != 400 {
		t.Fatalf("client-supplied role accepted: %d", r.Code)
	}
	readOnly := send("POST", "/login", observerLogin, origin, nil)
	if readOnly.Code != 200 {
		t.Fatalf("observer login: %d %s", readOnly.Code, readOnly.Body)
	}
	observerCookie := readOnly.Result().Cookies()[0]
	if r := send("GET", "/session", "", "", observerCookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"observer":true`) {
		t.Fatalf("observer session: %d %s", r.Code, r.Body)
	}
	if r := send("PATCH", "/config", `{"dns":{"default":"remote"}}`, origin, observerCookie); r.Code != 403 {
		t.Fatalf("observer write accepted: %d", r.Code)
	}
	if r := send("POST", "/dns/lookup", `{"domain":"admin.test","trace":true,"client_id":"diagnostic"}`, origin, observerCookie); r.Code != 403 {
		t.Fatalf("observer simulated DNS client: %d", r.Code)
	}
	login := send("POST", "/login", rootLogin, origin, nil)
	if login.Code != 200 {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("weak cookie")
	}
	configOut := send("GET", "/config", "", "", cookie)
	if configOut.Code != 200 || strings.Contains(configOut.Body.String(), m.Get().API.Secret) {
		t.Fatal("config leak")
	}
	if r := send("PATCH", "/config", `{"server":{"enabled":false}}`, "http://127.0.0.1:8088", cookie); r.Code != 400 {
		t.Fatalf("platform update accepted: %d", r.Code)
	}
	if r := send("PATCH", "/config", `{"dns":{"default":"remote"}}`, "", cookie); r.Code != 403 {
		t.Fatalf("missing origin: %d", r.Code)
	}
	if r := send("PATCH", "/config", `{"dns":{"default":"remote"}}`, "http://127.0.0.1:8088", cookie); r.Code != 200 {
		t.Fatalf("DNS update rejected: %s", r.Body.String())
	}
	loaded, err := config.ReadValidated(filepath.Join(dir, "config.yaml"))
	if err != nil || loaded.DNS.Default != "remote" {
		t.Fatal("configuration not persisted")
	}
	_ = send("POST", "/logout", "", "http://127.0.0.1:8088", cookie)
	if r := send("GET", "/config", "", "", cookie); r.Code != 401 {
		t.Fatal("session not revoked")
	}
}
func TestMetricsDistinguishZeroFromMissingAndMergeHistograms(t *testing.T) {
	m := &Metrics{start: 120}
	m.RecordQuery(time.Unix(150, 0), resolver.ResolutionSample{Elapsed: 2 * time.Millisecond, Cached: true}, true, "", "")
	m.RecordQuery(time.Unix(155, 0), resolver.ResolutionSample{Elapsed: 10 * time.Millisecond, Timeout: true}, false, "", "")
	points := m.points(time.Unix(180, 0), 3600)
	last := points[len(points)-1]
	if last.Time != 150000 || last.QueryRate != 2.0/30 || *last.P95 != 16 || *last.TimeoutRate != 50 || *last.CacheRate != 50 {
		t.Fatalf("unexpected aggregate: %+v", last)
	}
	if points[len(points)-2] == nil || points[len(points)-2].QueryRate != 0 || points[len(points)-2].SuccessRate != nil {
		t.Fatal("idle bucket not distinguished")
	}
	if points[len(points)-3] != nil {
		t.Fatal("pre-start bucket was filled")
	}
}
func TestTailLogAppliesCutoff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	cutoff := time.Date(2025, 8, 13, 12, 0, 1, 0, time.Local)
	current := cutoff.UTC().Add(250 * time.Millisecond)
	legacy := cutoff.Add(time.Second)
	content := "[2025-08-13 12:00:00] INFO earlier legacy entry\n" +
		"[" + cutoff.UTC().Add(-time.Millisecond).Format(time.RFC3339Nano) + "] INFO earlier current entry\n" +
		"invalid\n" +
		"[" + current.Format(time.RFC3339Nano) + "] INFO LynxDNS started successfully\n" +
		"[" + current.Format(time.RFC3339Nano) + "] INFO 默认  query.fixture.example → 192.0.2.42  2ms\n" +
		"[" + legacy.Format("2006-01-02 15:04:05") + "] WARN later legacy entry\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := tailLog(path, cutoff)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	if !rows[0].Timestamp.Equal(current) || rows[0].Level != "INFO" || rows[0].Message != "LynxDNS started successfully" {
		t.Errorf("current log row: %+v", rows[0])
	}
	if !rows[1].Timestamp.Equal(legacy) || rows[1].Level != "WARN" || rows[1].Message != "later legacy entry" {
		t.Errorf("legacy log row: %+v", rows[1])
	}
	if _, err = json.Marshal(rows); err != nil {
		t.Fatal(err)
	}
}

func TestManagementHTTPHostAndOrigin(t *testing.T) {
	for _, tc := range []struct {
		addr, url, origin string
		allowed           bool
	}{
		{"172.16.1.254", "http://172.16.1.254:8088/", "", true},
		{"172.16.1.254", "http://172.16.1.254:8088/", "http://172.16.1.254:8088", true},
		{"172.16.1.254", "http://172.16.1.254:8088/", "http://different.example:8088", false},
		{"172.16.1.254", "http://different.example:8088/", "", false},
		{"172.16.1.254", "http://different.example:8088/", "http://different.example:8088", false},
		{"fd00::1", "http://[fd00:0::1]:8088/", "", true},
	} {
		method := http.MethodGet
		if tc.origin != "" {
			method = http.MethodPost
		}
		r := httptest.NewRequest(method, tc.url, nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-LynxDNS-Request", "1")
		if got := validWebRequest(r, config.WebConfig{Addr: tc.addr, Port: 8088}); got != tc.allowed {
			t.Errorf("%s %s with origin %q: allowed=%v, want %v", method, tc.url, tc.origin, got, tc.allowed)
		}
	}
}

func TestConsoleInitialPassword(t *testing.T) {
	dir := t.TempDir()
	m := config.NewManager(filepath.Join(dir, "config.yaml"))
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	w := NewWebServer(NewServer(m, nil, nil, nil, nil, nil, nil, "1.2.3", nil), dir, NewMetrics())
	local := w.Handler(config.WebConfig{Addr: "127.0.0.1"})
	bridge := w.handler(config.WebConfig{Addr: "127.0.0.1"}, true)
	lan := w.Handler(config.WebConfig{Addr: "192.168.1.1"})
	send := func(h http.Handler, host, peer, method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+host+"/web/api/v1"+path, strings.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-LynxDNS-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s %s: want %d, got %d: %s", method, path, status, out.Code, out.Body)
		}
		return out
	}
	const initial = `{"username":"root","password":"admin"}`
	const localPeer = "127.0.0.1:31337"
	const remotePeer = "192.168.1.2:31337"
	if ConsolePasswordState(dir) != "initial" {
		t.Fatal("new installation should allow provisioning")
	}
	send(lan, "192.168.1.1", remotePeer, "POST", "/login", initial, nil, 428)
	send(local, "127.0.0.1", remotePeer, "POST", "/login", initial, nil, 428)
	send(local, "127.0.0.1", localPeer, "POST", "/login", `{"username":"observer","password":"admin"}`, nil, 401)
	localCookie := send(local, "127.0.0.1", localPeer, "POST", "/login", initial, nil, 200).Result().Cookies()[0]
	cookie := send(bridge, "localhost", "@", "POST", "/login", initial, nil, 200).Result().Cookies()[0]
	state := send(bridge, "localhost", "@", "GET", "/session", "", cookie, 200)
	if !strings.Contains(state.Body.String(), `"password_change_required":true`) || !strings.Contains(state.Body.String(), `"recently_verified":false`) {
		t.Fatal(state.Body.String())
	}
	send(bridge, "localhost", "@", "GET", "/config", "", cookie, 403)
	send(bridge, "localhost", "@", "POST", "/reauth", `{"password":"admin"}`, cookie, 403)
	send(bridge, "localhost", "@", "POST", "/initial-password", `{"password":""}`, cookie, 400)
	send(lan, "192.168.1.1", remotePeer, "POST", "/initial-password", `{"password":"admin"}`, cookie, 401)
	send(bridge, "localhost", "@", "POST", "/initial-password", `{"password":"admin"}`, cookie, 200)
	if ConsolePasswordState(dir) != "configured" {
		t.Fatal("credential not saved")
	}
	send(local, "127.0.0.1", localPeer, "GET", "/session", "", localCookie, 401)
	send(bridge, "localhost", "@", "GET", "/session", "", cookie, 401)
	regular := send(lan, "192.168.1.1", remotePeer, "POST", "/login", initial, nil, 200).Result().Cookies()[0]
	send(lan, "192.168.1.1", remotePeer, "GET", "/config", "", regular, 200)
	send(lan, "192.168.1.1", remotePeer, "POST", "/initial-password", `{"password":"replacement-password"}`, regular, 403)
	send(bridge, "localhost", "@", "POST", "/initial-password", `{"password":"replacement-password"}`, regular, 401)
	if err := os.WriteFile(filepath.Join(dir, "credential.json"), []byte(`{"salt":"invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if ConsolePasswordState(dir) != "unavailable" {
		t.Fatal("damaged credentials must not permit provisioning")
	}
	send(bridge, "localhost", "@", "POST", "/login", initial, nil, 503)
}

func TestHTTPSCookieDoesNotBlockHTTPLogin(t *testing.T) {
	dir := t.TempDir()
	m := config.NewManager(filepath.Join(dir, "config.yaml"))
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := SaveConsolePassword(dir, "password"); err != nil {
		t.Fatal(err)
	}
	w := NewWebServer(NewServer(m, nil, nil, nil, nil, nil, nil, "1.2.3", nil), dir, NewMetrics())
	const host = "192.168.1.1:8088"
	send := func(protocol, method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		origin := protocol + "://" + host
		cfg := config.WebConfig{Addr: "192.168.1.1", Port: 8088}
		if protocol == "https" {
			cfg.TLSCert = "fixture.pem"
		}
		req := httptest.NewRequest(method, origin+"/web/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-LynxDNS-Request", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		w.Handler(cfg).ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s %s %s: got %d, want %d: %s", protocol, method, path, out.Code, want, out.Body)
		}
		return out
	}
	const login = `{"username":"root","password":"password"}`
	https := send("https", "POST", "/login", login, nil, 200).Result().Cookies()[0]
	plain := send("http", "POST", "/login", login, nil, 200).Result().Cookies()[0]
	if !https.Secure || plain.Secure || https.Name != "lynxdns_console" || plain.Name == https.Name || !plain.HttpOnly || plain.SameSite != http.SameSiteStrictMode {
		t.Fatal("HTTP session can shadow HTTPS or has unexpected cookie attributes")
	}
	send("http", "GET", "/session", "", plain, 200)
	send("http", "GET", "/session", "", https, 401)
	renamed := *https
	renamed.Name = plain.Name
	send("http", "GET", "/session", "", &renamed, 401)
	expired := send("http", "POST", "/logout", "", plain, 200).Result().Cookies()[0]
	if expired.Name != plain.Name || expired.MaxAge >= 0 {
		t.Fatal("logout did not clear the active HTTP cookie")
	}
	send("http", "GET", "/session", "", plain, 401)
	send("https", "GET", "/session", "", https, 200)
}
