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
	m, err := parseGeositeData([]byte("@sample\nregexp:^ad[0-9]+\\.test$\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.MatchedGeosite("ad12.test", []string{"sample"}) != "sample" {
		t.Fatal("stored geosite regex never matched")
	}
}

func TestAuditShortTextHeader(t *testing.T) {
	if isProtobuf([]byte("@cn\n.example.test\n")) {
		t.Fatal("ordinary text newline mistaken for protobuf tag")
	}
}
