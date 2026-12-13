package filters

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestRebuildsLegacyCacheWithoutInterruptingFiltering(t *testing.T) {
	var attempts atomic.Int32
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			close(started)
			<-resume
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "||ads.example.test^\n||192.0.2.99^\n")
	}))
	defer server.Close()
	defer release.Do(func() { close(resume) })
	dir := t.TempDir()
	initial, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := initial.Save("", SourceInput{Name: "legacy", URL: server.URL, Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = initial.writeCache(source.ID, cachedRules{
		cacheMetadata: cacheMetadata{URL: source.URL, Kind: Block, UpdatedAt: time.Now().UTC()},
		Block:         map[string]bool{"ads.example.test": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("existing enabled subscription was not refreshed after upgrade")
	}
	if store.Decide("sub.ads.example.test", dns.TypeA, nil).Action != ActionBlock {
		t.Fatal("existing filter unavailable during migration")
	}
	release.Do(func() { close(resume) })
	if status := waitForRefresh(t, store, source.ID); status.Count != 1 || status.Error != "download_failed" ||
		status.ErrorDetail == nil || status.ErrorDetail.Reason != "http_status" || status.ErrorDetail.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("failed refresh lost last working snapshot: %+v", status)
	}
	if err := store.StartRefresh(source.ID, ""); err != nil {
		t.Fatal(err)
	}
	if status := waitForRefresh(t, store, source.ID); status.Count != 2 || status.Error != "" || status.ErrorDetail != nil {
		t.Fatalf("refresh did not recover: %+v", status)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if status := reopened.List()[0]; status.Updating || status.Count != 2 {
		t.Fatalf("current cache did not load without a download: %+v", status)
	}
	match := reopened.DecideAddress(netip.MustParseAddr("192.0.2.99"))
	if match.Action != ActionBlock || match.SourceName != "legacy" {
		t.Fatalf("address rule did not survive restart: %+v", match)
	}
}

func TestNewAndEditedSourcesRefreshWhileBusy(t *testing.T) {
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			close(started)
			<-resume
			fmt.Fprint(w, "||old.example.test^\n")
		case "/edited":
			fmt.Fprint(w, "||edited.example.test^\n")
		case "/second":
			fmt.Fprint(w, "||second.example.test^\n")
		}
	}))
	defer server.Close()
	defer release.Do(func() { close(resume) })
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Save("", SourceInput{Name: "first", URL: server.URL + "/old", Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	store.RefreshIfNeeded(first.ID)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("initial download did not start")
	}
	second, err := store.Save("", SourceInput{Name: "second", URL: server.URL + "/second", Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	store.RefreshIfNeeded(second.ID)
	statuses := store.List()
	if !statuses[0].Updating || statuses[0].Phase != "downloading" || statuses[0].Active ||
		!statuses[1].Updating || statuses[1].Phase != "pending" || statuses[1].Active {
		t.Fatalf("unexpected statuses before the first download finished: %+v", statuses)
	}
	first.URL = server.URL + "/edited"
	if _, err := store.Save(first.ID, first.SourceInput); err != nil {
		t.Fatal(err)
	}
	store.RefreshIfNeeded(first.ID)
	release.Do(func() { close(resume) })
	for _, source := range []Source{first, second} {
		if status := waitForRefresh(t, store, source.ID); !status.Active || status.Count != 1 || status.Error != "" {
			t.Fatalf("missing download: %+v", status)
		}
	}
	for _, name := range []string{"edited.example.test", "second.example.test"} {
		if store.Decide(name, dns.TypeA, nil).Action != ActionBlock {
			t.Errorf("missing enabled source for %s", name)
		}
	}
	if store.Decide("old.example.test", dns.TypeA, nil).Action != ActionNone {
		t.Fatal("published obsolete URL")
	}
}

func waitForRefresh(t *testing.T, store *Store, id string) SourceStatus {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, source := range store.List() {
			if source.ID == id && !source.Updating {
				return source
			}
		}
	}
	t.Fatal("filter did not finish refreshing")
	return SourceStatus{}
}

func TestIndependentSourcesPersistAndWhitelistWins(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/block":
			if fail.Load() {
				fmt.Fprint(w, "<html>Oops</html>")
				return
			}
			fmt.Fprint(w, "||ads.example.test^\n@@||internal.ads.example.test^\n")
		case "/other":
			fmt.Fprint(w, "0.0.0.0 extra.example.test # hosts entry\n")
		case "/allow":
			fmt.Fprint(w, "ALLOWED.ads.example.test.\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	add := func(kind Kind, path string) Source {
		t.Helper()
		source, err := store.Save("", SourceInput{Name: path, URL: server.URL + path, Kind: kind, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.StartRefresh(source.ID, ""); err != nil {
			t.Fatal(err)
		}
		if status := waitForRefresh(t, store, source.ID); !status.Active || status.Count == 0 || status.UpdatedAt == nil || status.Error != "" {
			t.Fatalf("no usable download: %+v", status)
		}
		return source
	}
	block := add(Block, "/block")
	add(Block, "/other")
	allow := add(Allow, "/allow")
	check := func(name string, want FilterAction) {
		t.Helper()
		if got := store.Decide(name, dns.TypeA, nil).Action; got != want {
			t.Fatalf("Decide(%s) = %s, want %s", name, got, want)
		}
	}
	check("SUB.ads.example.test.", ActionBlock)
	check("extra.example.test", ActionBlock)
	check("sub.extra.example.test", ActionNone)
	check("allowed.ads.example.test", ActionAllow)
	check("allowed.ads.example.test.untrusted", ActionNone)
	check("sub.internal.ads.example.test", ActionAllow)
	lastSuccess := waitForRefresh(t, store, block.ID).UpdatedAt
	fail.Store(true)
	if err := store.StartRefresh(block.ID, ""); err != nil {
		t.Fatal(err)
	}
	if status := waitForRefresh(t, store, block.ID); status.Error != "download_failed" || !status.Active || status.Count != 2 ||
		status.UpdatedAt == nil || !status.UpdatedAt.Equal(*lastSuccess) || status.ErrorDetail == nil || status.ErrorDetail.Reason != "invalid_list" {
		t.Fatalf("failed update discarded working rules: %+v", status)
	}
	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	check("ads.example.test", ActionBlock)
	check("allowed.ads.example.test", ActionAllow)
	check("allowed.ads.example.test.untrusted", ActionNone)
	allow.Enabled = false
	if _, err := store.Save(allow.ID, allow.SourceInput); err != nil {
		t.Fatal(err)
	}
	if status := waitForRefresh(t, store, allow.ID); status.Active || status.Count != 1 {
		t.Fatalf("disabled subscription is still active or lost its download: %+v", status)
	}
	check("allowed.ads.example.test", ActionBlock)
	if err := store.Delete(block.ID); err != nil {
		t.Fatal(err)
	}
	check("ads.example.test", ActionNone)
	check("extra.example.test", ActionBlock)
}

func TestUnsupportedRulesAndInvalidSources(t *testing.T) {
	if _, err := ParseList("||example.org^$document\n/(/"); err == nil {
		t.Fatal("unsupported list was accepted")
	}
	for _, address := range []string{"file:///etc/passwd", "https://u:p@example.com/list.txt", "https://example.com/#anchor"} {
		if err := validateInput(SourceInput{Name: "test", URL: address, Kind: Block, Enabled: true}); err == nil {
			t.Fatalf("unsafe URL accepted: %s", address)
		}
	}
}

func TestDisabledSubscriptionIsCachedAndEnablesOffline(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) != 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "||offline.example.test^")
	}))
	defer server.Close()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", SourceInput{Name: "offline", URL: server.URL, Kind: Block})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StartRefresh(source.ID, ""); err != nil {
		t.Fatal(err)
	}
	cached := waitForRefresh(t, store, source.ID)
	if cached.Active || cached.Count != 1 || cached.CachedBytes == 0 || cached.UpdatedAt == nil || cached.Error != "" {
		t.Fatalf("manual refresh of a disabled source should only save its cache: %+v", cached)
	}
	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows, usage := store.Status()
	if len(store.active) != 0 || usage.ActiveRules != 0 || usage.ActiveRuleLimit != maxRules ||
		usage.CachedRules != 1 || usage.UncountedCachedLists != 0 || usage.CachedBytes != cached.CachedBytes ||
		rows[0].UpdatedAt == nil || !rows[0].UpdatedAt.Equal(*cached.UpdatedAt) {
		t.Fatalf("disabled cache was not recovered as metadata only: %+v %+v", rows, usage)
	}
	source.Enabled = true
	if _, err := store.Save(source.ID, source.SourceInput); err != nil {
		t.Fatal(err)
	}
	status := waitForRefresh(t, store, source.ID)
	if !status.Active || status.Error != "" || status.UpdatedAt == nil || !status.UpdatedAt.Equal(*cached.UpdatedAt) || requests.Load() != 1 {
		t.Fatalf("activation should use the existing download: %+v, requests=%d", status, requests.Load())
	}
	source.Name = "renamed"
	if _, err := store.Save(source.ID, source.SourceInput); err != nil {
		t.Fatal(err)
	}
	if got := store.Decide("offline.example.test", dns.TypeA, nil); got.SourceName != source.Name {
		t.Fatalf("the active index did not adopt the new name: %+v", got)
	}
	snapshot := store.Evaluation(nil, nil, Client{})
	source.Enabled = false
	if _, err := store.Save(source.ID, source.SourceInput); err != nil {
		t.Fatal(err)
	}
	rows, usage = store.Status()
	if len(store.active) != 0 || rows[0].Active || usage.ActiveRules != 0 || usage.CachedRules != 1 {
		t.Fatalf("disabling should release the index but keep its cache: %+v %+v", rows, usage)
	}
	if store.Decide("offline.example.test", dns.TypeA, nil).Action != ActionNone ||
		snapshot.Decide("offline.example.test", dns.TypeA).Action != ActionBlock {
		t.Fatal("a new lookup and its retained predecessor did not use their respective indexes")
	}
}

func TestDormantCacheIsValidatedOnEnable(t *testing.T) {
	for _, fixture := range []struct {
		name      string
		text      string
		count     int
		wantFetch bool
	}{
		{name: "old V2 without count", text: "||cached.example.test^", count: 0},
		{name: "invalid payload", text: "<html>not a list</html>", count: 1, wantFetch: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				fmt.Fprintln(w, "||cached.example.test^")
			}))
			defer server.Close()
			dir := t.TempDir()
			store, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			source, err := store.Save("", SourceInput{Name: "cached", URL: server.URL, Kind: Block})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.writeCache(source.ID, cachedRules{
				cacheMetadata: cacheMetadata{
					Version: cacheVersion, URL: source.URL, Kind: Block,
					UpdatedAt: time.Now().UTC(), Count: fixture.count,
				},
				Text: []byte(fixture.text),
			}); err != nil {
				t.Fatal(err)
			}
			store, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			rows, usage := store.Status()
			wantUncounted := 0
			if fixture.count == 0 {
				wantUncounted++
			}
			if rows[0].Error != "" || rows[0].Active || rows[0].Count != fixture.count || usage.UncountedCachedLists != wantUncounted {
				t.Fatalf("startup should read only the cache metadata: %+v %+v", rows, usage)
			}
			source.Enabled = true
			if _, err := store.Save(source.ID, source.SourceInput); err != nil {
				t.Fatal(err)
			}
			status := waitForRefresh(t, store, source.ID)
			if status.Error != "" || !status.Active || status.Count != 1 || (requests.Load() > 0) != fixture.wantFetch {
				t.Fatalf("wrong cache recovery: %+v, requests=%d", status, requests.Load())
			}
		})
	}
}

func TestSupersededRefreshCannotReplaceCachedRules(t *testing.T) {
	var attempts atomic.Int32
	started, resume := make(chan struct{}), make(chan struct{})
	var release sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch attempts.Add(1) {
		case 1:
			fmt.Fprintln(w, "||original.example.test^")
		case 2:
			close(started)
			<-resume
			fmt.Fprintln(w, "||obsolete.example.test^")
		default:
			http.Error(w, "unexpected download", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	defer release.Do(func() { close(resume) })
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", SourceInput{Name: "original", URL: server.URL, Kind: Block, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StartRefresh(source.ID, ""); err != nil {
		t.Fatal(err)
	}
	if status := waitForRefresh(t, store, source.ID); !status.Active {
		t.Fatalf("initial list did not load: %+v", status)
	}
	if err := store.StartRefresh(source.ID, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not start")
	}
	for _, enabled := range []bool{false, true} {
		source.Enabled = enabled
		if _, err := store.Save(source.ID, source.SourceInput); err != nil {
			t.Fatal(err)
		}
	}
	release.Do(func() { close(resume) })
	if status := waitForRefresh(t, store, source.ID); !status.Active || status.Error != "" {
		t.Fatalf("cache did not return after the source was enabled again: %+v", status)
	}
	if store.Decide("original.example.test", dns.TypeA, nil).Action != ActionBlock ||
		store.Decide("obsolete.example.test", dns.TypeA, nil).Action != ActionNone || attempts.Load() != 2 {
		t.Fatal("a superseded refresh replaced the existing cache")
	}
}

func TestSubscriptionRuleLimitCountsActiveIndexes(t *testing.T) {
	rules, err := ParseList("||active.example.test^")
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{
		active: map[string]*RuleSet{"active": rules},
		cache:  map[string]cacheMetadata{"disabled": {Count: maxRules}},
		errors: make(map[string]sourceFailure),
	}
	candidate := Source{ID: "new", SourceInput: SourceInput{Enabled: true}}
	if !store.fitsActiveLimitLocked(candidate, maxRules-1) {
		t.Fatal("disabled cache was counted in the active limit")
	}
	if store.fitsActiveLimitLocked(candidate, maxRules) || store.errors[candidate.ID].code != "rule_limit" {
		t.Fatal("a candidate over the active limit was accepted")
	}
	detail := store.errors[candidate.ID].detail
	if detail == nil || detail.Capacity == nil || *detail.Capacity != (capacityShortfall{RequestedRules: maxRules, AvailableRules: maxRules - 1}) {
		t.Fatalf("incorrect capacity details: %+v", detail)
	}
	candidate.ID = "active"
	if !store.fitsActiveLimitLocked(candidate, maxRules) {
		t.Fatal("refresh counted the previous version of the same source")
	}
}

func TestFailedSubscriptionEditKeepsPublishedRules(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.Save("", SourceInput{
		Name: "original", URL: "https://lists.example.test/block", Kind: Block, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writeCache(source.ID, cachedRules{
		cacheMetadata: cacheMetadata{
			Version: cacheVersion, URL: source.URL, Kind: Block, UpdatedAt: time.Now().UTC(), Count: 1,
		},
		Text: []byte("||original.example.test^"),
	}); err != nil {
		t.Fatal(err)
	}
	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "sources.json")
	if err := os.Rename(configPath, filepath.Join(dir, "sources.good.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(configPath, 0700); err != nil {
		t.Fatal(err)
	}
	source.Enabled = false
	if _, err := store.Save(source.ID, source.SourceInput); err == nil {
		t.Fatal("expected a failure saving over the directory")
	}
	if err := store.Delete(source.ID); err == nil {
		t.Fatal("expected a failure persisting source deletion")
	}
	rows, usage := store.Status()
	if len(rows) != 1 || !rows[0].Enabled || !rows[0].Active || usage.ActiveRules != 1 || usage.CachedRules != 1 ||
		store.Decide("original.example.test", dns.TypeA, nil).Action != ActionBlock {
		t.Fatalf("a failed edit or delete changed the live subscription: %+v %+v", rows, usage)
	}
}
