package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

func TestAdGuardMigrationSettingsPersistAndReport(t *testing.T) {
	source := `dns:
  upstream_dns:
  - "192.0.2.53"
  - "[/corp.example/]tls://192.0.2.54"
  - "[/public.corp.example/]#"
  bootstrap_dns: ["192.0.2.1"]
  upstream_timeout: 3s
  cache_enabled: false
  cache_optimistic: false
  trusted_proxies: ["127.0.0.1"]
  anonymize_client_ip: true
  cache_size: 100000
filtering:
  filters_update_interval: 48
  safe_search: {enabled: true, google: true, bing: true}
  rewrites:
  - {domain: "one.example", answer: "192.0.2.7", enabled: true}
  - {domain: "one.example", answer: "2001:db8::7", enabled: true}
  - {domain: "*.family.test", answer: "target.example", enabled: true}
  - {domain: "never.example", answer: "192.0.2.99", enabled: false}
clients:
  persistent:
  - name: family
    ids: [192.0.2.5, "family-phone", "family-tablet", "00-11-22-33-44-55"]
    upstreams: ["tls://192.0.2.54"]
querylog:
  enabled: true
  file_enabled: true
  interval: 2160h
log: {verbose: true}
statistics: {enabled: true, interval: 168h}
users: [{name: local, password: DO-NOT-ECHO}]
new_feature: {nested_secret: DO-NOT-ECHO}
`
	plan, err := PreviewAdGuard(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Routes != 2 || plan.Rewrites != 3 || plan.Upstreams != 2 || plan.Clients != 2 {
		t.Fatalf("counts: %+v", plan)
	}
	target := filepath.Join(t.TempDir(), "new")
	path, err := plan.WriteNewProfile(target)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadValidated(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Server.Enabled || cfg.Server.ListenAddr != "127.0.0.1" || cfg.BuiltinAdFilterEnabled() || cfg.Advanced.IdleTimeout != 3 || cfg.Advanced.Cache.Enabled || cfg.Advanced.Cache.Lazy || cfg.Geo.FilterUpdateHours() != 48 || !cfg.Advanced.Family.SafeSearch || cfg.Log.QueryRetention != 90*24*3600 || !cfg.Log.PersistQueries || cfg.Log.QueryPrivacy != "redacted" || cfg.Log.Level != "debug" {
		t.Fatalf("unexpected effective imported settings")
	}
	if !slices.Equal(cfg.DNS.Domestic, []string{"192.0.2.53"}) || !slices.Equal(cfg.DNS.Remote, []string{"tls://192.0.2.54"}) || cfg.ClientPolicyForIdentity("192.0.2.99", "family-phone").Upstream != "remote" || cfg.ClientPolicyForIdentity("192.0.2.99", "family-tablet").Upstream != "remote" || cfg.ClientPolicyForIdentity("192.0.2.99", "00-11-22-33-44-55").Client.Name != "" {
		t.Fatal("upstream or client mapping changed")
	}
	engine := rules.NewEngine()
	if err := engine.OpenStore(filepath.Join(target, "rules.json")); err != nil {
		t.Fatal(err)
	}
	for domain, want := range map[string]rules.RuleType{"internal.corp.example": rules.TypeRemote, "child.public.corp.example": rules.TypeDomestic} {
		if match := engine.Match(domain); !match.Matched || match.RuleType != want {
			t.Fatalf("conditional upstream %s: %+v", domain, match)
		}
	}
	store, err := filters.Open(filepath.Join(target, "filter-lists"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		kind      uint16
		result    filters.FilterAction
		address   string
		canonical string
	}{
		{"one.example", dns.TypeA, filters.ActionRewrite, "192.0.2.7", ""},
		{"one.example", dns.TypeAAAA, filters.ActionRewrite, "2001:db8::7", ""},
		{"sub.one.example", dns.TypeA, filters.ActionNone, "", ""},
		{"sub.family.test", dns.TypeA, filters.ActionRewrite, "", "target.example."},
		{"family.test", dns.TypeA, filters.ActionNone, "", ""},
		{"never.example", dns.TypeA, filters.ActionNone, "", ""},
	} {
		d := store.Decide(test.name, test.kind, nil)
		if d.Action != test.result || d.Address != test.address || d.CanonicalName != test.canonical {
			t.Fatalf("%s/%d: %+v", test.name, test.kind, d)
		}
	}
	report, err := os.ReadFile(filepath.Join(target, "migration-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := os.ReadFile(filepath.Join(target, "statistics", "retention.json"))
	if err != nil || !strings.Contains(string(settings), `"retention_days":7`) {
		t.Fatalf("statistics retention: %q, %v", settings, err)
	}
	if strings.Contains(string(report), "DO-NOT-ECHO") || strings.Contains(string(report), "192.0.2.54") || strings.Contains(string(report), "nested_secret") {
		t.Fatal("report disclosed source values")
	}
	var actual AdGuardImport
	if err = json.Unmarshal(report, &actual); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{}
	for _, field := range actual.Fields {
		fields[field.Source] = field.Status
	}
	if fields["dns.cache_enabled"] != "mapped" || fields["dns.cache_size"] != "review" || fields["new_feature"] != "review" || fields["querylog.interval"] != "mapped" || fields["users"] != "review" {
		t.Fatalf("coverage: %v", fields)
	}
}

func TestAdGuardRuleBudgetAndMergedSettings(t *testing.T) {
	var src strings.Builder
	src.WriteString("defaults: &defaults {cache_enabled: false}\ndns: {<<: *defaults, upstream_dns: [192.0.2.2]}\nuser_rules:\n")
	for i := range 4102 {
		fmt.Fprintf(&src, "- '||r%d.test^'\n", i)
	}
	plan, err := PreviewAdGuard(strings.NewReader(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	if plan.cfg.Server.Enabled || plan.cfg.Advanced.Cache.Enabled || plan.CustomRules != 4096 {
		t.Fatalf("incomplete profile or YAML merge not handled: enabled=%t cache=%t rules=%d", plan.cfg.Server.Enabled, plan.cfg.Advanced.Cache.Enabled, plan.CustomRules)
	}
	if idx, ok := plan.fieldIndex["dns.cache_enabled"]; !ok || plan.Fields[idx].Status != "mapped" {
		t.Fatal("inherited YAML setting missing from report")
	}
}

func TestAdGuardImportFailClosedAndRedactedErrors(t *testing.T) {
	for _, source := range []string{
		"dns: {upstream_dns_file: /private/file, upstream_dns: [192.0.2.1]}",
		"dns: {upstream_dns: [quic://dns.example]}",
	} {
		plan, err := PreviewAdGuard(strings.NewReader(source))
		if err != nil {
			t.Fatal(err)
		}
		path, err := plan.WriteNewProfile(filepath.Join(t.TempDir(), "migration"))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := ReadValidated(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Server.Enabled || len(cfg.DNS.Domestic) > 0 || len(cfg.DNS.Remote) > 0 || len(cfg.DNS.Bootstrap) > 0 {
			t.Fatal("unsupported upstream introduced an active default")
		}
	}
	for _, source := range []string{
		"dns: {cache_enabled: DO-NOT-ECHO}",
		"dns: {}\n---\nusers: [{password: DO-NOT-ECHO}]",
		"dns: {upstream_dns: {password: DO-NOT-ECHO}}",
	} {
		if _, err := PreviewAdGuard(strings.NewReader(source)); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatalf("invalid or sensitive error: %v", err)
		}
	}
	plan, err := PreviewAdGuard(strings.NewReader(`dns: {upstream_dns: [192.0.2.1]}
querylog: {file_enabled: true, enabled: true, ignored_enabled: true, ignored: [private.example]}
`))
	if err != nil || plan.cfg.Log.QueryPrivacy != "off" || plan.cfg.Log.PersistQueries {
		t.Fatal("query exclusions lost during migration")
	}
}
