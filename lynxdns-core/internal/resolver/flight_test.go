package resolver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	xclient "github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/miekg/dns"
)

func TestQueryFlightKeepsOtherWaitersAndCopiesReply(t *testing.T) {
	var flights queryFlights
	key := queryFlightKey{cache: cache.NewKey("cold.example", "", dns.TypeA, 0)}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	started, ready := make(chan struct{}), make(chan struct{})
	var released sync.Once
	release := func() { released.Do(func() { close(ready) }) }
	defer release()
	msg := new(dns.Msg).SetQuestion("cold.example.", dns.TypeA)
	var calls atomic.Int32
	fetch := func(ctx context.Context) *xclient.Result {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ctx.Done():
			return &xclient.Result{Error: ctx.Err()}
		case <-ready:
			return &xclient.Result{Msg: msg}
		}
	}
	a, b := make(chan *xclient.Result, 1), make(chan *xclient.Result, 1)
	go func() { a <- flights.resolve(ctx, key, fetch) }()
	<-started
	follower, finish := context.WithTimeout(context.Background(), 3*time.Second)
	defer finish()
	go func() { b <- flights.resolve(follower, key, fetch) }()
	for {
		flights.mu.Lock()
		current := flights.calls[key]
		joined := current != nil && current.waiters == 2
		flights.mu.Unlock()
		if joined {
			break
		}
		if follower.Err() != nil {
			t.Fatal("queries did not join the same flight")
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	if result := <-a; !errors.Is(result.Error, context.Canceled) {
		t.Fatalf("canceled waiter returned %+v", result)
	}
	// Fulfill the shared request without canceling the other waiter.
	select {
	case result := <-b:
		t.Fatalf("shared request ended early: %+v", result)
	default:
	}
	release()
	result := <-b
	if calls.Load() != 1 || result.Error != nil || result.Msg == msg || result.Msg.Question[0] != msg.Question[0] {
		t.Fatalf("incorrect coalesced reply: %+v, calls=%d", result, calls.Load())
	}
}
