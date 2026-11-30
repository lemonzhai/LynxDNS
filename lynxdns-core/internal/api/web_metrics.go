package api

import (
	"net/http"
	"sync"
	"time"
)

const bucketSeconds = 5
const windowSeconds = 3600

var latencyBounds = [...]float64{0.25, 0.5, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384}

type bucket struct {
	start                            int64
	queries, success, timeouts, hits uint64
	total                            float64
	histogram                        [len(latencyBounds) + 1]uint64
}
type Metrics struct {
	mu      sync.Mutex
	start   int64
	buckets [windowSeconds / bucketSeconds]bucket
}
type metricPoint struct {
	Time        int64    `json:"time"`
	QueryRate   float64  `json:"qps"`
	SuccessRate *float64 `json:"success_pct"`
	TimeoutRate *float64 `json:"timeout_pct"`
	CacheRate   *float64 `json:"cache_pct"`
	Avg         *float64 `json:"avg_ms"`
	P95         *float64 `json:"p95_ms"`
}

func NewMetrics() *Metrics { return &Metrics{start: time.Now().Unix()} }
func (m *Metrics) Record(at time.Time, latency time.Duration, success, timeout, hit bool) {
	t := at.Unix() / bucketSeconds * bucketSeconds
	m.mu.Lock()
	defer m.mu.Unlock()
	b := &m.buckets[(t/bucketSeconds)%int64(len(m.buckets))]
	if b.start > t {
		return
	}
	if b.start != t {
		*b = bucket{start: t}
	}
	b.queries++
	if success {
		b.success++
	}
	if timeout {
		b.timeouts++
	}
	if hit {
		b.hits++
	}
	ms := float64(latency) / float64(time.Millisecond)
	b.total += ms
	idx := len(latencyBounds)
	for i, bound := range latencyBounds {
		if ms <= bound {
			idx = i
			break
		}
	}
	b.histogram[idx]++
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
		p := &metricPoint{Time: t * 1000}
		var agg bucket
		for j := t; j < t+stride; j += bucketSeconds {
			b := &m.buckets[(j/bucketSeconds)%int64(len(m.buckets))]
			if b.start != j {
				continue
			}
			agg.queries += b.queries
			agg.success += b.success
			agg.timeouts += b.timeouts
			agg.hits += b.hits
			agg.total += b.total
			for k, n := range b.histogram {
				agg.histogram[k] += n
			}
		}
		p.QueryRate = float64(agg.queries) / float64(stride)
		if agg.queries > 0 {
			n := float64(agg.queries)
			succ := float64(agg.success) * 100 / n
			timeout := float64(agg.timeouts) * 100 / n
			hit := float64(agg.hits) * 100 / n
			avg := agg.total / n
			p.SuccessRate = &succ
			p.TimeoutRate = &timeout
			p.CacheRate = &hit
			p.Avg = &avg
			target := (agg.queries*95 + 99) / 100
			for i, count := range agg.histogram {
				if count >= target {
					if i < len(latencyBounds) {
						val := latencyBounds[i]
						p.P95 = &val
					}
					break
				}
				target -= count
			}
		}
		points[i] = p
	}
	return points
}
func (w *WebServer) getMetrics(out http.ResponseWriter, r *http.Request) {
	span := 900
	switch r.URL.Query().Get("range") {
	case "5m":
		span = 300
	case "1h":
		span = 3600
	case "", "15m":
	default:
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
