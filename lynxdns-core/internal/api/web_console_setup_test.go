package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

func TestConsoleSetupGrant(t *testing.T) {
	dir := t.TempDir()
	w := NewWebServer(nil, dir, nil)
	bridge := w.handler(config.WebConfig{Addr: "127.0.0.1"}, true)
	lan := w.Handler(config.WebConfig{Addr: "192.168.1.1"})
	send := func(h http.Handler, host, method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		endpoint := "http://" + host
		r := httptest.NewRequest(method, endpoint+"/web/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Origin", endpoint)
		r.Header.Set("X-LynxDNS-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s: expected %d, got %d: %s", path, status, out.Code, out.Body)
		}
		return out
	}
	issue := func() string {
		t.Helper()
		out := send(bridge, "localhost", "POST", "/setup-grant", "{}", nil, 200)
		var envelope struct{ Data struct{ Ticket string } }
		if err := json.Unmarshal(out.Body.Bytes(), &envelope); err != nil || len(envelope.Data.Ticket) != 64 {
			t.Fatalf("invalid grant response: %v", err)
		}
		return `{"ticket":"` + envelope.Data.Ticket + `"}`
	}
	send(lan, "192.168.1.1", "POST", "/setup-grant", "{}", nil, 404)
	send(bridge, "localhost", "POST", "/setup", "{}", nil, 404)
	send(lan, "192.168.1.1", "POST", "/login", `{"username":"root","password":"admin"}`, nil, 428)
	expired := issue()
	w.setupGrant.expires = time.Now().Add(-time.Second)
	send(lan, "192.168.1.1", "POST", "/setup", expired, nil, 403)
	stale, current := issue(), issue()
	send(lan, "192.168.1.1", "POST", "/setup", stale, nil, 403)
	cookie := send(lan, "192.168.1.1", "POST", "/setup", current, nil, 200).Result().Cookies()[0]
	send(lan, "192.168.1.1", "POST", "/setup", current, nil, 403)
	send(lan, "192.168.1.1", "GET", "/config", "", cookie, 403)
	state := send(lan, "192.168.1.1", "GET", "/session", "", cookie, 200)
	if !strings.Contains(state.Body.String(), `"password_change_required":true`) {
		t.Fatal(state.Body.String())
	}
	other := issue()
	send(lan, "192.168.1.1", "POST", "/initial-password", `{"password":"new password"}`, cookie, 200)
	send(lan, "192.168.1.1", "GET", "/session", "", cookie, 401)
	send(lan, "192.168.1.1", "POST", "/setup", other, nil, 403)
	send(bridge, "localhost", "POST", "/setup-grant", "{}", nil, 409)
	send(lan, "192.168.1.1", "POST", "/login", `{"username":"root","password":"new password"}`, nil, 200)
}
