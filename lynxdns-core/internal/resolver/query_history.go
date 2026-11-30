package resolver

import "strings"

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
}

func (r *Resolver) recordQuery(ql QueryLog) {
	r.histMu.Lock()
	defer r.histMu.Unlock()
	r.queryHistory[r.querySequence%QueryHistoryCapacity] = &ql
	r.querySequence++
}

// GetRecentQueries keeps the original chronological order and limit for legacy callers.
func (r *Resolver) GetRecentQueries(limit int) []QueryLog {
	r.histMu.Lock()
	defer r.histMu.Unlock()
	n := min(r.querySequence, legacyHistoryLimit)
	if limit > 0 {
		n = min(n, uint64(limit))
	}
	out := make([]QueryLog, 0, n)
	for index := r.querySequence - n; index < r.querySequence; index++ {
		out = append(out, *r.queryHistory[index%QueryHistoryCapacity])
	}
	return out
}

// GetQueryHistory uses a sequence cursor, so new queries cannot shift older pages.
func (r *Resolver) GetQueryHistory(before uint64, limit int, filter QueryHistoryFilter) QueryHistoryPage {
	filter.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(filter.Domain), "."))
	filter.Client = strings.ToLower(strings.TrimSpace(filter.Client))
	filter.Type = strings.ToUpper(strings.TrimSpace(filter.Type))
	filter.Action = strings.ToLower(strings.TrimSpace(filter.Action))
	filter.Upstream = strings.ToLower(strings.TrimSpace(filter.Upstream))
	limit = min(max(limit, 1), 100)
	page := QueryHistoryPage{Entries: make([]QueryHistoryEntry, 0, limit)}
	r.histMu.Lock()
	defer r.histMu.Unlock()
	oldest := r.querySequence - min(r.querySequence, QueryHistoryCapacity)
	newest := r.querySequence
	if before != 0 {
		if before > newest {
			return page
		}
		newest = before - 1
	}
	for id := newest; id > oldest; id-- {
		row := r.queryHistory[(id-1)%QueryHistoryCapacity]
		if (filter.Domain != "" && !strings.Contains(strings.ToLower(row.Domain), filter.Domain)) ||
			(filter.Client != "" && !strings.Contains(strings.ToLower(row.ClientIP), filter.Client)) ||
			(filter.Type != "" && !strings.EqualFold(row.Type, filter.Type)) ||
			(filter.Action != "" && string(row.Action) != filter.Action) ||
			(filter.Upstream != "" && !strings.Contains(strings.ToLower(row.ServerUsed), filter.Upstream)) {
			continue
		}
		if len(page.Entries) == limit {
			page.NextBefore = page.Entries[len(page.Entries)-1].ID
			break
		}
		page.Entries = append(page.Entries, QueryHistoryEntry{ID: id, QueryLog: *row})
	}
	return page
}
