package filters

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/miekg/dns"
)

func TestIndependentClassificationFeeds(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[Kind]string{
		Threat: "||malware.example^\n@@||ok.malware.example^\n||both.example^\n||override.example^\n||redirect.example^$dnsrewrite=192.0.2.23\n",
		Adult:  "||adult.example^\n||both.example^\n||2001:db8::baad^\n",
		Allow:  "||override.example^\n",
		Block:  "||ads.example^\n",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, sources[Kind(r.URL.Path[1:])]) }))
	defer server.Close()
	ids := map[Kind]string{}
	for _, k := range []Kind{Threat, Adult, Allow, Block} {
		source, err := store.Save("", SourceInput{Name: string(k), URL: server.URL + "/" + string(k), Kind: k, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		ids[k] = source.ID
		if err := store.StartRefresh("", k); err != nil {
			t.Fatal(err)
		}
		if s := waitForRefresh(t, store, source.ID); !s.Active || s.Error != "" {
			t.Fatal(s)
		}
	}
	server.Close()
	verify := func(store *Store) {
		t.Helper()
		for _, tc := range []struct {
			regular, threat, adult bool
			name, want             string
		}{
			{true, false, false, "malware.example", ""}, {false, true, false, "malware.example", "threat"},
			{true, true, false, "ok.malware.example", ""}, {true, true, false, "sub.malware.example", "threat"},
			{false, false, true, "adult.example", "adult"}, {true, false, false, "adult.example", ""},
			{true, false, true, "both.example", "adult"}, {true, true, true, "both.example", "threat"},
			{true, true, true, "override.example", "subscription"}, {true, true, true, "redirect.example", ""},
			{true, false, false, "ads.example", "subscription"}, {false, true, true, "ads.example", ""},
		} {
			view := store.Evaluation(nil, nil, Client{}).WithCategories(tc.regular, tc.threat, tc.adult)
			for i := range 4 {
				if i == 3 {
					view = view.ForDiagnostic(true)
				}
				got := view.Decide(tc.name, dns.TypeA)
				if got.Source != tc.want || got.Action == ActionRewrite || tc.name == "override.example" && got.Action != ActionAllow {
					t.Errorf("%+v -> %+v", tc, got)
				}
			}
		}
		rows, usage := store.Status()
		if len(rows) != 4 || usage.ActiveRules != 10 || usage.ComplexRules != 2 {
			t.Errorf("incomplete accounting: %+v", usage)
		}
	}
	verify(store)
	restored, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	verify(restored)
	old := restored.Evaluation(nil, nil, Client{}).WithCategories(true, true, false)
	if err := restored.Delete(ids[Threat]); err != nil {
		t.Fatal(err)
	}
	current := restored.Evaluation(nil, nil, Client{}).WithCategories(true, true, false)
	if old.Response("sub.malware.example", dns.TypeCNAME).Action != ActionBlock || current.Response("sub.malware.example", dns.TypeCNAME).Action != ActionNone {
		t.Fatal("classification snapshot not pinned")
	}
}
