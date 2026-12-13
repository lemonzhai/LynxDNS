package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBundledServiceCatalog(t *testing.T) {
	groups := map[string]bool{}
	catalog := ServiceCatalog()
	if len(catalog) != 142 {
		t.Fatalf("catalog size %d", len(catalog))
	}
	for _, svc := range catalog {
		groups[svc.Group] = true
		policy := EffectiveClientPolicy{}.with(ClientPolicy{Services: &ServicePolicy{IDs: []string{svc.ID}}})
		for _, name := range svc.Domains {
			if strings.HasPrefix(name, "!") {
				if id := policy.ServiceMatch(name[1:], time.Now()); id != "" {
					t.Errorf("excluded name hit %s", id)
				}
				continue
			}
			plain := strings.TrimPrefix(name, "=")
			if id := policy.ServiceMatch(strings.ToUpper(plain)+".", time.Now()); id != svc.ID {
				t.Errorf("missed %s: %s", svc.ID, name)
			}
			if id := policy.ServiceMatch("sub."+plain, time.Now()); (id == "") != strings.HasPrefix(name, "=") {
				t.Errorf("wrong subdomain handling %s %s", svc.ID, name)
			}
		}
	}
	if len(groups) != 12 {
		t.Fatalf("groups: %d", len(groups))
	}
	catalog[0].Domains[0] = "broken"
	if ServiceCatalog()[0].Domains[0] == "broken" {
		t.Fatal("catalog leaked mutable storage")
	}
}

func TestWeeklyInheritanceAndSchedule(t *testing.T) {
	cfg := DefaultConfig()
	cfg.API.Secret = GenerateSecret()
	cfg.Advanced.ClientDefaults.Services = &ServicePolicy{IDs: []string{"youtube"}}
	week := WeeklySchedule{Mode: "only", TimeZone: "Asia/Shanghai", Windows: []WeeklyWindow{{Days: []int{6}, Start: "23:50", End: "00:10"}}}
	cfg.Advanced.ClientGroups = []ClientPolicyGroup{{Name: "phones", Policy: ClientPolicy{Services: &ServicePolicy{IDs: []string{"icloud_private_relay"}, Schedule: week}}}}
	cfg.Advanced.FilterClients = []FilterClientConfig{
		{Name: "Wi-Fi", Addresses: []string{"192.0.2.0/24"}, Group: "phones"},
		{Name: "except", Addresses: []string{"192.0.2.2"}, Group: "phones", Policy: ClientPolicy{Services: &ServicePolicy{IDs: []string{}}}},
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	policy := Clone(cfg)
	// Saturday 23:50 in Shanghai, through Sunday 00:10 exclusive.
	start := time.Date(2026, 12, 12, 15, 50, 0, 0, time.UTC)
	for _, tc := range []struct {
		offset time.Duration
		active bool
	}{{-time.Second, false}, {0, true}, {15 * time.Minute, true}, {20 * time.Minute, false}, {24 * time.Hour, false}} {
		now := start.Add(tc.offset)
		v := policy.ClientPolicyFor("192.0.2.1")
		if (v.ServiceMatch("mask.icloud.com", now) != "") != tc.active || v.ServiceMatch("youtube.com", now) != "" {
			t.Error(tc)
		}
		if policy.ClientPolicyFor("192.0.2.2").ServiceMatch("mask.icloud.com", now) != "" {
			t.Error("empty override lost")
		}
		if policy.ClientPolicyFor("198.51.100.3").ServiceMatch("youtube.com", now) != "youtube" {
			t.Error("default lost")
		}
	}
	week.Mode = "except"
	m, e := week.compile()
	if e != nil || m.active(start) || !m.active(start.Add(20*time.Minute)) {
		t.Fatal("pause inversion", e)
	}
}

func TestProtectionUpdatesValidateAndPersist(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.yaml")
	m := NewManager(f)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	patch := func(text string) error {
		var data map[string]any
		if err := json.Unmarshal([]byte(text), &data); err != nil {
			t.Fatal(err)
		}
		return m.Update(map[string]any{"advanced": data})
	}
	for _, bad := range []string{
		`{"client_defaults":{"blocked_services":{"ids":["madeup"]}}}`,
		`{"client_defaults":{"blocked_services":{"ids":["youtube","youtube"]}}}`,
		`{"family":{"schedule":{"time_zone":"Bad/Nowhere","mode":"only","windows":[]}}}`,
		`{"family":{"schedule":{"mode":"only","windows":[{"days":[7],"start":"12:00","end":"18:00"}]}}}`,
		`{"client_defaults":{"search_engines":["not-an-engine"]}}`,
		`{"access":{"ratelimit":1.2}}`, `{"access":{"ratelimit_subnet_len_ipv6":129}}`,
		`{"access":{"allowed_clients":["10.0.0.1/45"]}}`,
		`{"protection":{"blocked_response_ttl":1.5}}`, `{"protection":{"bogus_nxdomain":["invalid"]}}`,
		`{"protection":{"blocking_mode":"custom_ip","blocking_ipv4":"192.0.2.1"}}`,
		`{"discovery":{"handle_ddr":true,"hostname":"dns.example.org"}}`,
	} {
		if err := patch(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if err := patch(`{"protection":{"blocking_mode":"nxdomain","blocked_response_ttl":0},"client_defaults":{"blocked_services":{"ids":["tiktok"],"schedule":{"mode":"only","windows":[{"days":[1],"start":"00:00","end":"24:00"}]}},"search_engines":[]},"access":{"allowed_clients":["192.0.2.7"]}}`); err != nil {
		t.Fatal(err)
	}
	v := m.Get()
	*v.Advanced.Protection.TTL = 888
	v.Advanced.ClientDefaults.Services.IDs[0] = "youtube"
	v.Advanced.ClientDefaults.Services.Schedule.Windows[0].Days[0] = 5
	v.Advanced.Access.Allowed[0] = "198.51.100.1"
	for _, c := range []*FullConfig{m.Get(), func() *FullConfig {
		r, e := ReadValidated(f)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}()} {
		if c.Advanced.Protection.ResponseTTL() != 0 || c.Advanced.ClientDefaults.Services.IDs[0] != "tiktok" || c.Advanced.ClientDefaults.Services.Schedule.Windows[0].Days[0] != 1 || c.Advanced.Access.Allowed[0] != "192.0.2.7" || c.Advanced.ClientDefaults.SearchEngines == nil {
			t.Fatalf("mutable or missing fields: %+v", c.Advanced)
		}
	}
	if err := patch(`{"client_defaults":{"blocked_services":null,"search_engines":null},"protection":{"blocked_response_ttl":null}}`); err != nil {
		t.Fatal(err)
	}
	if c := m.Get(); c.Advanced.ClientDefaults.Services != nil || c.Advanced.ClientDefaults.SearchEngines != nil || c.Advanced.Protection.TTL != nil {
		t.Fatal("inheritance could not be restored")
	}
}

func TestServiceImportAndPolicyOverride(t *testing.T) {
	source := `dns:
  upstream_dns: [192.0.2.1]
  ratelimit: 7
  aaaa_disabled: true
  bogus_nxdomain: ["198.51.100.0/24"]
  refuse_any: true
filtering:
  blocking_mode: refused
  blocked_response_ttl: 19
  blocked_services:
    ids: [youtube, icloud_private_relay]
    schedule:
      time_zone: UTC
      sat: {start: 8h, end: 12h30m}
  safe_search: {enabled: true, google: true, bing: false, youtube: true}
clients:
  persistent:
  - name: Laptop
    ids: [192.0.2.16]
    use_global_blocked_services: false
    blocked_services: {ids: []}
    safe_search: {enabled: false}
  - name: Tablet
    ids: ["00:11:22:33:44:55"]
    use_global_settings: true`
	plan, err := PreviewAdGuard(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	path, err := plan.WriteNewProfile(filepath.Join(t.TempDir(), "converted"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadValidated(path)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Advanced
	if a.Access.Rate != 7 || !a.Access.RefuseAny || a.Protection.Mode != "refused" || !a.Protection.DisableAAAA || a.Protection.ResponseTTL() != 19 || !a.Discovery.DHCPLeases || slices.Contains(a.Family.Engines, "bing") || !slices.Contains(a.Family.Engines, "youtube") {
		t.Fatalf("migration: %+v", a)
	}
	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	if cfg.ClientPolicyFor("192.0.2.10").ServiceMatch("youtube.com", now) != "" || cfg.ClientPolicyFor("192.0.2.10").ServiceMatch("youtube.com", now.Add(2*time.Hour)) != "youtube" {
		t.Fatal("service schedule inverted")
	}
	if cfg.ClientPolicyFor("192.0.2.16").ServiceMatch("youtube.com", now.Add(2*time.Hour)) != "" {
		t.Fatal("personal override not migrated")
	}
	if cfg.PolicyForClient("192.0.2.14", "", "", "00:11:22:33:44:55").Client.Name != "Tablet" {
		t.Fatal("MAC-only profile missing")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestSearchProviderCoverage(t *testing.T) {
	providers := map[string]string{"www.google.co.uk": "forcesafesearch.google.com.", "www.bing.com": "strict.bing.com.", "duckduckgo.com": "safe.duckduckgo.com.", "www.ecosia.org": "strict-safe-search.ecosia.org.", "pixabay.com": "safesearch.pixabay.com.", "yandex.ru": "213.180.193.56", "www.youtube.com": "restrictmoderate.youtube.com."}
	all, _ := searchMask([]string{"bing", "duckduckgo", "ecosia", "google", "pixabay", "yandex", "youtube"})
	for host, want := range providers {
		if got := all.target(host); got != want {
			t.Fatalf("%s: %s", host, got)
		}
	}
	for _, host := range []string{"google.example.org", "accounts.google.com", "img.youtube.com", "strict.bing.com", "forcesafesearch.google.com"} {
		if all.target(host) != "" {
			t.Errorf("unexpected redirect %s", host)
		}
	}
}
