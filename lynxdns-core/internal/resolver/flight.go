package resolver

import (
	"context"
	"sync"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/cache"
	xclient "github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
)

const upstreamDeadline = 10 * time.Second

type queryFlightKey struct {
	config *config.FullConfig
	cache  cache.Key
}

type queryFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	result  *xclient.Result
	waiters int
	shared  bool // Set before done closes if another waiter ever joined.
}

type queryFlights struct {
	mu    sync.Mutex
	calls map[queryFlightKey]*queryFlight
}

func (g *queryFlights) resolve(ctx context.Context, key queryFlightKey, fetch func(context.Context) *xclient.Result) *xclient.Result {
	if err := ctx.Err(); err != nil {
		return &xclient.Result{Error: err}
	}
	g.mu.Lock()
	call := g.calls[key]
	if call == nil {
		upstream, cancel := context.WithTimeout(context.WithoutCancel(ctx), upstreamDeadline)
		call = &queryFlight{done: make(chan struct{}), cancel: cancel}
		if g.calls == nil {
			g.calls = make(map[queryFlightKey]*queryFlight)
		}
		g.calls[key] = call
		go func(call *queryFlight) {
			defer cancel()
			result := fetch(upstream)
			g.mu.Lock()
			call.result = result
			if g.calls[key] == call {
				delete(g.calls, key)
			}
			close(call.done)
			g.mu.Unlock()
		}(call)
	} else {
		call.shared = true
	}
	call.waiters++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		call.waiters--
		if call.waiters == 0 && g.calls[key] == call {
			delete(g.calls, key)
			call.cancel()
		}
		g.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return &xclient.Result{Error: ctx.Err()}
	case <-call.done:
		if !call.shared {
			return call.result
		}
		result := *call.result
		if result.Msg != nil {
			result.Msg = result.Msg.Copy()
		}
		return &result
	}
}
