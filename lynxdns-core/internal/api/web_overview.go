package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

type overviewRank struct {
	Name  string `json:"name"`
	Count uint64 `json:"count"`
}

type overviewWindow struct {
	From        int64          `json:"from"`
	To          int64          `json:"to"`
	StepSeconds int64          `json:"step_seconds"`
	Points      []*metricPoint `json:"points"`
}

type blockCounts struct {
	Ad   uint64 `json:"ad"`
	Rule uint64 `json:"rule"`
	Leak uint64 `json:"leak"`
}

type overviewBucket struct {
	metricCounts
	blocks blockCounts
}

type overviewSnapshot struct {
	RetentionDays   int                        `json:"retention_days"`
	CanConfigure    bool                       `json:"can_configure"`
	StorageProblem  bool                       `json:"storage_problem"`
	RankingsLimited bool                       `json:"rankings_limited"`
	Totals          *metricPoint               `json:"totals"`
	Window          overviewWindow             `json:"window"`
	Actions         map[resolver.Action]uint64 `json:"by_action"`
	Clients         []overviewRank             `json:"clients"`
	Domains         []overviewRank             `json:"domains"`
	BlockedDomains  []overviewRank             `json:"blocked_domains"`
}

func topOverviewNames(names trackedNames) []overviewRank {
	result := make([]overviewRank, 0, len(names.Names))
	for name, count := range names.Names {
		result = append(result, overviewRank{Name: name, Count: count})
	}
	slices.SortFunc(result, func(a, b overviewRank) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return result[:min(10, len(result))]
}

func (a *OverviewArchive) readHistoricalRankings(from, until int64, pending map[int64]archivedHour) rankingCache {
	if a.cache.from == from && a.cache.until == until && a.cache.index == a.index && !a.cache.readError {
		return a.cache
	}
	cached := rankingCache{from: from, until: until, index: a.index}
	for hour := until - overviewHour; hour >= from; hour -= overviewHour {
		if _, ok := a.saved[hour]; !ok {
			continue
		}
		if _, exists := pending[hour]; exists {
			continue
		}
		data, err := a.readHour(hour)
		if errors.Is(err, errClearedOverviewHour) {
			continue
		}
		if err != nil {
			cached.readError = true
			continue
		}
		cached.ranks.merge(data.Rankings)
	}
	a.cache = cached
	return cached
}

func (a *OverviewArchive) snapshot(now time.Time) overviewSnapshot {
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	days := a.settings.Days
	from := retentionStart(now, days)
	first := max(from, a.settings.FirstHour)
	current := overviewHourAt(now)
	a.mu.Lock()
	pending := make(map[int64]archivedHour, len(a.pending))
	for hour, data := range a.pending {
		if hour >= first && hour <= current {
			pending[hour] = data.clone()
		}
	}
	dropped := a.dropped
	a.mu.Unlock()

	stride := overviewHour
	for (current-from)/stride >= 180 {
		stride *= 2
	}
	groups := make([]overviewBucket, (current-from)/stride+1)
	result := overviewSnapshot{
		RetentionDays: days,
		Actions:       make(map[resolver.Action]uint64),
		Window: overviewWindow{
			From: from * 1000, To: now.UnixMilli(), StepSeconds: stride,
			Points: make([]*metricPoint, len(groups)),
		},
	}
	cached := a.readHistoricalRankings(first, current, pending)
	result.StorageProblem = a.readError || a.writeErr != nil || dropped || cached.readError
	rankings := cached.ranks.clone()
	var totals metricCounts
	add := func(hour int64, counts hourCounts) {
		group := &groups[(hour-from)/stride]
		group.merge(counts.Metric)
		group.blocks.Ad += counts.Actions[resolver.ActionAdBlock]
		group.blocks.Rule += counts.Actions[resolver.ActionRuleBlock]
		group.blocks.Leak += counts.Actions[resolver.ActionLeakBlock]
		totals.merge(counts.Metric)
		for action, count := range counts.Actions {
			result.Actions[action] += count
		}
	}
	for hour, data := range pending {
		add(hour, data.Counts)
		rankings.merge(data.Rankings)
	}
	for hour, counts := range a.saved {
		if _, exists := pending[hour]; !exists && hour >= first && hour <= current {
			add(hour, counts)
		}
	}
	for i, group := range groups {
		if group.Queries > 0 {
			start := from + int64(i)*stride
			point := group.point(start, max(1, min(stride, now.Unix()-start)))
			point.Blocks = &groups[i].blocks
			result.Window.Points[i] = point
		}
	}
	result.Totals = totals.point(from, int64(days)*24*overviewHour)
	result.RankingsLimited = rankings.Limited
	result.Clients = topOverviewNames(rankings.Clients)
	result.Domains = topOverviewNames(rankings.Domains)
	result.BlockedDomains = topOverviewNames(rankings.Blocked)
	return result
}

// StartOverview opens storage before DNS accepts requests. The returned function
// stops periodic writes and flushes the last batch during graceful shutdown.
func (m *Metrics) StartOverview(dir string, report func(error)) (func(), error) {
	archive, err := openOverviewArchive(dir, time.Now())
	if err != nil {
		return func() {}, err
	}
	m.overview = archive
	stop, done := make(chan struct{}), make(chan struct{})
	flush := func() {
		if err := archive.flush(time.Now()); err != nil {
			report(err)
		}
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				flush()
			case <-stop:
				flush()
				return
			}
		}
	}()
	return func() { close(stop); <-done }, nil
}

func (w *WebServer) clearOverviewStatistics(out http.ResponseWriter, _ *http.Request) {
	if w.metrics == nil || w.metrics.overview == nil {
		writeError(out, http.StatusServiceUnavailable, "统计存储不可用，请检查 LynxDNS 运行日志")
		return
	}
	if err := w.metrics.clearOverview(time.Now); err != nil {
		writeError(out, http.StatusInternalServerError, "无法清空统计")
		return
	}
	writeOK(out, nil)
}

func (w *WebServer) getOverview(out http.ResponseWriter, r *http.Request) {
	if w.metrics == nil || w.metrics.overview == nil {
		writeError(out, http.StatusServiceUnavailable, "统计存储不可用，请检查 LynxDNS 运行日志")
		return
	}
	view := w.metrics.overview.snapshot(time.Now())
	switch w.api.cfg.Get().Log.QueryPrivacy {
	case "redacted", "off":
		view.Clients, view.Domains, view.BlockedDomains = []overviewRank{}, []overviewRank{}, []overviewRank{}
	}
	_, session, _ := w.session(r)
	view.CanConfigure = !session.observer
	writeOK(out, view)
}

func (w *WebServer) setOverviewRetention(out http.ResponseWriter, r *http.Request) {
	if w.metrics == nil || w.metrics.overview == nil {
		writeError(out, http.StatusServiceUnavailable, "统计存储不可用，请检查 LynxDNS 运行日志")
		return
	}
	var in struct {
		Days int `json:"retention_days"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil || !validRetention(in.Days) || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		writeError(out, http.StatusBadRequest, "统计保留周期必须是 1 至 90 天的整数")
		return
	}
	if err := w.metrics.overview.setRetention(in.Days, time.Now()); err != nil {
		writeError(out, http.StatusInternalServerError, "无法保存统计保留设置")
		return
	}
	writeOK(out, nil)
}
