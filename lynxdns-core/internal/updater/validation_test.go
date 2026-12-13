package updater

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/geodata"
)

func TestInvalidDownloadPreservesFileAndMatcher(t *testing.T) {
	m := geodata.NewManager(t.TempDir())
	if err := m.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	good := []byte("@cn\n.example.test\n")
	if err := os.WriteFile(m.GeositePath(), good, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeosite(m.GeositePath()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>bad gateway</html>")) }))
	defer server.Close()
	u := New(m, false, "", server.URL, nil, "", nil, "", nil)
	if err := u.UpdateGeosite(); err == nil {
		t.Fatal("invalid update accepted")
	}
	data, _ := os.ReadFile(m.GeositePath())
	if string(data) != string(good) || m.MatchedGeosite("www.example.test", []string{"cn"}) != "cn" {
		t.Fatal("invalid update replaced working data")
	}
}

func TestChangingBuiltinFilterSourceRejectsInFlightDownload(t *testing.T) {
	m := geodata.NewManager(t.TempDir())
	good := "||current.example^\n"
	if err := os.WriteFile(m.AdFilterPath(), []byte(good), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadAdFilter(m.AdFilterPath()); err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			close(started)
			<-resume
			w.Write([]byte("||discarded.example^\n"))
			return
		}
		w.Write([]byte("||new.example^\n"))
	}))
	defer srv.Close()
	defer release.Do(func() { close(resume) })
	u := New(m, false, "", "", nil, "", nil, srv.URL+"/old", nil)
	done := make(chan error, 1)
	go func() { done <- u.UpdateAdFilter() }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("configured source was not requested")
	}
	u.Reconfigure(false, "", "", nil, "", nil, srv.URL+"/new", nil)
	release.Do(func() { close(resume) })
	if err := <-done; !errors.Is(err, errAdSourceChanged) {
		t.Fatalf("superseded update: %v", err)
	}
	data, err := os.ReadFile(m.AdFilterPath())
	if err != nil || string(data) != good || m.MatchedAdFilter("current.example") == "" {
		t.Fatalf("superseded update replaced active rules: %q, %v", data, err)
	}
	if err := u.UpdateAdFilter(); err != nil {
		t.Fatal(err)
	}
	if m.MatchedAdFilter("new.example") == "" || m.MatchedAdFilter("current.example") != "" {
		t.Fatal("new source did not replace verified rules")
	}
}

func TestChangingGeoSourceRejectsInFlightDownload(t *testing.T) {
	for _, target := range []string{"geosite", "geoip"} {
		t.Run(target, func(t *testing.T) {
			m := geodata.NewManager(t.TempDir())
			path, old, update := m.GeositePath(), "@cn\n.old.test\n", "@cn\n.updated.test\n"
			if target == "geoip" {
				path, old, update = m.GeoipPath(), "CN\n192.0.2.0/24\n", "CN\n192.0.2.0/25\n"
			}
			if err := os.WriteFile(path, []byte(old), 0600); err != nil {
				t.Fatal(err)
			}
			if err := m.LoadAll(); err != nil {
				t.Fatal(err)
			}
			beforeSite, beforeIP := m.GetGeositeStatus(), m.GetGeoipStatus()
			started, resume := make(chan struct{}), make(chan struct{})
			var release sync.Once
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/stale" {
					close(started)
					<-resume
				}
				_, _ = w.Write([]byte(update))
			}))
			defer srv.Close()
			defer release.Do(func() { close(resume) })
			u := New(m, false, "", srv.URL+"/stale", nil, srv.URL+"/stale", nil, "", nil)
			done := make(chan error, 1)
			go func() { done <- u.UpdateTarget(target) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("download did not start")
			}
			u.Reconfigure(false, "", srv.URL+"/new", nil, srv.URL+"/new", nil, "", nil)
			release.Do(func() { close(resume) })
			if err := <-done; !errors.Is(err, errGeoSourceChanged) {
				t.Fatalf("superseded download: %v", err)
			}
			content, err := os.ReadFile(path)
			if err != nil || string(content) != old || beforeSite != m.GetGeositeStatus() || beforeIP != m.GetGeoipStatus() {
				t.Fatal("superseded update modified published data")
			}
			if err := u.UpdateTarget(target); err != nil {
				t.Fatal(err)
			}
			content, err = os.ReadFile(path)
			if err != nil || string(content) != update {
				t.Fatal("new file not published")
			}
			if target == "geosite" && m.MatchedGeosite("updated.test", []string{"cn"}) != "cn" {
				t.Fatal("new matcher not active")
			}
		})
	}
}
