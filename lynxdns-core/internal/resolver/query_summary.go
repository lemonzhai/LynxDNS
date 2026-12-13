package resolver

import (
	"cmp"
	"net"
	"slices"
	"strings"
	"time"
)

type QueryRank struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type QuerySummary struct {
	Queries        int         `json:"queries"`
	AdBlocked      int         `json:"ad_blocked"`
	RuleBlocked    int         `json:"rule_blocked"`
	LeakBlocked    int         `json:"leak_blocked"`
	AverageMs      *float64    `json:"avg_latency_ms"`
	HistoryLimit   int         `json:"history_limit"`
	HistoryLimited bool        `json:"history_limited"`
	Clients        []QueryRank `json:"clients"`
	Domains        []QueryRank `json:"domains"`
	BlockedDomains []QueryRank `json:"blocked_domains"`
}

// SummarizeQueries uses the same bounded ring as query history.
func (r *Resolver) SummarizeQueries(from, to time.Time) QuerySummary {
	r.histMu.Lock()
	oldest := r.oldestQueryLocked()
	evictedThrough := r.queryEvictedThrough
	rows := make([]*QueryLog, 0, r.querySequence-oldest)
	for seq := oldest; seq < r.querySequence; seq++ {
		rows = append(rows, r.queryHistory[seq%QueryHistoryCapacity])
	}
	r.histMu.Unlock()
	if cutoff := r.queryCutoff(); from.Before(cutoff) {
		from = cutoff
	}

	out := QuerySummary{HistoryLimit: QueryHistoryCapacity, HistoryLimited: !evictedThrough.IsZero() && !evictedThrough.Before(from)}
	clients, domains, blocked := map[string]int{}, map[string]int{}, map[string]int{}
	privacy := r.queryPrivacy()
	if privacy == "off" {
		rows = nil
	}
	var latency float64
	for _, stored := range rows {
		row := redactQuery(*stored, privacy)
		if row.Timestamp.Before(from) || row.Timestamp.After(to) {
			continue
		}
		out.Queries++
		latency += row.LatencyMs
		client := row.ClientIP
		if host, _, err := net.SplitHostPort(client); err == nil {
			client = host
		}
		if ip := net.ParseIP(client); ip != nil {
			client = ip.String()
		}
		if client != "" {
			clients[client]++
		}
		domain := strings.ToLower(strings.TrimSuffix(row.Domain, "."))
		if domain != "" {
			domains[domain]++
		}
		switch row.Action {
		case ActionAdBlock:
			out.AdBlocked++
		case ActionRuleBlock:
			out.RuleBlocked++
		case ActionLeakBlock:
			out.LeakBlocked++
		default:
			continue
		}
		if domain != "" {
			blocked[domain]++
		}
	}
	if out.Queries > 0 {
		avg := latency / float64(out.Queries)
		out.AverageMs = &avg
	}
	out.Clients = topQueries(clients)
	out.Domains = topQueries(domains)
	out.BlockedDomains = topQueries(blocked)
	return out
}

func topQueries(counts map[string]int) []QueryRank {
	items := make([]QueryRank, 0, len(counts))
	for name, count := range counts {
		items = append(items, QueryRank{Name: name, Count: count})
	}
	slices.SortFunc(items, func(a, b QueryRank) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return items[:min(10, len(items))]
}
