package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
)

// Optional third-party data stays outside the executable. Ignore remote
// presentation fields, reject unsupported actions and publish only complete
// snapshots. A missing or corrupt snapshot never suppresses the offline set.
const RegistryLimit = 2 << 20
const ServiceRegistryURL = "https://adguardteam.github.io/HostlistsRegistry/assets/services.json"

type ServiceRegistry struct {
	Count    int       `json:"count"`
	SHA256   string    `json:"sha256"`
	Updated  time.Time `json:"updated_at"`
	catalog  []ServiceInfo
	suffix   map[string][]string
	patterns []servicePattern
}
type servicePattern struct {
	id   string
	view filters.Evaluation
}

// Only permit known brand TLDs as whole-zone suffixes. Generic public
// TLDs must never be enabled as a side effect of choosing one service.
func brandZone(id, domain string) bool {
	switch id {
	case "amazon":
		switch domain {
		case "amazon", "aws", "imdb", "kindle", "xn--cckwcxetd", "xn--jlq480n2rg", "yamaxun", "zappos":
			return true
		}
	case "youtube", "skype":
		return id == domain
	}
	return false
}

func CompileServiceRegistry(raw []byte, stamp time.Time) (*ServiceRegistry, error) {
	var feed struct {
		Rows []struct {
			ID    string   `json:"id"`
			Rules []string `json:"rules"`
		} `json:"blocked_services"`
	}
	if len(raw) > RegistryLimit || json.Unmarshal(raw, &feed) != nil || len(feed.Rows) > 1024 {
		return nil, errors.New("invalid service data")
	}
	digest := sha256.Sum256(raw)
	dir := &ServiceRegistry{Updated: stamp.UTC(), SHA256: hex.EncodeToString(digest[:]), suffix: make(map[string][]string)}
	rows := map[string][]string{}
	patterns := 0
	for _, row := range feed.Rows {
		if !KnownService(row.ID) {
			continue
		}
		if _, dup := rows[row.ID]; dup || len(row.Rules) == 0 || len(row.Rules) > 4096 {
			return nil, errors.New("missing or duplicate service rules")
		}
		rows[row.ID] = row.Rules
		var extra []string
		for _, rule := range row.Rules {
			dir.Count++
			if rule == "" || len(rule) > 1024 || strings.ContainsAny(rule, "\r\n\x00") || dir.Count > 32768 {
				return nil, errors.New("invalid service rule size")
			}
			if row.ID == "icloud_private_relay" {
				continue
			} // kept exact and local
			if rawName, ok := strings.CutPrefix(rule, "||"); ok && strings.HasSuffix(rawName, "^") {
				if name := filters.NormalizeDomain(strings.TrimSuffix(rawName, "^")); name != "" && (strings.Contains(name, ".") || brandZone(row.ID, name)) {
					dir.suffix[name] = append(dir.suffix[name], row.ID)
					continue
				}
			}
			mask, mod, _ := strings.Cut(rule, "$")
			if !strings.Contains(mask, ".") || strings.HasPrefix(mask, "@@") ||
				(mod != "" && !strings.HasPrefix(mod, "dnstype=") && !strings.HasPrefix(mod, "denyallow=")) ||
				strings.Contains(mod, ",") || strings.ContainsAny(mask, " \t#") {
				return nil, fmt.Errorf("unsupported rule in service %s", row.ID)
			}
			patterns++
			if patterns > 512 {
				return nil, errors.New("too many service patterns")
			}
			extra = append(extra, rule)
		}
		if len(extra) != 0 {
			rules, issue := filters.CompileCustomRules(strings.Join(extra, "\n"))
			if issue != nil || rules.Count() != len(extra) {
				return nil, fmt.Errorf("invalid service rules for %s", row.ID)
			}
			dir.patterns = append(dir.patterns, servicePattern{id: row.ID, view: (*filters.Store)(nil).Evaluation(nil, rules, filters.Client{})})
		}
	}
	dir.catalog = ServiceCatalog()
	for i, svc := range dir.catalog {
		if len(rows[svc.ID]) == 0 {
			return nil, fmt.Errorf("incomplete service catalog: %s", svc.ID)
		}
		if svc.ID == "icloud_private_relay" {
			if len(rows[svc.ID]) != len(svc.Domains) {
				return nil, errors.New("unexpected relay policy")
			}
			for _, v := range svc.Domains {
				if !slices.Contains(rows[svc.ID], "||"+strings.TrimPrefix(v, "=")+"^$dnsrewrite=NXDOMAIN;;") {
					return nil, errors.New("unexpected relay target")
				}
			}
		} else {
			dir.catalog[i].Domains = rows[svc.ID]
		}
	}
	return dir, nil
}

func (d *ServiceRegistry) Catalog() []ServiceInfo {
	if d == nil {
		return ServiceCatalog()
	}
	out := slices.Clone(d.catalog)
	for i := range out {
		out[i].Domains = slices.Clone(out[i].Domains)
	}
	return out
}

func (p EffectiveClientPolicy) MatchRegisteredService(domain string, qtype uint16, when time.Time, d *ServiceRegistry) string {
	if d == nil {
		return p.ServiceMatch(domain, when)
	}
	if p.services == nil || !p.services.schedule.active(when) {
		return ""
	}
	name := strings.ToLower(strings.TrimSuffix(domain, "."))
	if p.services.ids["icloud_private_relay"] {
		switch name {
		case "mask.icloud.com", "mask-h2.icloud.com", "mask-canary.icloud.com":
			return "icloud_private_relay"
		}
	}
	for suffix := name; suffix != ""; {
		for _, id := range d.suffix[suffix] {
			if p.services.ids[id] {
				return id
			}
		}
		_, suffix, _ = strings.Cut(suffix, ".")
	}
	for _, entry := range d.patterns {
		if p.services.ids[entry.id] && entry.view.Decide(name, qtype).Action == filters.ActionBlock {
			return entry.id
		}
	}
	return ""
}
