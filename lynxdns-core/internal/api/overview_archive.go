package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

const (
	overviewHour    = int64(time.Hour / time.Second)
	defaultDays     = 7
	maxRetention    = storage.MaxOverviewRetentionDays
	maxPendingHours = 4
	maxHourJSON     = 128 << 10
)

type retentionSettings = storage.OverviewRetention

var errClearedOverviewHour = errors.New("overview hour was cleared")

type hourCounts struct {
	Metric  metricCounts               `json:"metric"`
	Actions map[resolver.Action]uint64 `json:"actions"`
}

type trackedNames struct {
	Names map[string]uint64 `json:"names"`
	bytes int
}

func (t *trackedNames) add(name string, count uint64, budget int) bool {
	if name == "" {
		return true
	}
	if existing, ok := t.Names[name]; ok {
		t.Names[name] = existing + count
		return true
	}
	// Account for the encoded key, number and map entry as well as its text.
	size := len(name) + 24
	if t.bytes+size > budget {
		return false
	}
	if t.Names == nil {
		t.Names = make(map[string]uint64)
	}
	t.Names[name], t.bytes = count, t.bytes+size
	return true
}

func (t *trackedNames) resetSize() {
	for name := range t.Names {
		t.bytes += len(name) + 24
	}
}

type hourRankings struct {
	Clients trackedNames `json:"clients"`
	Domains trackedNames `json:"domains"`
	Blocked trackedNames `json:"blocked"`
	Limited bool         `json:"limited,omitempty"`
}

func (r hourRankings) clone() hourRankings {
	r.Clients.Names = maps.Clone(r.Clients.Names)
	r.Domains.Names = maps.Clone(r.Domains.Names)
	r.Blocked.Names = maps.Clone(r.Blocked.Names)
	return r
}

func (r *hourRankings) merge(other hourRankings) {
	merge := func(dst *trackedNames, src trackedNames) {
		for name, count := range src.Names {
			if !dst.add(name, count, 512<<10) {
				r.Limited = true
			}
		}
	}
	merge(&r.Clients, other.Clients)
	merge(&r.Domains, other.Domains)
	merge(&r.Blocked, other.Blocked)
	r.Limited = r.Limited || other.Limited
}

type archivedHour struct {
	Hour       int64        `json:"hour"`
	Generation uint64       `json:"generation,omitempty"`
	Counts     hourCounts   `json:"counts"`
	Rankings   hourRankings `json:"rankings"`
	dirty      bool
}

func (h archivedHour) clone() archivedHour {
	h.Counts.Actions = maps.Clone(h.Counts.Actions)
	h.Rankings = h.Rankings.clone()
	return h
}

type rankingCache struct {
	from, until int64
	index       uint64
	ranks       hourRankings
	readError   bool
}

// OverviewArchive batches aggregate data. The DNS path changes memory under mu;
// file access and retention changes take diskMu, and never hold mu during I/O.
type OverviewArchive struct {
	dir       string
	diskMu    sync.Mutex
	mu        sync.Mutex
	settings  retentionSettings
	pending   map[int64]*archivedHour
	saved     map[int64]hourCounts // diskMu
	index     uint64               // diskMu
	prunedAt  int64                // diskMu
	cache     rankingCache         // diskMu
	latest    int64                // mu
	writeErr  error                // diskMu
	readError bool                 // diskMu
	dropped   bool                 // mu
}

func openOverviewArchive(dir string, now time.Time) (*OverviewArchive, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	a := &OverviewArchive{dir: dir, settings: retentionSettings{Days: defaultDays}, pending: make(map[int64]*archivedHour), saved: make(map[int64]hourCounts), latest: overviewHourAt(now)}
	d, err := os.ReadFile(a.settingsPath())
	if err == nil {
		if json.Unmarshal(d, &a.settings) != nil || !validRetention(a.settings.Days) || a.settings.FirstHour%overviewHour != 0 {
			return nil, errors.New("invalid overview retention settings")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := a.prune(now); err != nil {
		a.writeErr = err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	from := max(retentionStart(now, a.settings.Days), a.settings.FirstHour)
	for _, entry := range entries {
		hour, ok := parseHourFile(entry)
		if !ok || hour < from {
			continue
		}
		data, err := a.readHour(hour)
		if errors.Is(err, errClearedOverviewHour) {
			a.writeErr = errors.Join(a.writeErr, a.removeHour(hour))
			continue
		}
		if err != nil {
			a.readError = true
			continue
		}
		a.saved[hour] = data.Counts
		if hour == a.latest {
			a.pending[hour] = data
		}
	}
	return a, nil
}

func (a *OverviewArchive) settingsPath() string { return filepath.Join(a.dir, "retention.json") }

func overviewHourAt(t time.Time) int64 { return t.Truncate(time.Hour).Unix() }

func retentionStart(t time.Time, days int) int64 {
	return overviewHourAt(t.Add(-time.Duration(days) * 24 * time.Hour))
}

func validRetention(days int) bool { return days >= 1 && days <= maxRetention }

func hourFile(hour int64) string { return fmt.Sprintf("hour-%d.json.gz", hour) }

func parseHourFile(entry os.DirEntry) (int64, bool) {
	if !entry.Type().IsRegular() {
		return 0, false
	}
	name := entry.Name()
	hour, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(name, "hour-"), ".json.gz"), 10, 64)
	return hour, err == nil && hour > 0 && hour%overviewHour == 0 && hourFile(hour) == name
}

func (a *OverviewArchive) readHour(hour int64) (*archivedHour, error) {
	f, err := os.Open(filepath.Join(a.dir, hourFile(hour)))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, maxHourJSON+1))
	var h archivedHour
	if err != nil || len(data) > maxHourJSON || json.Unmarshal(data, &h) != nil || h.Hour != hour || h.Counts.Metric.Queries == 0 || h.Counts.Actions == nil {
		return nil, fmt.Errorf("invalid overview hour %d", hour)
	}
	if h.Generation != a.settings.Generation {
		return nil, errClearedOverviewHour
	}
	h.Rankings.Clients.resetSize()
	h.Rankings.Domains.resetSize()
	h.Rankings.Blocked.resetSize()
	return &h, nil
}

func (a *OverviewArchive) saveHour(h archivedHour) error {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(h); err != nil {
		return err
	}
	if data.Len() > maxHourJSON {
		return fmt.Errorf("overview hour exceeds storage limit")
	}
	var compressed bytes.Buffer
	z, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		return err
	}
	_, err = z.Write(data.Bytes())
	if err = errors.Join(err, z.Close()); err != nil {
		return err
	}
	return storage.WriteFile(filepath.Join(a.dir, hourFile(h.Hour)), compressed.Bytes())
}

func blockedAction(action resolver.Action) bool {
	return action == resolver.ActionAdBlock || action == resolver.ActionRuleBlock || action == resolver.ActionLeakBlock
}

func (a *OverviewArchive) record(at time.Time, sample resolver.ResolutionSample, success bool, domain, client string) {
	hour := overviewHourAt(at)
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	if host, _, err := net.SplitHostPort(client); err == nil {
		client = host
	}
	if ip := net.ParseIP(client); ip != nil {
		client = ip.String()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if hour < a.settings.FirstHour {
		return
	}
	h := a.pending[hour]
	if h == nil {
		// Only reopen the current hour. A backward wall-clock change must not
		// overwrite a completed archive file with a partial hour.
		if hour < a.latest {
			return
		}
		if len(a.pending) >= maxPendingHours {
			a.dropped = true
			return
		}
		h = &archivedHour{Hour: hour, Generation: a.settings.Generation, Counts: hourCounts{Actions: make(map[resolver.Action]uint64)}}
		a.pending[hour] = h
		a.latest = hour
	}
	action := sample.Action
	if action == "" {
		action = resolver.ActionDefault
	}
	h.Counts.Metric.record(sample.Elapsed, success, sample.Timeout, sample.Cached)
	h.Counts.Actions[action]++
	clientsOK := h.Rankings.Clients.add(client, 1, 2<<10)
	domainsOK := h.Rankings.Domains.add(domain, 1, 16<<10)
	blocksOK := !blockedAction(action) || h.Rankings.Blocked.add(domain, 1, 8<<10)
	h.Rankings.Limited = h.Rankings.Limited || !clientsOK || !domainsOK || !blocksOK
	h.dirty = true
}

func (a *OverviewArchive) writeSettings(settings retentionSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return storage.WriteFile(a.settingsPath(), data)
}

func (a *OverviewArchive) saveSettings(settings retentionSettings) error {
	if err := a.writeSettings(settings); err != nil {
		return err
	}
	a.mu.Lock()
	a.settings = settings
	for hour := range a.pending {
		if hour < settings.FirstHour {
			delete(a.pending, hour)
		}
	}
	a.mu.Unlock()
	return nil
}

func (m *Metrics) clearOverview(now func() time.Time) error {
	a := m.overview
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	files, err := os.ReadDir(a.dir)
	if err != nil {
		return err
	}
	settings := a.settings
	started := now()
	settings.Generation++
	settings.FirstHour = overviewHourAt(started)
	// Commit the clear before deleting files so an interrupted cleanup cannot revive them.
	if err := a.writeSettings(settings); err != nil {
		return err
	}

	m.mu.Lock()
	a.mu.Lock()
	a.settings = settings
	a.latest = settings.FirstHour
	a.dropped = false
	clear(a.pending)
	clear(m.buckets[:])
	m.clearedAt = started
	a.mu.Unlock()
	m.mu.Unlock()

	clear(a.saved)
	a.index++
	a.cache = rankingCache{}
	a.prunedAt = 0
	a.readError = false
	a.writeErr = nil
	for _, file := range files {
		if hour, ok := parseHourFile(file); ok {
			a.writeErr = errors.Join(a.writeErr, a.removeHour(hour))
		}
	}
	return nil
}

func (a *OverviewArchive) setRetention(days int, now time.Time) error {
	if !validRetention(days) {
		return errors.New("retention must be between 1 and 90 days")
	}
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	if days == a.settings.Days {
		return nil
	}
	settings := a.settings
	settings.Days = days
	settings.FirstHour = max(retentionStart(now, days), retentionStart(now, a.settings.Days), a.settings.FirstHour)
	if err := a.saveSettings(settings); err != nil {
		return err
	}
	// The persisted cutoff also excludes old files if deletion is delayed.
	a.writeErr = a.prune(now)
	return nil
}

func (a *OverviewArchive) removeHour(hour int64) error {
	err := os.Remove(filepath.Join(a.dir, hourFile(hour)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// prune runs with diskMu held, or before the archive is shared.
func (a *OverviewArchive) prune(now time.Time) error {
	first := max(retentionStart(now, a.settings.Days), a.settings.FirstHour)
	if a.prunedAt == first {
		return nil
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		hour, ok := parseHourFile(entry)
		if !ok || hour >= first {
			continue
		}
		if a.settings.FirstHour < first {
			settings := a.settings
			settings.FirstHour = first
			if err := a.saveSettings(settings); err != nil {
				return err
			}
		}
		if err := a.removeHour(hour); err != nil {
			return err
		}
		delete(a.saved, hour)
		a.index++
	}
	a.prunedAt = first
	return nil
}

func (a *OverviewArchive) flush(now time.Time) error {
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	first := max(retentionStart(now, a.settings.Days), a.settings.FirstHour)
	current := overviewHourAt(now)
	a.mu.Lock()
	var dirty []archivedHour
	for hour, h := range a.pending {
		switch {
		case hour < first:
			delete(a.pending, hour)
		case h.dirty:
			dirty = append(dirty, h.clone())
		case hour < current:
			delete(a.pending, hour)
			a.index++
		}
	}
	a.mu.Unlock()
	var err error
	for _, copy := range dirty {
		if saveErr := a.saveHour(copy); saveErr != nil {
			err = errors.Join(err, saveErr)
			continue
		}
		a.saved[copy.Hour] = copy.Counts
		a.mu.Lock()
		if h := a.pending[copy.Hour]; h.Counts.Metric.Queries == copy.Counts.Metric.Queries {
			h.dirty = false
			if copy.Hour < current {
				delete(a.pending, copy.Hour)
				a.index++
			}
		}
		a.mu.Unlock()
	}
	a.writeErr = errors.Join(err, a.prune(now))
	return a.writeErr
}
