package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientPolicyInheritanceAndFamilyHours(t *testing.T) {
	on, off := true, false
	cfg := DefaultConfig()
	cfg.API.Secret = GenerateSecret()
	cfg.Advanced.ClientDefaults = ClientPolicy{Filtering: &on, Upstream: "domestic"}
	cfg.Advanced.ClientGroups = []ClientPolicyGroup{{Name: "family", Policy: ClientPolicy{Family: &on, Upstream: "remote"}}}
	cfg.Advanced.FilterClients = []FilterClientConfig{
		{Name: "Home", Addresses: []string{"192.0.2.0/24"}, Group: "family"},
		{Name: "Guest", Addresses: []string{"192.0.2.3"}, Group: "family", Policy: ClientPolicy{Family: &off}},
	}
	cfg.Advanced.Family = FamilyPolicyConfig{BlockedDomains: []string{"games.example"}, Start: "20:00", End: "06:30", SafeSearch: true}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	cfg = Clone(cfg)
	if got := cfg.ClientPolicyFor("192.0.2.3:3456"); got.Client.Name != "Guest" || !got.Filtering || got.Family || got.Upstream != "remote" {
		t.Fatalf("incorrect client override: %+v", got)
	}
	if got := cfg.ClientPolicyFor("192.0.2.6"); got.Client.Name != "Home" || !got.Family || got.Upstream != "remote" {
		t.Fatalf("incorrect group policy: %+v", got)
	}
	if got := cfg.ClientPolicyFor("192.0.3.6"); got.Family || got.Upstream != "domestic" {
		t.Fatalf("incorrect default policy: %+v", got)
	}
	start := time.Date(2026, 1, 1, 21, 0, 0, 0, time.UTC)
	if blocked, _ := cfg.FamilyDecision("sub.games.example.", start); !blocked {
		t.Fatal("family policy missed an active subdomain block")
	}
	if blocked, _ := cfg.FamilyDecision("games.example", start.Add(10*time.Hour)); blocked {
		t.Fatal("family policy ran outside its window")
	}
	if _, target := cfg.FamilyDecision("www.google.com", start); target != "forcesafesearch.google.com." {
		t.Fatalf("safe search returned %q", target)
	}
}

func TestVerifiedIDTakesPriorityOverAddressPolicy(t *testing.T) {
	cfg := DefaultConfig()
	cfg.API.Secret = GenerateSecret()
	on := true
	cfg.Advanced.FilterClients = []FilterClientConfig{
		{Name: "LAN", Addresses: []string{"192.0.2.0/24"}},
		{Name: "Family phone", ClientID: "family-phone", Policy: ClientPolicy{Family: &on}},
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	cfg = Clone(cfg)
	peer := "192.0.2.4:5334"
	if got := cfg.ClientPolicyForIdentity(peer, "family-phone"); got.Client.Name != "Family phone" || !got.Family || got.Client.IP.String() != "192.0.2.4" {
		t.Fatalf("verified identity did not win: %+v", got)
	}
	if got := cfg.ClientPolicyForIdentity(peer, "unknown"); got.Client.Name != "LAN" || got.Family {
		t.Fatalf("unknown identity did not follow the address policy: %+v", got)
	}
}

func TestAdGuardProfileDoesNotOverwriteExistingProfile(t *testing.T) {
	text := `dns:
  upstream_dns: [udp://192.0.2.53]
filters:
  - name: Ads
    url: https://lists.example/ads
    enabled: true
whitelist_filters:
  - name: Exceptions
    url: https://lists.example/allow
    enabled: true
user_rules:
  - "||ads.example^"
clients:
  persistent:
    - name: Test
      ids: [192.0.2.23]
      use_global_settings: false
      filtering_enabled: false
`
	plan, err := PreviewAdGuard(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Upstreams != 1 || plan.Subscriptions != 2 || plan.Clients != 1 || plan.CustomRules != 1 {
		t.Fatalf("incorrect preview: %+v", plan)
	}
	target := filepath.Join(t.TempDir(), "migration")
	path, err := plan.WriteNewProfile(target)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := ReadValidated(path)
	if err != nil {
		t.Fatal(err)
	}
	if migrated.DNS.Domestic[0] != "udp://192.0.2.53" || migrated.ClientPolicyFor("192.0.2.23").Filtering {
		t.Fatalf("incorrect migrated DNS settings: %+v", migrated.DNS)
	}
	if _, err := plan.WriteNewProfile(target); err == nil {
		t.Fatal("migration overwrote an existing profile")
	}
}
