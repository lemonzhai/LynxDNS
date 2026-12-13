package config

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/lynxdns/lynxdns-core/internal/filters"
)

// The identifiers are interoperable with the blocked-services import. The
// local DNS suffixes are independent of subscriptions and require no network.
type ServiceInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Group   string   `json:"group"`
	Domains []string `json:"domains"`
}

//go:embed services.txt
var serviceText string
var services, byServiceID = loadServices()

func loadServices() ([]ServiceInfo, map[string]ServiceInfo) {
	var catalog []ServiceInfo
	index := make(map[string]ServiceInfo)
	group := ""
	for line := range strings.SplitSeq(serviceText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			group = line[1 : len(line)-1]
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) != 3 || group == "" || parts[0] == "" || index[parts[0]].ID != "" {
			panic("invalid bundled service: " + line)
		}
		item := ServiceInfo{ID: parts[0], Name: parts[1], Group: group, Domains: strings.Fields(parts[2])}
		for _, v := range item.Domains {
			name := strings.TrimLeft(v, "=!")
			if !strings.Contains(name, ".") || filters.NormalizeDomain(name) != name {
				panic("invalid bundled service domain: " + v)
			}
		}
		catalog = append(catalog, item)
		index[item.ID] = item
	}
	return catalog, index
}

func ServiceCatalog() []ServiceInfo {
	out := slices.Clone(services)
	for i := range out {
		out[i].Domains = slices.Clone(out[i].Domains)
	}
	return out
}
func KnownService(id string) bool { _, ok := byServiceID[id]; return ok }

// Days are 0 (Sunday) through 6 (Saturday). A cross-midnight interval belongs
// to its starting day. Intervals are half-open and combined by union.
type WeeklyWindow struct {
	Days  []int  `yaml:"days" json:"days"`
	Start string `yaml:"start" json:"start"`
	End   string `yaml:"end" json:"end"`
}
type WeeklySchedule struct {
	Mode     string         `yaml:"mode,omitempty" json:"mode"`
	TimeZone string         `yaml:"time_zone,omitempty" json:"time_zone"`
	Windows  []WeeklyWindow `yaml:"windows,omitempty" json:"windows"`
}

func (s WeeklySchedule) clone() WeeklySchedule {
	s.Windows = slices.Clone(s.Windows)
	for i := range s.Windows {
		s.Windows[i].Days = slices.Clone(s.Windows[i].Days)
	}
	return s
}

type weekMatcher struct {
	zone   *time.Location
	except bool
	bits   [158]uint64
}

func (s WeeklySchedule) compile() (*weekMatcher, error) {
	zone := time.Local
	if s.TimeZone != "" && s.TimeZone != "Local" {
		if len(s.TimeZone) > 100 {
			return nil, fmt.Errorf("invalid weekly time zone")
		}
		var err error
		zone, err = time.LoadLocation(s.TimeZone)
		if err != nil {
			return nil, fmt.Errorf("invalid weekly time zone")
		}
	}
	if s.Mode == "" || s.Mode == "always" {
		if len(s.Windows) != 0 {
			return nil, fmt.Errorf("weekly hours require only or except mode")
		}
		return nil, nil
	}
	if (s.Mode != "only" && s.Mode != "except") || len(s.Windows) == 0 || len(s.Windows) > 64 {
		return nil, fmt.Errorf("invalid weekly schedule")
	}
	m := &weekMatcher{zone: zone, except: s.Mode == "except"}
	for _, w := range s.Windows {
		a, e := clockMinute(w.Start)
		b, f := clockMinute(w.End)
		if w.End == "24:00" {
			b, f = 1440, nil
		}
		if e != nil || f != nil || a == b || len(w.Days) == 0 || len(w.Days) > 7 {
			return nil, fmt.Errorf("weekly window needs weekdays and two distinct HH:MM times")
		}
		if b < a {
			b += 1440
		}
		for _, d := range w.Days {
			if d < 0 || d > 6 {
				return nil, fmt.Errorf("invalid weekday")
			}
			for i := a; i < b; i++ {
				bit := (d*1440 + i) % 10080
				m.bits[bit/64] |= 1 << uint(bit%64)
			}
		}
	}
	return m, nil
}
func (m *weekMatcher) active(now time.Time) bool {
	if m == nil {
		return true
	}
	t := now.In(m.zone)
	bit := int(t.Weekday())*1440 + t.Hour()*60 + t.Minute()
	return (m.bits[bit/64]&(1<<uint(bit%64)) != 0) != m.except
}

type ServicePolicy struct {
	IDs      []string       `yaml:"ids" json:"ids"`
	Schedule WeeklySchedule `yaml:"schedule,omitempty" json:"schedule"`
}

func (p *ServicePolicy) clone() *ServicePolicy {
	if p == nil {
		return nil
	}
	return &ServicePolicy{IDs: slices.Clone(p.IDs), Schedule: p.Schedule.clone()}
}

type serviceRule struct {
	id         string
	exact      bool
	exclusions []string
}
type serviceIndex struct {
	ids      map[string]bool
	byDomain map[string][]serviceRule
	schedule *weekMatcher
}

func (p *ServicePolicy) compile() (*serviceIndex, error) {
	if p == nil {
		return nil, nil
	}
	week, err := p.Schedule.compile()
	if err != nil {
		return nil, err
	}
	if len(p.IDs) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	index := &serviceIndex{ids: seen, byDomain: make(map[string][]serviceRule), schedule: week}
	for _, id := range p.IDs {
		item, ok := byServiceID[id]
		if !ok || seen[id] {
			return nil, fmt.Errorf("unknown or duplicate blocked service %q", id)
		}
		seen[id] = true
		var excluded []string
		for _, raw := range item.Domains {
			if domain, ok := strings.CutPrefix(raw, "!"); ok {
				excluded = append(excluded, domain)
			}
		}
		for _, raw := range item.Domains {
			if strings.HasPrefix(raw, "!") {
				continue
			}
			domain, exact := strings.CutPrefix(raw, "=")
			index.byDomain[domain] = append(index.byDomain[domain], serviceRule{id: id, exact: exact, exclusions: excluded})
		}
	}
	return index, nil
}

func (p EffectiveClientPolicy) HasServices() bool { return p.services != nil }

func (p EffectiveClientPolicy) ServiceMatch(name string, now time.Time) string {
	if p.services == nil || !p.services.schedule.active(now) {
		return ""
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	for suffix := name; suffix != ""; {
		for _, rule := range p.services.byDomain[suffix] {
			if rule.exact && suffix != name {
				continue
			}
			if slices.ContainsFunc(rule.exclusions, func(e string) bool { return name == e || strings.HasSuffix(name, "."+e) }) {
				continue
			}
			return rule.id
		}
		_, suffix, _ = strings.Cut(suffix, ".")
	}
	return ""
}
