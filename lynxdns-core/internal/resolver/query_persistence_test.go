package resolver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueryCheckpointRedactsAndClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "query-history.json")
	var r Resolver
	r.queryLogConfig.Store(queryLogCfg{privacy: "redacted", persist: true, retention: time.Hour})
	stop := r.StartQueryHistory(path)
	defer stop()
	r.recordQuery(QueryLog{Timestamp: time.Now().Add(-2 * time.Hour), Domain: "expired.example"})
	r.recordQuery(QueryLog{
		Timestamp: time.Now(), Domain: "private.example", ClientIP: "192.0.2.53", ServerUsed: "secret-upstream",
		MatchedRule: "private.example", Action: ActionAdBlock, ResultIPs: []string{"192.0.2.55"},
	})
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	segments, err := filepath.Glob(filepath.Join(path+".segments", "*.jsonl"))
	if err != nil || len(segments) != 1 {
		t.Fatalf("expected one segment, got %v (%v)", segments, err)
	}
	data, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, identifier := range []string{"private.example", "expired.example", "192.0.2.", "secret-upstream"} {
		if bytes.Contains(data, []byte(identifier)) {
			t.Fatalf("private identifier reached checkpoint: %s", identifier)
		}
	}
	stop()
	var restored Resolver
	restored.queryLogConfig.Store(queryLogCfg{privacy: "redacted", persist: true})
	done := restored.StartQueryHistory(path)
	defer done()
	rows := restored.GetQueryHistory(0, 10, QueryHistoryFilter{}).Entries
	if len(rows) != 1 || rows[0].Action != ActionAdBlock || rows[0].Domain != "" {
		t.Fatalf("unexpected restored rows: %+v", rows)
	}
	if err := restored.ClearQueryHistory(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(restored.GetRecentQueries(10)) != 0 {
		t.Fatalf("query history was not cleared: %v", err)
	}
	if _, err := os.Stat(segments[0]); !os.IsNotExist(err) {
		t.Fatalf("cleared segment remains: %v", err)
	}
}

func TestSegmentArchiveMigrationCursorAndInterruptedAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "query-history.json")
	now := time.Now().UTC()
	legacy, err := json.Marshal([]QueryLog{{Timestamp: now.Add(-48 * time.Hour), Domain: "legacy-new.test"}, {Timestamp: now.Add(-49 * time.Hour), Domain: "legacy-old.test"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	start := func() (*Resolver, func()) {
		r := new(Resolver)
		r.queryLogConfig.Store(queryLogCfg{persist: true})
		return r, r.StartQueryHistory(path)
	}
	r, stop := start()
	defer stop()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("legacy checkpoint retained: %v", err)
	}
	for i := 1; i <= QueryHistoryCapacity+200; i++ {
		name := fmt.Sprintf("row-%04d.test", i)
		if i%2 == 0 {
			name = "even." + name
		}
		stamp := now
		if i < 300 {
			stamp = now.Add(-24 * time.Hour)
		}
		r.recordQuery(QueryLog{Timestamp: stamp, Domain: name})
		if i%128 == 0 {
			if err := r.saveQueryHistory(); err != nil {
				t.Fatal(err)
			}
		}
	}
	stop()
	checkPages := func(r *Resolver) {
		t.Helper()
		var before uint64
		want := uint64(QueryHistoryCapacity + 202)
		for {
			page := r.GetQueryHistory(before, 37, QueryHistoryFilter{})
			for _, entry := range page.Entries {
				if entry.ID != want {
					t.Fatalf("got id %d, expected %d at cursor %d", entry.ID, want, before)
				}
				want--
			}
			before = page.NextBefore
			if before == 0 {
				break
			}
		}
		if want != 0 {
			t.Fatalf("%d archive entries missing", want)
		}
		page := r.GetQueryHistory(10, 3, QueryHistoryFilter{Domain: "even"})
		if len(page.Entries) != 3 || page.Entries[0].ID != 8 || page.Entries[2].ID != 4 {
			t.Fatalf("filtered archive page: %+v", page)
		}
	}
	checkPages(r)
	status := r.QueryArchiveStatus()
	if status.Segments < 3 || status.Dropped != 0 {
		t.Fatalf("rotation or loss: %+v", status)
	}
	files, err := filepath.Glob(filepath.Join(path+".segments", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	last, err := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = last.WriteString(`{"id":"123`); err != nil {
		t.Fatal(err)
	}
	if err = last.Close(); err != nil {
		t.Fatal(err)
	}
	restored, closeRestored := start()
	defer closeRestored()
	checkPages(restored)
	restored.recordQuery(QueryLog{Timestamp: now, Domain: "resumed.example"})
	if got := restored.GetQueryHistory(0, 1, QueryHistoryFilter{}).Entries; len(got) != 1 || got[0].ID != QueryHistoryCapacity+203 {
		t.Fatalf("cursor not resumed: %+v", got)
	}
}

func TestArchiveBackpressureAndDiskFailureKeepRecentRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	r := new(Resolver)
	r.queryLogConfig.Store(queryLogCfg{persist: true})
	stop := r.StartQueryHistory(path)
	defer stop()
	r.historyFile.mu.Lock() // Simulate a slow disk read or write.
	written := make(chan struct{})
	go func() {
		for i := 0; i < QueryHistoryCapacity+17; i++ {
			r.recordQuery(QueryLog{Timestamp: time.Now(), Domain: "slow.example"})
		}
		close(written)
	}()
	select {
	case <-written:
	case <-time.After(2 * time.Second):
		r.historyFile.mu.Unlock()
		t.Fatal("DNS query logger waited on disk lock")
	}
	r.historyFile.mu.Unlock()
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	if status := r.QueryArchiveStatus(); status.Dropped != 17 || status.WriteErrors != 0 {
		t.Fatalf("unexpected overwrite count: %+v", status)
	}
	if err := r.ClearQueryHistory(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".segments"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".segments", []byte("unwritable archive fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	r.recordQuery(QueryLog{Timestamp: time.Now(), Domain: "failure.example"})
	if err := r.saveQueryHistory(); err == nil {
		t.Fatal("disk failure not reported")
	}
	if recent := r.GetRecentQueries(1); len(recent) != 1 || recent[0].Domain != "failure.example" {
		t.Fatalf("disk failure affected recent queries: %+v", recent)
	}
	if status := r.QueryArchiveStatus(); status.Dropped != 18 || status.WriteErrors == 0 {
		t.Fatalf("disk drops missing: %+v", status)
	}
	if err := os.Remove(path + ".segments"); err != nil {
		t.Fatal(err)
	}
	r.recordQuery(QueryLog{Timestamp: time.Now(), Domain: "recovered.example"})
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	if status := r.QueryArchiveStatus(); status.Segments != 1 || status.Dropped != 18 {
		t.Fatalf("writer did not resume: %+v", status)
	}
}

func TestArchivePrunesSizeAgeAndOfflinePrivacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	r := new(Resolver)
	cfg := queryLogCfg{persist: true, sizeBytes: 1 << 20}
	r.queryLogConfig.Store(cfg)
	stop := r.StartQueryHistory(path)
	defer stop()
	now := time.Now().UTC()
	for i := 0; i < 40; i++ {
		r.recordQuery(QueryLog{Timestamp: now, Domain: strings.Repeat("a", 40000)})
	}
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	if s := r.QueryArchiveStatus(); s.Segments < 2 || s.Bytes > 1<<20 || s.Dropped != 0 {
		t.Fatalf("size budget violated: %+v", s)
	}
	r.recordQuery(QueryLog{Timestamp: now.Add(-time.Hour), Domain: "expire.example"})
	r.recordQuery(QueryLog{Timestamp: now, Domain: "keep.example"})
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	cfg.retention = time.Minute
	r.queryLogConfig.Store(cfg)
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	stop()
	files, _ := filepath.Glob(filepath.Join(path+".segments", "*.jsonl"))
	var found bool
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("expire.example")) {
			t.Fatal("expired row still on disk")
		}
		found = found || bytes.Contains(data, []byte("keep.example"))
	}
	if !found {
		t.Fatal("retention removed current row")
	}
	restored := new(Resolver)
	cfg.privacy = "redacted"
	restored.queryLogConfig.Store(cfg)
	closeRestored := restored.StartQueryHistory(path)
	defer closeRestored()
	if got := restored.GetQueryHistory(0, 100, QueryHistoryFilter{}); len(got.Entries) != 0 || got.Archive.Segments != 0 {
		t.Fatalf("offline privacy tightening exposed old records: %+v", got)
	}
}

func TestDamagedArchiveCanClearAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "query-history.json")
	dir := path + ".segments"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"00000000000000000001-redacted.jsonl", "00000000000000000010-full.jsonl", ".lynxdns-compaction-fixture"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("damaged\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := new(Resolver)
	r.queryLogConfig.Store(queryLogCfg{persist: true, privacy: "redacted"})
	stop := r.StartQueryHistory(path)
	defer stop()
	if r.QueryArchiveStatus().ReadErrors == 0 {
		t.Fatal("corrupt archive went unreported")
	}
	for _, name := range []string{"00000000000000000010-full.jsonl", ".lynxdns-compaction-fixture"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("offline privacy cleanup left %s: %v", name, err)
		}
	}
	if err := r.ClearQueryHistory(); err != nil {
		t.Fatal(err)
	}
	r.recordQuery(QueryLog{Timestamp: time.Now(), Domain: "private.example"})
	if err := r.saveQueryHistory(); err != nil {
		t.Fatal(err)
	}
	stop()
	restored := new(Resolver)
	restored.queryLogConfig.Store(queryLogCfg{persist: true, privacy: "redacted"})
	end := restored.StartQueryHistory(path)
	defer end()
	if page := restored.GetQueryHistory(0, 10, QueryHistoryFilter{}); len(page.Entries) != 1 || page.Entries[0].Domain != "" || page.Archive.ReadErrors != 0 {
		t.Fatalf("corrupt history survived clear or new data was lost: %+v", page)
	}
}
