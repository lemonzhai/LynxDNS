package updater

import (
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestInvalidDownloadPreservesFileAndMatcher(t *testing.T) {
	m := geodata.NewManager(t.TempDir())
	if err := m.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	good := []byte("@cn\n.example.test\n")
	if err := os.WriteFile(m.GeositePath(), good, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeosite(m.GeositePath()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>bad gateway</html>")) }))
	defer server.Close()
	u := New(m, false, "", server.URL, nil, "", nil, "", nil)
	if err := u.UpdateGeosite(); err == nil {
		t.Fatal("invalid update accepted")
	}
	data, _ := os.ReadFile(m.GeositePath())
	if string(data) != string(good) || !m.MatchGeosite("www.example.test", []string{"cn"}) {
		t.Fatal("invalid update replaced working data")
	}
}
