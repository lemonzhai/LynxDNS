package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

const bucketSeconds = 5
const windowSeconds = 3600

var latencyBounds = [...]float64{0.25, 0.5, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384}

type bucket struct {
	start int64
	metricCounts
}

type metricCounts struct {
	Queries   uint64                         `json:"queries"`
	Successes uint64                         `json:"successes"`
	Timeouts  uint64                         `json:"timeouts"`
	Hits      uint64                         `json:"hits"`
	TotalMS   float64                        `json:"total_ms"`
	Histogram [len(latencyBounds) + 1]uint64 `json:"histogram"`
}
type Metrics struct {
	mu        sync.Mutex
	start     int64
	clearedAt time.Time
	buckets   [windowSeconds / bucketSeconds]bucket
	overview  *OverviewArchive
}
type metricPoint struct {
	Time        int64        `json:"time"`
	Queries     uint64       `json:"queries"`
	QueryRate   float64      `json:"qps"`
	SuccessRate *float64     `json:"success_pct"`
	TimeoutRate *float64     `json:"timeout_pct"`
	CacheRate   *float64     `json:"cache_pct"`
	Avg         *float64     `json:"avg_ms"`
	P95         *float64     `json:"p95_ms"`
	Blocks      *blockCounts `json:"blocks,omitempty"`
}

func NewMetrics() *Metrics { return &Metrics{start: time.Now().Unix()} }
func (m *Metrics) RecordQuery(at time.Time, sample resolver.ResolutionSample, success bool, domain, client string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if at.Before(m.clearedAt) {
		return
	}
	t := at.Unix() / bucketSeconds * bucketSeconds
	b := &m.buckets[(t/bucketSeconds)%int64(len(m.buckets))]
	if b.start <= t {
		if b.start != t {
			*b = bucket{start: t}
		}
		b.record(sample.Elapsed, success, sample.Timeout, sample.Cached)
	}
	if m.overview != nil {
		m.overview.record(at, sample, success, domain, client)
	}
}

func (b *metricCounts) record(latency time.Duration, success, timeout, hit bool) {
	b.Queries++
	if success {
		b.Successes++
	}
	if timeout {
		b.Timeouts++
	}
	if hit {
		b.Hits++
	}
	ms := float64(latency) / float64(time.Millisecond)
	b.TotalMS += ms
	idx := len(latencyBounds)
	for i, bound := range latencyBounds {
		if ms <= bound {
			idx = i
			break
		}
	}
	b.Histogram[idx]++
}

func (b *metricCounts) merge(other metricCounts) {
	b.Queries += other.Queries
	b.Successes += other.Successes
	b.Timeouts += other.Timeouts
	b.Hits += other.Hits
	b.TotalMS += other.TotalMS
	for i, count := range other.Histogram {
		b.Histogram[i] += count
	}
}

func (b metricCounts) point(at int64, seconds int64) *metricPoint {
	p := &metricPoint{Time: at * 1000, Queries: b.Queries, QueryRate: float64(b.Queries) / float64(seconds)}
	if b.Queries == 0 {
		return p
	}
	n := float64(b.Queries)
	success := float64(b.Successes) * 100 / n
	timeout := float64(b.Timeouts) * 100 / n
	hits := float64(b.Hits) * 100 / n
	avg := b.TotalMS / n
	p.SuccessRate, p.TimeoutRate, p.CacheRate, p.Avg = &success, &timeout, &hits, &avg
	target := b.Queries - b.Queries/20
	for i, count := range b.Histogram {
		if count >= target {
			if i < len(latencyBounds) {
				p.P95 = &latencyBounds[i]
			}
			break
		}
		target -= count
	}
	return p
}
func (m *Metrics) points(now time.Time, span int) []*metricPoint {
	stride := int64(bucketSeconds)
	if span > 900 {
		stride = 30
	}
	end := now.Unix() / stride * stride
	start := end - int64(span)
	points := make([]*metricPoint, (end-start)/stride)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range points {
		t := start + int64(i)*stride
		if t < m.start || t < now.Unix()-windowSeconds {
			continue
		}
		var agg metricCounts
		for j := t; j < t+stride; j += bucketSeconds {
			b := &m.buckets[(j/bucketSeconds)%int64(len(m.buckets))]
			if b.start != j {
				continue
			}
			agg.merge(b.metricCounts)
		}
		points[i] = agg.point(t, stride)
	}
	return points
}
func queryRange(value string) int {
	switch value {
	case "5m":
		return 300
	case "1h":
		return 3600
	case "", "15m":
		return 900
	}
	return 0
}

func (w *WebServer) getMetrics(out http.ResponseWriter, r *http.Request) {
	span := queryRange(r.URL.Query().Get("range"))
	if span == 0 {
		writeError(out, 400, "无效的时间范围")
		return
	}
	now := time.Now()
	if w.metrics == nil {
		writeError(out, 503, "暂无监控数据")
		return
	}
	stride := bucketSeconds
	if span > 900 {
		stride = 30
	}
	end := now.Unix() / int64(stride) * int64(stride)
	writeOK(out, map[string]any{"points": w.metrics.points(now, span), "step_seconds": stride, "from": (end - int64(span)) * 1000})
}
