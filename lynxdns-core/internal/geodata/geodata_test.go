package geodata

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadAndMatchData(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	for name, data := range map[string]string{"geosite.txt": "# fixture for text format\n@cn\n.example.test\n", "ad.txt": "!comment\n||ads.test^\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.LoadGeosite(filepath.Join(dir, "geosite.txt")); err != nil {
		t.Fatal(err)
	}
	if m.MatchedGeosite("a.example.test", []string{"cn"}) != "cn" || m.MatchedGeosite("badexample.test", []string{"cn"}) != "" {
		t.Fatal("geosite boundary")
	}
	if err := m.LoadAdFilter(filepath.Join(dir, "ad.txt")); err != nil {
		t.Fatal(err)
	}
	if m.MatchedAdFilter("a.ads.test") != "||ads.test^" || m.MatchedAdFilter("badads.test") != "" {
		t.Fatal("ad filter boundary")
	}
	if !m.GetGeositeStatus().Loaded || m.GetAdFilterStatus().RuleCount == 0 {
		t.Fatal("load status")
	}
}

func TestAdFilterReportsUniqueRulesAndFileTime(t *testing.T) {
	m := NewManager(t.TempDir())
	data := []byte("||ADS.example.test^\n||ads.example.test^\nads.example.test\nplain.example.test\n@@||skip.example.test^\n")
	path := m.AdFilterPath()
	stamp := time.Now().Truncate(time.Second).Add(-24 * time.Hour)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadAll(); err != nil {
		t.Fatal(err)
	}
	s := m.GetAdFilterStatus()
	if !s.Loaded || s.RuleCount != 4 || !s.LastUpdate.Equal(stamp) || s.SizeBytes != int64(len(data)) {
		t.Fatalf("incorrect filter metadata: %+v", s)
	}
}

func TestGeoStatusUsesFileTimeAfterStartup(t *testing.T) {
	dir := t.TempDir()
	stamp := time.Date(2026, time.January, 20, 4, 0, 0, 0, time.UTC)
	for name, data := range map[string]string{
		"geosite.dat": "@cn\n.example.test\n",
		"geoip.dat":   "CN\n192.0.2.0/24\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(dir)
	if err := m.LoadAll(); err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]GeoStatus{"geosite": m.GetGeositeStatus(), "geoip": m.GetGeoipStatus()} {
		if !status.Loaded || !status.LastUpdate.Equal(stamp) {
			t.Errorf("%s: expected file modification time %v, got %+v", name, stamp, status)
		}
	}
	if history := m.GetHistory(0); len(history) != 0 {
		t.Fatalf("loading existing Geo files produced update history: %+v", history)
	}
}

func TestGeoUpdateHistoryPersistsRecentEntries(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	first := time.Date(2026, time.January, 20, 4, 0, 0, 0, time.UTC)
	for i := 0; i < maxHistoryEntries+2; i++ {
		m.AddHistory(UpdateHistoryEntry{Target: "geosite", Trigger: "scheduled", Status: "success", Timestamp: first.Add(time.Duration(i) * time.Hour)})
	}

	restarted := NewManager(dir)
	history := restarted.GetHistory(0)
	if len(history) != maxHistoryEntries || !history[0].Timestamp.Equal(first.Add(2*time.Hour)) {
		t.Fatalf("expected the last %d Geo updates, got %d: %+v", maxHistoryEntries, len(history), history)
	}
	latest := restarted.GetHistory(1)
	if len(latest) != 1 || latest[0].Trigger != "scheduled" || !latest[0].Timestamp.Equal(first.Add(time.Duration(maxHistoryEntries+1)*time.Hour)) {
		t.Fatalf("unexpected latest update after restart: %+v", latest)
	}
}

func TestGeoipStatusSurvivesInvalidReload(t *testing.T) {
	m := NewManager(t.TempDir())
	path := m.GeoipPath()
	data := []byte("CN\n192.0.2.0/24\n2001:db8::/32\nUS\n198.51.100.0/24\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeoip(path); err != nil {
		t.Fatal(err)
	}
	status := m.GetGeoipStatus()
	if !status.Loaded || status.CategoriesCount != 2 || status.EntriesCount != 3 || status.SizeBytes != int64(len(data)) {
		t.Fatalf("unexpected GeoIP status: %+v", status)
	}
	if err := os.WriteFile(path, []byte("CN\n192.0.2.0/33\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeoip(path); err == nil {
		t.Fatal("invalid CIDR was accepted")
	}
	if current := m.GetGeoipStatus(); current != status {
		t.Fatalf("failed load changed GeoIP status: %+v", current)
	}
}
