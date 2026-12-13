package resolver

import (
	"context"
	"slices"
	"strings"
	"time"
)

const QueryHistoryCapacity = 1000
const legacyHistoryLimit = 200

type QueryHistoryFilter struct {
	Domain, Client, Type, Action, Upstream string
}

type QueryHistoryEntry struct {
	ID uint64 `json:"id,string"`
	QueryLog
}

type QueryHistoryPage struct {
	Entries    []QueryHistoryEntry `json:"entries"`
	NextBefore uint64              `json:"next_before,string,omitempty"`
	Archive    QueryArchiveStatus  `json:"archive"`
}

func (r *Resolver) recordQuery(ql QueryLog) {
	r.histMu.Lock()
	defer r.histMu.Unlock()
	cfg, ok := r.queryLogConfig.Load().(queryLogCfg)
	if ok {
		if cfg.privacy == "off" {
			return
		}
		ql = redactQuery(ql, cfg.privacy)
	}
	slot := r.querySequence % QueryHistoryCapacity
	if old := r.queryHistory[slot]; old != nil && old.Timestamp.After(r.queryEvictedThrough) {
		r.queryEvictedThrough = old.Timestamp
	}
	r.queryHistory[slot] = &ql
	r.querySequence++
	if !cfg.persist {
		r.historyFile.lastUnpersisted = r.querySequence
	} else if r.querySequence%queryFlushBatch == 0 {
		select {
		case r.historyFile.wake <- struct{}{}:
		default:
		}
	}
}

func redactQuery(ql QueryLog, privacy string) QueryLog {
	if privacy == "redacted" {
		ql.Domain, ql.ClientIP, ql.ServerUsed, ql.MatchedRule = "", "", "", ""
		ql.ResultIPs = nil
	}
	return ql
}

func (r *Resolver) oldestQueryLocked() uint64 {
	return max(r.queryFloor, r.querySequence-min(r.querySequence, QueryHistoryCapacity))
}

func (r *Resolver) queryPrivacy() string {
	cfg, _ := r.queryLogConfig.Load().(queryLogCfg)
	return cfg.privacy
}

func (r *Resolver) queryCutoff() time.Time {
	if cfg, ok := r.queryLogConfig.Load().(queryLogCfg); ok && cfg.retention > 0 {
		return time.Now().Add(-cfg.retention)
	}
	return time.Time{}
}

// GetRecentQueries keeps the original chronological order and limit for legacy callers.
func (r *Resolver) GetRecentQueries(limit int) []QueryLog {
	r.histMu.Lock()
	defer r.histMu.Unlock()
	privacy := r.queryPrivacy()
	if privacy == "off" {
		return []QueryLog{}
	}
	n := min(r.querySequence-r.oldestQueryLocked(), legacyHistoryLimit)
	if limit > 0 {
		n = min(n, uint64(limit))
	}
	out := make([]QueryLog, 0, n)
	cutoff := r.queryCutoff()
	for index := r.querySequence - n; index < r.querySequence; index++ {
		row := r.queryHistory[index%QueryHistoryCapacity]
		if !row.Timestamp.Before(cutoff) {
			out = append(out, redactQuery(*row, privacy))
		}
	}
	return out
}

// GetQueryHistory uses a sequence cursor, so new queries cannot shift older pages.
func (r *Resolver) GetQueryHistory(before uint64, limit int, filter QueryHistoryFilter) QueryHistoryPage {
	page, _ := r.ReadQueryHistory(context.Background(), before, limit, filter)
	return page
}

func (f QueryHistoryFilter) matches(row QueryLog) bool {
	return (f.Domain == "" || strings.Contains(strings.ToLower(row.Domain), f.Domain)) &&
		(f.Client == "" || strings.Contains(strings.ToLower(row.ClientIP), f.Client)) &&
		(f.Type == "" || strings.EqualFold(row.Type, f.Type)) &&
		(f.Action == "" || string(row.Action) == f.Action) &&
		(f.Upstream == "" || strings.Contains(strings.ToLower(row.ServerUsed), f.Upstream))
}

func (r *Resolver) ReadQueryHistory(ctx context.Context, before uint64, limit int, filter QueryHistoryFilter) (page QueryHistoryPage, err error) {
	filter.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(filter.Domain), "."))
	filter.Client = strings.ToLower(strings.TrimSpace(filter.Client))
	filter.Type = strings.ToUpper(strings.TrimSpace(filter.Type))
	filter.Action = strings.ToLower(strings.TrimSpace(filter.Action))
	filter.Upstream = strings.ToLower(strings.TrimSpace(filter.Upstream))
	limit = min(max(limit, 1), 100)
	page.Entries = make([]QueryHistoryEntry, 0, limit)

	f := &r.historyFile
	f.mu.Lock()
	cfg := r.archiveConfig()
	generation := f.generation
	page.Archive = f.status(cfg)
	f.mu.Unlock()
	if cfg.privacy == "off" {
		return page, nil
	}
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		current := r.archiveConfig()
		if f.generation != generation || current.privacy != cfg.privacy || current.persist != cfg.persist {
			page = QueryHistoryPage{Entries: []QueryHistoryEntry{}, Archive: f.status(current)}
		}
	}()
	cutoff := r.queryCutoff()
	add := func(id uint64, row QueryLog) bool {
		if len(page.Entries) == limit {
			page.NextBefore = page.Entries[limit-1].ID
			return false
		}
		page.Entries = append(page.Entries, QueryHistoryEntry{ID: id, QueryLog: row})
		return true
	}
	r.histMu.Lock()
	oldest := r.oldestQueryLocked()
	newest := r.querySequence
	if before > newest {
		r.histMu.Unlock()
		return page, nil
	}
	if before != 0 {
		newest = before - 1
	}
	// Copy only references under the DNS writer lock.
	var recent []*QueryLog
	for id := newest; id > oldest; id-- {
		recent = append(recent, r.queryHistory[(id-1)%QueryHistoryCapacity])
	}
	r.histMu.Unlock()
	for i, row := range recent {
		log := redactQuery(*row, cfg.privacy)
		if !log.Timestamp.Before(cutoff) && filter.matches(log) && !add(newest-uint64(i), log) {
			return page, nil
		}
	}
	diskUpper := min(oldest, newest)
	if !cfg.persist || diskUpper == 0 {
		return page, nil
	}
	f.mu.Lock()
	segments := slices.Clone(f.segments)
	unavailable := f.unavailable
	f.mu.Unlock()
	if unavailable {
		return page, nil
	}
	for _, segment := range slices.Backward(segments) {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		if segment.first > diskUpper || segment.newest.Before(cutoff) {
			continue
		}
		data, err := f.pageSegment(segment.path, generation, filter, cfg.privacy)
		if err != nil {
			return page, err
		}
		if len(data) == 0 {
			continue
		}
		rows, err := decodeSegment(data)
		if err != nil {
			f.mu.Lock()
			f.readErrors++
			f.mu.Unlock()
			return page, err
		}
		anyMatch := false
		for _, entry := range slices.Backward(rows) {
			log := redactQuery(entry.QueryLog, cfg.privacy)
			if !filter.matches(log) {
				continue
			}
			anyMatch = true
			if entry.ID <= diskUpper && !log.Timestamp.Before(cutoff) && !add(entry.ID, log) {
				return page, nil
			}
		}
		if !anyMatch && len(rows) > 0 && len(filter.Domain)+len(filter.Client)+len(filter.Upstream)+len(filter.Type)+len(filter.Action) <= 512 {
			f.rememberMiss(segment.path, rows[len(rows)-1].ID, generation, filter, cfg.privacy)
		}
	}
	return page, nil
}
