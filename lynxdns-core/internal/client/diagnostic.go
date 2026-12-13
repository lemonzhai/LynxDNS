package client

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// DiagnosticAttempt describes one candidate actually scheduled by the group.
type DiagnosticAttempt struct {
	Server    string  `json:"server"`
	Status    string  `json:"status"`
	Rcode     string  `json:"rcode,omitempty"`
	LatencyMS float64 `json:"latency_ms"`
}

type attemptLog struct {
	attempts []DiagnosticAttempt
	started  []time.Time
}

func (a *attemptLog) start(address string) int {
	if a == nil {
		return 0
	}
	i := len(a.attempts)
	a.attempts = append(a.attempts, DiagnosticAttempt{Server: DiagnosticAddress(address)})
	a.started = append(a.started, time.Now())
	return i
}

func (a *attemptLog) finish(i int, result *Result) {
	if a == nil {
		return
	}
	row := &a.attempts[i]
	row.LatencyMS = float64(time.Since(a.started[i])) / float64(time.Millisecond)
	if result.Latency > 0 {
		row.LatencyMS = float64(result.Latency) / float64(time.Millisecond)
	}
	if result.Msg != nil {
		row.Rcode = dns.RcodeToString[result.Msg.Rcode]
	}
	switch {
	case usableGroupReply(result):
		row.Status = "ok"
	case errors.Is(result.Error, ErrCircuitOpen):
		row.Status = "circuit_open"
	case os.IsTimeout(result.Error) || errors.Is(result.Error, context.DeadlineExceeded):
		row.Status = "timeout"
	case errors.Is(result.Error, context.Canceled):
		row.Status = "canceled"
	case result.Msg != nil:
		row.Status = "rcode"
	default:
		row.Status = "failed"
	}
}

// DiagnosticAddress omits paths, credentials, and query parameters.
func DiagnosticAddress(address string) string {
	scheme, _, hasScheme := strings.Cut(address, "://")
	if !hasScheme {
		address = "udp://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return "upstream"
	}
	if !hasScheme {
		return u.Host
	}
	return scheme + "://" + u.Host
}

// InspectGroup uses the same scheduling logic as QueryGroup, observing breaker
// state without reserving live recovery probes or recording health samples.
func (c *DNSClient) InspectGroup(ctx context.Context, msg *dns.Msg, servers []string, concurrency int, trace bool) (*Result, []DiagnosticAttempt) {
	var log *attemptLog
	if trace {
		log = new(attemptLog)
	}
	result := c.queryGroup(ctx, msg, servers, concurrency, c.inspectOne, c.diagnosticHedges, log)
	if log == nil {
		return result, nil
	}
	return result, log.attempts
}

func (c *DNSClient) inspectOne(ctx context.Context, msg *dns.Msg, address string) *Result {
	c.mu.RLock()
	peer := c.upstreams[address]
	c.mu.RUnlock()
	if peer == nil {
		return &Result{Error: errors.New("upstream unavailable"), ServerUsed: address}
	}
	ready, _, _ := peer.breaker.Readiness(time.Now())
	if !ready {
		return &Result{Error: ErrCircuitOpen, ServerUsed: address}
	}
	return c.query(ctx, msg, peer, false)
}
