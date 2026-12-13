package geodata

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

func geoBytes(num protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), value)
}

func geoNumber(num protowire.Number, value uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, num, protowire.VarintType), value)
}

func geoCategory(name string, entries ...[]byte) []byte {
	// Real encoders may place the name after the entries.
	var data []byte
	for _, entry := range entries {
		data = append(data, geoBytes(2, entry)...)
	}
	data = append(data, geoBytes(1, []byte(name))...)
	return geoBytes(1, data)
}

func TestGeositeRuleKindsAndOrder(t *testing.T) {
	entry := func(kind uint64, name string) []byte {
		return append(geoNumber(1, kind), geoBytes(2, []byte(name))...)
	}
	proto := geoCategory("D",
		geoBytes(2, []byte("KeyWord")),
		entry(siteFull, "Only.test"),
		entry(siteRoot, "Suffix.TEST"),
		entry(siteRegexp, "^cdn[0-9]+$"),
		entry(siteRegexp, "(?i)^Api-(beta|dev)?[0-9]+[.]test$"),
		entry(siteRegexp, "^(?:north|south)[.]test$"),
		entry(siteFull, "both.test"),
		entry(siteFull, "both.test"),
	)
	proto = append(proto, geoCategory("D", entry(siteRoot, "both.test"))...)
	proto = append(proto, geoCategory("S", entry(siteRoot, "other.test"), entry(siteFull, "only.test"))...)
	text := []byte("\n@D\nkeyword:KeyWord\nfull:Only.test.\n.Suffix.TEST\nregexp:^cdn[0-9]+$\nregexp:(?i)^Api-(beta|dev)?[0-9]+[.]test$\nregexp:^(?:north|south)[.]test$\nboth.test\nboth.test\ndomain:both.test\n@S\n.other.test\nOnly.test\n")
	for _, data := range [][]byte{proto, text} {
		s, err := parseGeositeData(data)
		if err != nil {
			t.Fatal(err)
		}
		if s.groups["d"].entries != 8 || s.groups["s"].entries != 2 {
			t.Fatalf("unexpected counts: %+v", s.groups)
		}
		for _, tc := range []struct{ name, want string }{
			{"Only.Test.", "D"}, {"child.only.test", ""}, {"suffix.test", "D"}, {"a.b.SUFFIX.TEST.", "D"},
			{"badsuffix.test", ""}, {"suffix.test.net", ""}, {"a.both.test", "D"}, {"haskeywordhere.test", "D"},
			{"cdn5", "D"}, {"cdn", ""}, {"api-12.test", "D"}, {"API-DEV20.test", "D"},
			{"api-test.test", ""}, {"south.test", "D"}, {"north.test", "D"}, {"east.test", ""},
			{"www.other.test", "S"}, {"unmatched.net", ""},
		} {
			if actual := s.MatchedGeosite(tc.name, []string{"missing", "D", "S"}); actual != tc.want {
				t.Errorf("match %q got %q want %q", tc.name, actual, tc.want)
			}
		}
		if s.MatchedGeosite("only.test", []string{"s", "d"}) != "s" {
			t.Error("ignored category order")
		}
	}
}

func TestGeoRejectIncompleteRecords(t *testing.T) {
	m := NewManager(t.TempDir())
	cidr := func(n int, bits uint64) []byte { return append(geoBytes(1, make([]byte, n)), geoNumber(2, bits)...) }
	for _, tc := range []struct {
		kind    string
		content []byte
	}{
		{"geosite", geoCategory("cn", geoNumber(1, siteRoot))},
		{"geosite", geoCategory("cn", append(geoNumber(1, 1<<32), geoBytes(2, []byte("bad.test"))...))},
		{"geosite", geoCategory("", geoBytes(2, []byte("site.test")))},
		{"geoip", geoCategory("cn", cidr(4, 33))},
		{"geoip", geoCategory("cn", cidr(16, 129))},
		{"geoip", geoCategory("cn", cidr(4, 1<<32))},
		{"geoip", geoCategory("cn", geoNumber(2, 8))},
		{"geoip", geoCategory("cn", cidr(7, 24))},
	} {
		f := filepath.Join(m.DataDir(), "test.dat")
		if err := os.WriteFile(f, tc.content, 0600); err != nil {
			t.Fatal(err)
		}
		err := m.InstallGeo(tc.kind, f, func() (bool, error) { t.Fatal("invalid update reached commit"); return false, nil })
		if err == nil {
			t.Errorf("invalid %s data accepted: %x", tc.kind, tc.content)
		}
	}
}

func TestInstallGeoKeepsServingUntilCommit(t *testing.T) {
	m := NewManager(t.TempDir())
	if err := os.WriteFile(m.GeositePath(), []byte("@old\n.a.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadGeosite(m.GeositePath()); err != nil {
		t.Fatal(err)
	}
	before := m.GeositeSnapshot()
	staged := filepath.Join(m.DataDir(), "new.dat")
	if err := os.WriteFile(staged, []byte("@new\n.b.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	rejected := errors.New("no space")
	go func() {
		result <- m.InstallGeo("geosite", staged, func() (bool, error) {
			close(entered)
			<-release
			return false, rejected
		})
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("no publish attempt")
	}
	read := make(chan string, 1)
	go func() { read <- m.MatchedGeosite("a.test", []string{"old", "new"}) }()
	select {
	case current := <-read:
		if current != "old" {
			t.Errorf("used an uncommitted library: %q", current)
		}
	case <-time.After(time.Second):
		t.Error("matching stalled on a pending commit")
	}
	close(release)
	if err := <-result; !errors.Is(err, rejected) || before != m.GeositeSnapshot() {
		t.Fatal("lost old library on failed commit", err)
	}
	if err := m.InstallGeo("geosite", staged, func() (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	if !before.HasGeositeCategories([]string{"old"}) || m.HasGeositeCategories([]string{"old"}) || m.MatchedGeosite("b.test", []string{"new"}) != "new" {
		t.Fatal("mixed library snapshots")
	}
}
