package geodata

import (
	"os"
	"path/filepath"
	"testing"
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
	if !m.MatchGeosite("a.example.test", []string{"cn"}) || m.MatchGeosite("badexample.test", []string{"cn"}) {
		t.Fatal("geosite boundary")
	}
	if err := m.LoadAdFilter(filepath.Join(dir, "ad.txt")); err != nil {
		t.Fatal(err)
	}
	if !m.MatchAdFilter("a.ads.test") || m.MatchAdFilter("badads.test") {
		t.Fatal("ad filter boundary")
	}
	if !m.GetGeositeStatus().Loaded || m.GetAdFilterStatus().RuleCount == 0 {
		t.Fatal("load status")
	}
}
