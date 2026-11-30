//go:build audit

package geodata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditRejectInvalidGeosite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.dat")
	os.WriteFile(p, []byte("<html>upstream failure</html>"), 0600)
	m := NewManager(t.TempDir())
	if err := m.LoadGeosite(p); err == nil {
		t.Fatalf("invalid data marked loaded: %+v", m.GetGeositeStatus())
	}
}
func TestAuditGeositeRegex(t *testing.T) {
	m := NewManager(t.TempDir())
	if !m.matchDomainInMap("ad12.test", map[string]bool{`regexp:^ad[0-9]+\.test$`: true}) {
		t.Fatal("stored geosite regex never matched")
	}
}

func TestAuditShortTextHeader(t *testing.T) {
	if isProtobuf([]byte("@cn\n.example.test\n")) {
		t.Fatal("ordinary text newline mistaken for protobuf tag")
	}
}
