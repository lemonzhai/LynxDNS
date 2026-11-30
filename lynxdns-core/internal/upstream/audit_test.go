//go:build audit

package upstream

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestAuditStatsAfterWrap(t *testing.T) {
	s := NewStats()
	for i := 0; i < 2*latencyBufferSize; i++ {
		s.RecordSuccess(time.Millisecond)
	}
	if v := s.Snapshot(); v.AvgLatencyMs != 1 {
		t.Fatalf("constant 1ms samples average = %vms after wrap", v.AvgLatencyMs)
	}
}
func TestAuditSingleHalfOpenProbe(t *testing.T) {
	b := NewBreaker()
	for i := 0; i < failThreshold; i++ {
		b.RecordFailure()
	}
	atomic.StoreInt64(&b.openedAt, time.Now().Add(-cooldown-time.Second).UnixNano())
	if !b.AllowRequest() {
		t.Fatal("first probe denied")
	}
	if b.AllowRequest() {
		t.Fatal("second probe allowed before first completed")
	}
}
