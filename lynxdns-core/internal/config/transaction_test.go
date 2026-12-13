package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCacheTTLPolicySurvivesEditsAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("advanced:\n  cache:\n    size: 8192\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(path)
	reload := func() CacheConfig {
		t.Helper()
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		return m.Get().Advanced.Cache
	}
	update := func(cache map[string]any) {
		t.Helper()
		if err := m.Update(map[string]any{"advanced": map[string]any{"cache": cache}}); err != nil {
			t.Fatal(err)
		}
	}
	if c := reload(); c.ClientTTLMax != nil || c.RedirectTTL != 60 || c.Size != 8192 {
		t.Fatalf("legacy defaults: %+v", c)
	}
	update(map[string]any{"client_ttl_max": 0, "redirect_ttl": 0})
	update(map[string]any{"size": 16384})
	c := reload()
	if c.ClientTTLMax == nil || *c.ClientTTLMax != 0 || c.RedirectTTL != 0 || c.Size != 16384 {
		t.Fatalf("explicit zeros after reload: %+v", c)
	}
	*c.ClientTTLMax = 300
	if *m.Get().Advanced.Cache.ClientTTLMax != 0 {
		t.Fatal("Get exposed a mutable TTL pointer")
	}
	update(map[string]any{"redirect_ttl": float64(2147483647)})
	update(map[string]any{"client_ttl_max": nil})
	if c := reload(); c.ClientTTLMax != nil || c.RedirectTTL != 2147483647 {
		t.Fatalf("cleared client limit and retained redirect setting: %+v", c)
	}
}

func TestCacheTTLRejectsInvalidValues(t *testing.T) {
	m := NewManager(filepath.Join(t.TempDir(), "config.yaml"))
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"client_ttl_max", "redirect_ttl"} {
		invalid := []any{-1, 1.5, int64(2147483648), "60", true}
		if field == "redirect_ttl" {
			invalid = append(invalid, nil)
		}
		for _, value := range invalid {
			t.Run(fmt.Sprintf("%s_%v", field, value), func(t *testing.T) {
				err := m.Update(map[string]any{"advanced": map[string]any{"cache": map[string]any{field: value}}})
				if err == nil {
					t.Fatalf("accepted %v (%T)", value, value)
				}
				if c := m.Get().Advanced.Cache; c.ClientTTLMax != nil || c.RedirectTTL != 60 {
					t.Fatalf("failed edit changed configuration: %+v", c)
				}
			})
		}
	}
	if _, err := readValidated([]byte("advanced:\n  cache:\n    redirect_ttl: 1.5\n"), true); err == nil {
		t.Fatal("accepted fractional redirect TTL in configuration file")
	}
}

func TestUpdateRollbackAndReentrantRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	m := NewManager(path)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	called := 0
	m.OnChange(func(c *FullConfig) {
		called++
		if m.Get().DNS.Default != c.DNS.Default {
			t.Error("callback sees different committed config")
		}
		c.DNS.Remote[0] = "mutated"
	})
	if err := m.Update(map[string]interface{}{"dns": map[string]interface{}{"default": "remote"}}); err != nil {
		t.Fatal(err)
	}
	if m.Get().DNS.Remote[0] == "mutated" {
		t.Fatal("callback changed live config")
	}
	before := m.Get()
	m.filePath = filepath.Join(dir, "missing", "config.yaml")
	if err := m.Update(map[string]interface{}{"dns": map[string]interface{}{"default": "domestic"}}); err == nil {
		t.Fatal("save failure accepted")
	}
	if m.Get().DNS.Default != before.DNS.Default || called != 1 {
		t.Fatal("failed update published")
	}
	m.filePath = path
	n := NewManager(path)
	if err := n.Load(); err != nil {
		t.Fatal(err)
	}
	if n.Get().DNS.Default != "remote" {
		t.Fatal("disk changed after failure")
	}
	original, _ := os.ReadFile(path)
	if err := m.Update(map[string]interface{}{"advanced": map[string]interface{}{"concurrency": "invalid"}}); err == nil {
		t.Fatal("partial decode accepted")
	}
	data, _ := os.ReadFile(path)
	if string(data) != string(original) {
		t.Fatal("failed decode altered file")
	}
}

func TestLegacyFilterScheduleIsMaterializedIndependently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("geo:\n  auto_update: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(path)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if m.Get().Geo.FilterUpdateHours() != 0 {
		t.Fatal("disabled legacy schedule enabled filter updates")
	}
	update := func(patch map[string]interface{}) {
		t.Helper()
		if err := m.Update(map[string]interface{}{"geo": patch}); err != nil {
			t.Fatal(err)
		}
	}
	update(map[string]interface{}{"auto_update": true})
	if m.Get().Geo.FilterUpdateHours() != 0 {
		t.Fatal("changing Geo schedule also changed filter schedule")
	}
	update(map[string]interface{}{"ad_filter_update_hours": 6})
	update(map[string]interface{}{"ad_filter_enabled": false})
	update(map[string]interface{}{"auto_update": false})
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if got := m.Get().Geo; got.AutoUpdate || got.FilterUpdateHours() != 6 {
		t.Fatalf("independent configuration did not persist: %+v", got)
	}
	if got := m.Get(); got.BuiltinAdFilterEnabled() || !got.Advanced.AdFilter.Enabled {
		t.Fatal("updating the download flag changed the legacy preference")
	}
}

func TestWebGeoDirRejectsSymlink(t *testing.T) {
	appDir := t.TempDir()
	manager := NewManager(filepath.Join(appDir, "config.yaml"))
	external := t.TempDir()
	link := filepath.Join(appDir, "linked-geo")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("creating a symlink is unavailable: %v", err)
	}
	if err := manager.CheckWebGeoDir(filepath.Join(link, "data")); err == nil {
		t.Fatal("accepted a directory reached through a symlink")
	}
	inside := filepath.Join(appDir, "geo")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(external, "geosite.dat")
	if err := os.WriteFile(data, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(data, filepath.Join(inside, "geosite.dat")); err != nil {
		t.Fatal(err)
	}
	if err := manager.CheckWebGeoDir(inside); err == nil {
		t.Fatal("accepted a symlinked Geo data file")
	}
}
