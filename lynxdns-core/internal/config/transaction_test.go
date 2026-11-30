package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
