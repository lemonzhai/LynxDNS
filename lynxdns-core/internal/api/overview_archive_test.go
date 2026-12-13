package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

func mustOpenArchive(t *testing.T, dir string, now time.Time) *OverviewArchive {
	t.Helper()
	a, err := openOverviewArchive(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOverviewRetainsTotalsAndRankingsAcrossRestart(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 30, 0, 0, time.UTC)
	old := now.Add(-49 * time.Hour)
	dir := t.TempDir()
	a := mustOpenArchive(t, dir, old)
	a.record(old, resolver.ResolutionSample{Elapsed: 40 * time.Millisecond, Action: resolver.ActionRuleBlock}, true, "old.example", "192.0.2.1:2345")
	a.record(now, resolver.ResolutionSample{Elapsed: 10 * time.Millisecond, Action: resolver.ActionCacheHit, Cached: true}, true, "New.Example.", "[2001:db8::1]:2345")
	if err := a.flush(now); err != nil {
		t.Fatal(err)
	}
	a = mustOpenArchive(t, dir, now)
	a.record(now.Add(time.Second), resolver.ResolutionSample{Elapsed: 20 * time.Millisecond, Action: resolver.ActionFailed, Timeout: true}, false, "new.example", "[2001:db8::1]:6789")
	s := a.snapshot(now.Add(time.Second))
	if s.RetentionDays != 7 || s.Totals.Queries != 3 || s.Actions[resolver.ActionRuleBlock] != 1 || s.Totals.P95 == nil || *s.Totals.P95 != 64 || *s.Totals.Avg != 70.0/3 {
		t.Fatalf("unexpected snapshot: %+v, totals: %+v", s, s.Totals)
	}
	if s.Clients[0] != (overviewRank{"2001:db8::1", 2}) || s.Domains[0] != (overviewRank{"new.example", 2}) || s.BlockedDomains[0] != (overviewRank{"old.example", 1}) {
		t.Fatalf("unexpected rankings: %+v %+v %+v", s.Clients, s.Domains, s.BlockedDomains)
	}
	var chartQueries uint64
	var chartRuleBlocks uint64
	for _, point := range s.Window.Points {
		if point != nil {
			chartQueries += point.Queries
			if point.Blocks == nil {
				t.Fatal("overview chart is missing per-bucket block counts")
			}
			chartRuleBlocks += point.Blocks.Rule
		}
	}
	if chartQueries != s.Totals.Queries || s.Window.To-s.Window.From < (7*24*time.Hour).Milliseconds() {
		t.Fatalf("overview chart doesn't cover the retained data: %d, %+v", chartQueries, s.Window)
	}
	if chartRuleBlocks != s.Actions[resolver.ActionRuleBlock] {
		t.Fatalf("overview chart rule blocks = %d, want %d", chartRuleBlocks, s.Actions[resolver.ActionRuleBlock])
	}
	oldPath := filepath.Join(dir, hourFile(overviewHourAt(old)))
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setRetention(1, now); err != nil {
		t.Fatal(err)
	}
	s = a.snapshot(now)
	if s.RetentionDays != 1 || s.Totals.Queries != 2 || len(s.BlockedDomains) != 0 || len(s.Clients) != 1 || s.Actions[resolver.ActionRuleBlock] != 0 {
		t.Fatalf("shortening didn't update every dimension: %+v", s)
	}
	if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired file still exists: %v", err)
	}
	if err := a.setRetention(90, now); err != nil {
		t.Fatal(err)
	}
	if err := a.flush(now); err != nil {
		t.Fatal(err)
	}
	// The cutoff protects against an old file reappearing, even after expansion.
	if err := os.WriteFile(oldPath, oldData, 0600); err != nil {
		t.Fatal(err)
	}
	s = mustOpenArchive(t, dir, now).snapshot(now)
	if s.RetentionDays != 90 || s.Totals.Queries != 2 || len(s.BlockedDomains) != 0 || len(s.Window.Points) > 180 {
		t.Fatalf("unexpected restored settings or archived data: %+v", s)
	}
}

func TestOverviewExpiresByHourAndBoundsRankings(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	a := mustOpenArchive(t, dir, at)
	if err := a.setRetention(0, at); err == nil {
		t.Fatal("invalid period was accepted")
	}
	if err := a.setRetention(1, at); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		a.record(at, resolver.ResolutionSample{Action: resolver.ActionAdBlock}, true, fmt.Sprintf("fixture-%04d.example", i), "192.0.2.1:9999")
	}
	s := a.snapshot(at)
	if s.Totals.Queries != 1000 || s.Actions[resolver.ActionAdBlock] != 1000 || !s.RankingsLimited || s.Clients[0].Count != 1000 || len(s.Domains) != 10 {
		t.Fatalf("rank limit affected totals or failed to signal: %+v", s)
	}
	if err := a.flush(at); err != nil {
		t.Fatal(err)
	}
	later := at.Add(25 * time.Hour)
	if err := a.flush(later); err != nil {
		t.Fatal(err)
	}
	if s := mustOpenArchive(t, dir, later).snapshot(later); s.Totals.Queries != 0 || len(s.Domains) != 0 {
		t.Fatalf("expired data survived: %+v", s)
	}
}

func TestOverviewFlushDoesNotDiscardConcurrentRecords(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	a := mustOpenArchive(t, dir, now)
	var writers sync.WaitGroup
	for i := 0; i < 4; i++ {
		writers.Go(func() {
			for j := 0; j < 200; j++ {
				a.record(now, resolver.ResolutionSample{Action: resolver.ActionDefault}, true, "example.test", "192.0.2.1:53")
			}
		})
	}
	for i := 0; i < 10; i++ {
		if err := a.flush(now); err != nil {
			t.Fatal(err)
		}
		_ = a.snapshot(now)
	}
	writers.Wait()
	if err := a.flush(now); err != nil {
		t.Fatal(err)
	}
	s := mustOpenArchive(t, dir, now).snapshot(now)
	if s.Totals.Queries != 800 || s.Clients[0].Count != 800 || s.Domains[0].Count != 800 {
		t.Fatalf("records lost during concurrent flush: %+v", s)
	}
}

func TestClearOverviewStartsFreshAndKeepsRetentionAcrossRestart(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 30, 33, 0, time.UTC)
	older := now.Add(-2 * time.Hour)
	dir := t.TempDir()
	metrics := &Metrics{start: older.Unix(), overview: mustOpenArchive(t, dir, older)}
	a := metrics.overview
	if err := a.setRetention(30, older); err != nil {
		t.Fatal(err)
	}
	blocked := resolver.ResolutionSample{Action: resolver.ActionAdBlock}
	metrics.RecordQuery(older, blocked, true, "older.test", "192.0.2.5:53")
	metrics.RecordQuery(now.Add(-time.Second), blocked, true, "in-this-hour.test", "192.0.2.5:53")
	if err := a.flush(now); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, hourFile(overviewHourAt(older)))
	currentPath := filepath.Join(dir, hourFile(overviewHourAt(now)))
	leftover, err := os.ReadFile(currentPath)
	if err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(dir, "untouched.txt")
	if err := os.WriteFile(otherFile, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := metrics.clearOverview(func() time.Time { return now }); err != nil {
		t.Fatal(err)
	}
	if s := a.snapshot(now); s.RetentionDays != 30 || s.Totals.Queries != 0 || len(s.Actions) != 0 ||
		len(s.Clients)+len(s.Domains)+len(s.BlockedDomains) != 0 {
		t.Fatalf("clear left data in the overview: %+v", s)
	}
	if queriesInTrend(metrics, now.Add(15*time.Second)) != 0 {
		t.Fatal("clear left samples in the short trend")
	}
	for _, path := range []string{oldPath, currentPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleared archive still exists at %s: %v", path, err)
		}
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("clear removed an unrelated file: %v", err)
	}

	// A process can exit after committing the generation and before deleting a file.
	if err := os.WriteFile(currentPath, leftover, 0600); err != nil {
		t.Fatal(err)
	}
	if s := mustOpenArchive(t, dir, now).snapshot(now); s.Totals.Queries != 0 || s.StorageProblem {
		t.Fatalf("a leftover file recovered cleared data: %+v", s)
	}
	metrics.RecordQuery(now.Add(-time.Millisecond), blocked, true, "delayed.test", "192.0.2.5:53")
	metrics.RecordQuery(now.Add(time.Second), resolver.ResolutionSample{Action: resolver.ActionDefault}, true, "fresh.test", "192.0.2.6:53")
	if queriesInTrend(metrics, now.Add(15*time.Second)) != 1 {
		t.Fatal("the short trend did not start with the new query")
	}
	if err := a.setRetention(7, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := a.flush(now.Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	s := mustOpenArchive(t, dir, now.Add(15*time.Second)).snapshot(now.Add(15 * time.Second))
	if s.Totals.Queries != 1 || s.RetentionDays != 7 || len(s.Domains) != 1 || s.Domains[0].Name != "fresh.test" || len(s.BlockedDomains) != 0 {
		t.Fatalf("restart did not keep exactly the new statistics: %+v", s)
	}
}

func TestClearOverviewDoesNotDropDataIfSettingsCannotBeSaved(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 30, 33, 0, time.UTC)
	dir := t.TempDir()
	metrics := &Metrics{start: now.Add(-time.Minute).Unix(), overview: mustOpenArchive(t, dir, now)}
	metrics.RecordQuery(now, resolver.ResolutionSample{}, true, "keep.test", "192.0.2.8:53")
	if err := os.Mkdir(metrics.overview.settingsPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := metrics.clearOverview(func() time.Time { return now.Add(time.Second) }); err == nil {
		t.Fatal("clear reported success without committing settings")
	}
	if metrics.overview.snapshot(now).Totals.Queries != 1 || queriesInTrend(metrics, now.Add(15*time.Second)) != 1 {
		t.Fatal("failed clear changed the existing statistics")
	}
}

func queriesInTrend(m *Metrics, now time.Time) uint64 {
	var count uint64
	for _, point := range m.points(now, 300) {
		if point != nil {
			count += point.Queries
		}
	}
	return count
}
