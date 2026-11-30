package updater

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/geodata"
)

func TestStartUpdatePublishesQueueAndTerminalStates(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/site" {
			close(started)
			<-release
			_, _ = w.Write([]byte("@cn\n.example.test\n"))
			return
		}
		_, _ = w.Write([]byte("||ads.test^\n"))
	}))
	defer s.Close()
	defer unblock.Do(func() { close(release) })
	m := geodata.NewManager(t.TempDir())
	u := New(m, false, "", s.URL+"/site", nil, "", nil, s.URL+"/ads", nil)
	if err := u.StartUpdate("all"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("GeoSite download did not start")
	}
	for _, key := range []string{"geoip", "ad_filter"} {
		if p := m.GetProgress(key); p == nil || p.Status != "pending" {
			t.Fatalf("%s is not queued: %+v", key, p)
		}
	}
	if err := u.StartUpdate("ad_filter"); !errors.Is(err, ErrUpdateInProgress) {
		t.Fatalf("update overlapped an active batch: %v", err)
	}
	unblock.Do(func() { close(release) })
	deadline := time.Now().Add(3 * time.Second)
	for m.GetProgress("ad_filter").Status != "completed" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for key, want := range map[string]string{"geosite": "completed", "geoip": "failed", "ad_filter": "completed"} {
		if p := m.GetProgress(key); p.Status != want {
			t.Fatalf("%s progress: %+v; want %s", key, p, want)
		}
	}
}
