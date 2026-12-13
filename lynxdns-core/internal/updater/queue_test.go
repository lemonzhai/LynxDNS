package updater

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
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
	history := m.GetHistory(0)
	if len(history) != 3 {
		t.Fatalf("expected one record per target, got %+v", history)
	}
	for _, entry := range history {
		if entry.Trigger != triggerManual {
			t.Errorf("expected manual trigger, got %+v", entry)
		}
	}
}

func TestGeoScheduleRecordsScheduledAttempts(t *testing.T) {
	m := geodata.NewManager(t.TempDir())
	u := New(m, true, "0 4 * * *", "", nil, "", nil, "", nil)
	job := u.cron.Entries()[0]
	due := time.Date(2026, time.January, 20, 4, 0, 0, 0, time.Local)
	if next := job.Schedule.Next(due.Add(-time.Minute)); !next.Equal(due) {
		t.Fatalf("scheduled update due at %v, want %v", next, due)
	}
	job.Job.Run()
	history := m.GetHistory(0)
	if len(history) != 2 {
		t.Fatalf("expected two scheduled Geo records, got %+v", history)
	}
	for i, target := range []string{"geosite", "geoip"} {
		entry := history[i]
		if entry.Target != target || entry.Trigger != triggerScheduled || entry.Status != "failed" {
			t.Errorf("expected a scheduled failure for %s, got %+v", target, entry)
		}
	}
}

func TestFilterScheduleRefreshesEnabledListsDuringGeoUpdate(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	ads, subscription := make(chan string, 2), make(chan string, 3)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/site":
			close(started)
			<-release
			_, _ = w.Write([]byte("@cn\n.example.test\n"))
		case "/builtin":
			ads <- r.URL.Path
			_, _ = w.Write([]byte("||builtin.test^\n"))
		default:
			subscription <- r.URL.Path
			_, _ = w.Write([]byte("||subscription.test^\n"))
		}
	}))
	defer s.Close()
	defer unblock.Do(func() { close(release) })
	m := geodata.NewManager(t.TempDir())
	store, err := filters.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.SetFilterLists(store)
	for _, source := range []filters.SourceInput{
		{Name: "block", URL: s.URL + "/block", Kind: filters.Block, Enabled: true},
		{Name: "allow", URL: s.URL + "/allow", Kind: filters.Allow, Enabled: true},
		{Name: "disabled", URL: s.URL + "/disabled", Kind: filters.Block},
	} {
		if _, err := store.Save("", source); err != nil {
			t.Fatal(err)
		}
	}
	u := New(m, false, "0 3 * * *", s.URL+"/site", nil, "", nil, s.URL+"/builtin", nil)
	u.ConfigureFilters(6, true)
	filterClock := u.filterCron
	u.Reconfigure(true, "0 4 * * *", s.URL+"/site", nil, "", nil, s.URL+"/builtin", nil)
	if u.filterCron != filterClock || len(u.filterCron.Entries()) != 1 || len(u.cron.Entries()) != 1 {
		t.Fatal("Geo configuration reset the filter scheduler")
	}
	at := time.Now().Truncate(time.Second)
	if got := filterClock.Entries()[0].Schedule.Next(at).Sub(at); got != 6*time.Hour {
		t.Fatalf("filter cadence = %v", got)
	}
	if err := u.StartUpdate("geo"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Geo update did not start")
	}
	if m.GetProgress("ad_filter") != nil {
		t.Fatal("Geo update queued the built-in blocklist")
	}
	filterClock.Entries()[0].Job.Run()
	select {
	case <-ads:
	case <-time.After(3 * time.Second):
		t.Fatal("built-in blocklist was blocked by the Geo update")
	}
	for _, want := range []string{"/block", "/allow"} {
		select {
		case got := <-subscription:
			if got != want {
				t.Fatalf("download %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("subscription %q did not update", want)
		}
	}
	unblock.Do(func() { close(release) })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if g, f := m.GetProgress("geoip"), m.GetProgress("ad_filter"); g != nil && g.Status == "failed" && f != nil && f.Status == "completed" {
			if rows := store.List(); !rows[0].Updating && !rows[1].Updating && rows[0].Count == 1 && rows[1].Count == 1 && rows[2].Count == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("updates did not finish with expected list counts")
}
