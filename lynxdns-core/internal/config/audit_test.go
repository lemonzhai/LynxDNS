//go:build audit

package config

import (
	"path/filepath"
	"testing"
)

func TestAuditRejectInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		name  string
		patch map[string]interface{}
	}{
		{"negative cache", map[string]interface{}{"advanced": map[string]interface{}{"cache": map[string]interface{}{"size": -1}}}},
		{"zero concurrency", map[string]interface{}{"advanced": map[string]interface{}{"concurrency": 0}}},
		{"invalid port", map[string]interface{}{"server": map[string]interface{}{"listen_port": 70000}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager(filepath.Join(t.TempDir(), "config.yaml"))
			m.Load()
			if err := m.Update(tc.patch); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}
