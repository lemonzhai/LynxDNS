package upstream

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestBreakerLifecycle(t *testing.T) {
	b := NewBreaker()
	for i := 0; i < failThreshold; i++ {
		b.RecordFailure()
	}
	if b.AllowRequest() || b.Snapshot().TripCount != 1 {
		t.Fatal("did not trip")
	}
	atomic.StoreInt64(&b.openedAt, time.Now().Add(-cooldown-time.Second).UnixNano())
	if !b.AllowRequest() || b.Snapshot().CurrentState != "half_open" {
		t.Fatal("probe not allowed")
	}
	b.RecordSuccess()
	if !b.AllowRequest() || b.Snapshot().RecoverCount != 1 {
		t.Fatal("did not recover")
	}
}
func TestStatsAccounting(t *testing.T) {
	s := NewStats()
	s.RecordSuccess(time.Millisecond)
	s.RecordSuccess(3 * time.Millisecond)
	s.RecordFailure(true)
	v := s.Snapshot()
	if v.Requests != 3 || v.Successes != 2 || v.Failures != 1 || v.Timeouts != 1 || v.AvgLatencyMs != 2 || v.P95LatencyMs != 3 {
		t.Fatalf("bad stats: %+v", v)
	}
}
