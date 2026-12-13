package updater

import (
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadFailoverAndLoad(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("||ads.test^\n"))
	}))
	defer s.Close()
	m := geodata.NewManager(t.TempDir())
	u := New(m, false, "", "", nil, "", nil, s.URL+"/bad", []string{s.URL + "/good"})
	if err := u.UpdateAdFilter(); err != nil {
		t.Fatal(err)
	}
	if m.MatchedAdFilter("a.ads.test") != "||ads.test^" {
		t.Fatal("downloaded data not active")
	}
	if p := m.GetProgress("ad_filter"); p == nil || p.Status != "completed" || p.SourceIndex != 2 {
		t.Fatalf("bad progress: %+v", p)
	}
	if len(m.GetHistory(20)) != 2 {
		t.Fatal("missing failover history")
	}
	if u.UpdateTarget("invalid") == nil {
		t.Fatal("unknown target accepted")
	}
}
