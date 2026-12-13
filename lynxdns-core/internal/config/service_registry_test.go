package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestServiceRegistryIsolation(t *testing.T) {
	type entry struct {
		ID    string   `json:"id"`
		Rules []string `json:"rules"`
	}
	entries := []entry{}
	for _, item := range ServiceCatalog() {
		itemRules := []string{"||" + item.ID + ".audit.example^"}
		switch item.ID {
		case "icloud_private_relay":
			itemRules = nil
			for _, d := range item.Domains {
				itemRules = append(itemRules, "||"+d[1:]+"^$dnsrewrite=NXDOMAIN;;")
			}
		case "youtube":
			itemRules = []string{"||youtube.com^", "||video-*.audit.example^", "||media.test^$denyallow=keep.media.test", "||typed.test^$dnstype=~CNAME"}
		}
		entries = append(entries, entry{item.ID, itemRules})
	}
	build := func(data []entry) (*ServiceRegistry, error) {
		encoded, _ := json.Marshal(map[string]any{"blocked_services": data})
		return CompileServiceRegistry(encoded, time.Now())
	}
	reg, err := build(entries)
	if err != nil {
		t.Fatal(err)
	}
	client := EffectiveClientPolicy{}.with(ClientPolicy{Services: &ServicePolicy{IDs: []string{"youtube", "icloud_private_relay"}}})
	for _, tt := range []struct {
		name    string
		typ     uint16
		blocked bool
	}{
		{"video-123.audit.example", 1, true}, {"x.YouTube.COM.", 1, true}, {"inactive.test", 1, false},
		{"keep.media.test", 1, false}, {"other.media.test", 1, true}, {"typed.test", dns.TypeCNAME, false}, {"typed.test", 1, true},
		{"mask.icloud.com", 28, true}, {"x.mask.icloud.com", 1, false}, {"discord.audit.example", 1, false},
	} {
		if got := client.MatchRegisteredService(tt.name, tt.typ, time.Now(), reg); (got != "") != tt.blocked {
			t.Errorf("%s got %s", tt.name, got)
		}
	}
	if _, err := build(entries[1:]); err == nil {
		t.Error("partial registry accepted")
	}
	for _, bad := range []string{"||example.org^$dnsrewrite=192.0.2.3", "@@||x.test^", "||site.example^\n||other.example^", "||site.example^$script", "||com^"} {
		entries[0].Rules = []string{bad}
		if _, err := build(entries); err == nil {
			t.Errorf("accepted invalid action %s", bad)
		}
	}
}

func TestServiceRegistrySnapshot(t *testing.T) {
	file := os.Getenv("LYNX_TEST_SERVICE_CATALOG")
	if file == "" {
		t.Skip("optional local registry snapshot")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	d, err := CompileServiceRegistry(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	count, literals := 0, 0
	for _, svc := range d.Catalog() {
		client := EffectiveClientPolicy{}.with(ClientPolicy{Services: &ServicePolicy{IDs: []string{svc.ID}}})
		for _, r := range svc.Domains {
			// Exercise a concrete hostname for each current rule, including
			// templates, exact names, type modifiers and the DNS-SD pattern.
			if strings.HasPrefix(r, "||") && strings.HasSuffix(r, "^") && !strings.Contains(r, "*") {
				literals++
			}
			name, _, _ := strings.Cut(r, "$")
			name = strings.Trim(strings.TrimSuffix(name, "^"), "|=/")
			name = strings.ReplaceAll(name, "*", "42")
			if client.MatchRegisteredService(name, dns.TypeA, time.Now(), d) != svc.ID {
				t.Fatalf("missed %s of %s", name, svc.ID)
			}
			count++
		}
	}
	if count != d.Count {
		t.Fatalf("tested %d of %d loaded rules", count, d.Count)
	}
	t.Logf("verified %d known service IDs, %d service host tests including %d literal suffixes", len(d.catalog), count, literals)
}
