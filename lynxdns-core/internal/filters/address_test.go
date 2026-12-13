package filters

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/miekg/dns"
)

func TestSubscriptionAddressRules(t *testing.T) {
	const blacklist = `||103.224.182.210^
||103.224.182.211^
@@||103.224.182.211^
||2001:0db8:0:0:0:0:0:1^
||::ffff:103.224.182.210^
||fe80::1%lan^
||182.210^
||ads.example.test^`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/block":
			fmt.Fprint(w, blacklist)
		case "/allow":
			fmt.Fprintln(w, "||103.224.182.210^")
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
	add := func(kind Kind, path string, count int) Source {
		t.Helper()
		source, err := store.Save("", SourceInput{Name: path, URL: server.URL + path, Kind: kind, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.StartRefresh(source.ID, ""); err != nil {
			t.Fatal(err)
		}
		if status := waitForRefresh(t, store, source.ID); status.Count != count || status.Error != "" {
			t.Fatalf("unexpected list status: %+v", status)
		}
		return source
	}
	check := func(input string, want FilterAction, source, rule string) {
		t.Helper()
		got := store.DecideAddress(netip.MustParseAddr(input))
		if got.Action != want || got.SourceName != source || got.Rule != rule {
			t.Fatalf("DecideAddress(%s) = %+v, want %s %q %q", input, got, want, source, rule)
		}
	}
	add(Block, "/block", 6)
	check("::ffff:103.224.182.210", ActionBlock, "/block", "||103.224.182.210^")
	check("103.224.182.211", ActionAllow, "/block", "@@||103.224.182.211^")
	check("2001:db8::1", ActionBlock, "/block", "||2001:db8::1^")
	check("192.0.182.210", ActionNone, "", "")
	check("fe80::1%lan", ActionNone, "", "")
	if store.Decide("test.ads.example.test", dns.TypeA, nil).Action != ActionBlock {
		t.Fatal("domain suffix rule stopped matching")
	}
	for _, host := range []string{"103.224.182.210", "test.103.224.182.210"} {
		if hit := store.Decide(host, dns.TypeA, nil); hit.Action != ActionBlock || hit.Rule != "||103.224.182.210^" {
			t.Fatalf("wrong anchored rule for DNS name %s: %+v", host, hit)
		}
	}
	if store.Decide("test.103.224.182.211", dns.TypeA, nil).Action != ActionAllow {
		t.Fatal("IP rule exception did not match a DNS name on a label boundary")
	}
	whitelist := add(Allow, "/allow", 1)
	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	check("103.224.182.210", ActionAllow, "/allow", "||103.224.182.210^")
	check("2001:db8::1", ActionBlock, "/block", "||2001:db8::1^")
	whitelist.Enabled = false
	if _, err := store.Save(whitelist.ID, whitelist.SourceInput); err != nil {
		t.Fatal(err)
	}
	check("103.224.182.210", ActionBlock, "/block", "||103.224.182.210^")
}
