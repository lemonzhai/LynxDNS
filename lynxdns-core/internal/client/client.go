package client

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/upstream"
	"github.com/miekg/dns"
)

// ErrCircuitOpen 表示上游熔断器处于 open 状态，请求被拒绝。
var ErrCircuitOpen = errors.New("upstream circuit open")

type Protocol string

const (
	ProtoUDP Protocol = "udp"
	ProtoTCP Protocol = "tcp"
	ProtoDoT Protocol = "tls"
	ProtoDoH Protocol = "https"
)

const (
	DefaultEDNSSize uint16 = 1232
	MaxEDNSSize     uint16 = 4096
)

type UpstreamConfig struct {
	Address    string
	Protocol   Protocol
	ServerName string
	Timeout    time.Duration
}

type Result struct {
	Msg        *dns.Msg
	ServerUsed string
	Latency    time.Duration
	Error      error
}

type DNSClient struct {
	mu               sync.RWMutex
	upstreams        map[string]*upstreamClient
	timeout          time.Duration
	httpClient       *http.Client
	hedges           chan struct{}
	diagnosticHedges chan struct{}
}

type upstreamClient struct {
	config    UpstreamConfig
	dnsClient *dns.Client
	streams   *streamPool
	stats     *upstream.Stats   // 按上游维度的统计
	breaker   *upstream.Breaker // 熔断器
}

func New(timeout time.Duration) *DNSClient {
	return &DNSClient{
		upstreams:        make(map[string]*upstreamClient),
		timeout:          timeout,
		hedges:           make(chan struct{}, 64),
		diagnosticHedges: make(chan struct{}, 64),
		httpClient: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: false,
				},
				MaxIdleConns:        10,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

func ParseUpstream(addr string) UpstreamConfig {
	cfg := UpstreamConfig{
		Timeout: 5 * time.Second,
	}

	addr = strings.TrimSpace(addr)

	switch {
	case strings.HasPrefix(addr, "https://"):
		cfg.Protocol = ProtoDoH
		cfg.Address = addr
		cfg.ServerName = extractHost(addr)
	case strings.HasPrefix(addr, "tls://"):
		cfg.Protocol = ProtoDoT
		trimmed := strings.TrimPrefix(addr, "tls://")
		cfg.Address = ensurePort(trimmed, "853")
		cfg.ServerName, _, _ = net.SplitHostPort(cfg.Address)
	case strings.HasPrefix(addr, "tcp://"):
		cfg.Protocol = ProtoTCP
		cfg.Address = strings.TrimPrefix(addr, "tcp://")
	default:
		cfg.Protocol = ProtoUDP
		if strings.HasPrefix(addr, "udp://") {
			cfg.Address = strings.TrimPrefix(addr, "udp://")
		} else {
			cfg.Address = addr
		}
	}

	return cfg
}

func (c *DNSClient) AddUpstream(addr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.upstreams[addr]; ok {
		return
	}

	uc := newUpstream(ParseUpstream(addr), c.timeout)
	c.upstreams[addr] = uc
	xlog.Info("added upstream DNS: %s (%s)", addr, uc.config.Protocol)
}

func newUpstream(cfg UpstreamConfig, timeout time.Duration) *upstreamClient {
	uc := &upstreamClient{
		config:  cfg,
		stats:   upstream.NewStats(),
		breaker: upstream.NewBreaker(),
	}

	switch cfg.Protocol {
	case ProtoUDP:
		uc.dnsClient = &dns.Client{
			Net:          "udp",
			ReadTimeout:  timeout,
			WriteTimeout: timeout,
			UDPSize:      DefaultEDNSSize,
		}
	case ProtoTCP:
		uc.streams = &streamPool{}
		uc.dnsClient = &dns.Client{
			Net:          "tcp",
			ReadTimeout:  timeout,
			WriteTimeout: timeout,
		}
	case ProtoDoT:
		uc.streams = &streamPool{}
		uc.dnsClient = &dns.Client{
			Net:          "tcp-tls",
			ReadTimeout:  timeout,
			WriteTimeout: timeout,
			TLSConfig: &tls.Config{
				ServerName: cfg.ServerName,
			},
		}
	case ProtoDoH:
	}

	return uc
}

func (c *DNSClient) RemoveUpstream(addr string) {
	c.mu.Lock()
	peer := c.upstreams[addr]
	delete(c.upstreams, addr)
	c.mu.Unlock()
	if peer != nil {
		peer.streams.retire()
	}
}

// Close releases idle upstream connections after inbound listeners stop.
func (c *DNSClient) Close() {
	c.mu.Lock()
	peers := c.upstreams
	c.upstreams = make(map[string]*upstreamClient)
	hc := c.httpClient
	c.mu.Unlock()
	for _, peer := range peers {
		peer.streams.retire()
	}
	hc.CloseIdleConnections()
}

func (c *DNSClient) Query(ctx context.Context, msg *dns.Msg, serverAddr string) *Result {
	c.mu.RLock()
	uc, ok := c.upstreams[serverAddr]
	c.mu.RUnlock()

	if !ok {
		return &Result{
			Error:      fmt.Errorf("unknown upstream: %s", serverAddr),
			ServerUsed: serverAddr,
		}
	}

	// 熔断检查：open 状态拒绝请求；冷却到期迁移到 half-open 放行探针。
	if uc.breaker != nil && !uc.breaker.AllowRequest() {
		return &Result{
			Error:      ErrCircuitOpen,
			ServerUsed: serverAddr,
		}
	}

	result := c.query(ctx, msg, uc, true)
	// 统计与熔断更新（与 DNS 收发解耦，recover 兜底绝不影响主路径）
	c.recordResult(uc, result)

	return result
}

func (c *DNSClient) query(ctx context.Context, msg *dns.Msg, uc *upstreamClient, live bool) *Result {
	start := time.Now()
	if live {
		uc.stats.MarkAttempt(start)
	}
	if uc.config.Protocol == ProtoDoH {
		return c.queryDoH(ctx, msg, uc, start, live)
	}
	return c.queryDNS(ctx, msg, uc, start, live)
}

// Probe queries one upstream without changing the resolver's statistics or circuit breaker.
func Probe(ctx context.Context, msg *dns.Msg, address string, timeout time.Duration) *Result {
	c := New(timeout)
	c.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer c.httpClient.CloseIdleConnections()
	return c.query(ctx, msg, newUpstream(ParseUpstream(address), timeout), false)
}

// recordResult 根据请求结果更新统计与熔断器状态。
// isTimeout 通过错误类型判定：context.DeadlineExceeded 或 os.IsTimeout。
func (c *DNSClient) recordResult(uc *upstreamClient, result *Result) {
	defer func() { _ = recover() }()
	if uc == nil || uc.stats == nil || uc.breaker == nil || result == nil {
		return
	}

	if usableGroupReply(result) {
		uc.stats.RecordSuccess(result.Latency)
		uc.breaker.RecordSuccess()
		return
	}

	// 熔断拒绝本身不计入失败统计（避免熔断期间的拒绝进一步累加失败）
	if errors.Is(result.Error, context.Canceled) {
		uc.breaker.CancelProbe()
		return
	}
	if errors.Is(result.Error, ErrCircuitOpen) {
		return
	}

	isTimeout := errors.Is(result.Error, context.DeadlineExceeded) || os.IsTimeout(result.Error)
	uc.stats.RecordFailure(isTimeout)
	uc.breaker.RecordFailure()
}

func (c *DNSClient) QueryGroup(ctx context.Context, msg *dns.Msg, servers []string, concurrency int) *Result {
	return c.queryGroup(ctx, msg, servers, concurrency, c.Query, c.hedges, nil)
}

type groupResult struct {
	result *Result
	index  int
}

func (c *DNSClient) queryGroup(ctx context.Context, msg *dns.Msg, servers []string, concurrency int, query func(context.Context, *dns.Msg, string) *Result, hedges chan struct{}, attempts *attemptLog) *Result {
	if len(servers) == 0 {
		return &Result{Error: fmt.Errorf("no servers provided")}
	}

	if concurrency < 1 {
		return &Result{Error: fmt.Errorf("concurrency must be positive")}
	}
	if concurrency > len(servers) {
		concurrency = len(servers)
	}
	if err := ctx.Err(); err != nil {
		return &Result{Error: err}
	}
	if len(servers) == 1 {
		request := msg
		if len(msg.Extra) != 0 {
			// Packing EDNS updates its extended RCODE field.
			request = msg.Copy()
		}
		index := attempts.start(servers[0])
		result := query(ctx, request, servers[0])
		attempts.finish(index, result)
		if result.Error != nil || usableGroupReply(result) {
			return result
		}
		return &Result{Error: fmt.Errorf("all upstream servers failed"), ServerUsed: servers[0]}
	}
	candidates := c.prioritize(servers)
	ctx, cancel := context.WithCancel(ctx)
	results := make(chan groupResult, concurrency)
	next, running := 0, 0
	if attempts == nil {
		defer cancel()
	} else {
		defer func() {
			cancel()
			// A hedge may complete just before the winner. Collect the real
			// outcome from every scheduled attempt before returning its trace.
			for range running {
				finished := <-results
				attempts.finish(finished.index, finished.result)
			}
		}()
	}
	launch := func(hedge bool) {
		addr := candidates[next].address
		request := msg.Copy()
		waves := (len(servers) - next + concurrency - 1) / concurrency
		next++
		running++
		index := attempts.start(addr)
		go func() {
			if hedge {
				defer func() { <-hedges }()
			}
			attempt, stop := ctx, func() {}
			// Share the remaining deadline with candidates that have yet to start.
			if deadline, ok := ctx.Deadline(); ok && waves > 1 {
				attempt, stop = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(waves))
			}
			defer stop()
			result := query(attempt, request, addr)
			results <- groupResult{result, index}
		}()
	}
	launch(false)
	var timer *time.Timer
	var timerC <-chan time.Time
	if concurrency > 1 {
		delay := clampHedgeDelay(candidates[0].latency)
		timer = time.NewTimer(delay)
		defer timer.Stop()
		timerC = timer.C
	}
	var last *Result
	for running > 0 {
		select {
		case <-ctx.Done():
			return &Result{Error: ctx.Err()}
		case <-timerC:
			timerC = nil
			if next < len(candidates) && running < concurrency {
				select {
				case hedges <- struct{}{}:
					launch(true)
				default:
				}
			}
			if next < len(candidates) && running < concurrency {
				timer.Reset(clampHedgeDelay(candidates[0].latency))
				timerC = timer.C
			}
		case finished := <-results:
			r := finished.result
			attempts.finish(finished.index, r)
			running--
			if usableGroupReply(r) {
				return r
			}
			last = r
			if next < len(candidates) && ctx.Err() == nil {
				launch(false)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return &Result{Error: err}
	}
	if last != nil && last.Error != nil {
		return last
	}
	return &Result{Error: fmt.Errorf("all upstream servers failed"), ServerUsed: servers[0]}
}

type upstreamCandidate struct {
	address  string
	latency  time.Duration
	failures int64
	rank     int
}

func (c *DNSClient) prioritize(servers []string) []upstreamCandidate {
	now := time.Now()
	candidates := make([]upstreamCandidate, 0, len(servers))
	c.mu.RLock()
	for _, address := range servers {
		candidate := upstreamCandidate{address: address, rank: 2, latency: 80 * time.Millisecond}
		if peer := c.upstreams[address]; peer != nil {
			ready, probe, failures := peer.breaker.Readiness(now)
			candidate.failures = failures
			if ready {
				candidate.rank = 1
			}
			if probe || ready && failures > 0 && now.Sub(peer.stats.LastAttempt()) >= 2*time.Second {
				candidate.rank = 0 // Give a recovered address a chance under continuous load.
			}
			if latency := peer.stats.EWMA(); latency > 0 {
				candidate.latency = latency
			}
		}
		candidates = append(candidates, candidate)
	}
	c.mu.RUnlock()
	slices.SortStableFunc(candidates, func(a, b upstreamCandidate) int {
		if order := cmp.Compare(a.rank, b.rank); order != 0 {
			return order
		}
		if order := cmp.Compare(a.failures, b.failures); order != 0 {
			return order
		}
		return cmp.Compare(a.latency, b.latency)
	})
	return candidates
}

func clampHedgeDelay(latency time.Duration) time.Duration {
	return max(15*time.Millisecond, min(80*time.Millisecond, 2*latency))
}

func usableGroupReply(r *Result) bool {
	return r.Error == nil && r.Msg != nil && (r.Msg.Rcode == dns.RcodeSuccess || r.Msg.Rcode == dns.RcodeNameError)
}

func (c *DNSClient) queryDNS(ctx context.Context, msg *dns.Msg, uc *upstreamClient, start time.Time, live bool) *Result {
	addr := ensurePort(uc.config.Address, "53")

	var r *dns.Msg
	var err error
	if live && uc.streams != nil && reusableQuery(msg) {
		r, err = uc.streams.exchange(ctx, uc.dnsClient, msg, addr)
	} else {
		r, err = exchangeDNS(ctx, uc.dnsClient, msg, addr)
	}
	if err == nil && r.Truncated && uc.config.Protocol == ProtoUDP {
		tcp := *uc.dnsClient
		tcp.Net = "tcp"
		r, err = exchangeDNS(ctx, &tcp, msg, addr)
	}
	latency := time.Since(start)

	if err != nil {
		if live {
			xlog.Debug("DNS query to %s failed: %v", addr, err)
		}
		return &Result{
			Error:      err,
			Latency:    latency,
			ServerUsed: uc.config.Address,
		}
	}

	return &Result{
		Msg:        r,
		Latency:    latency,
		ServerUsed: uc.config.Address,
	}
}

// A transient lack of local socket buffers can fail UDP connect before
// any packet is sent. Retry that dial once, within the original deadline.
func dialDNS(ctx context.Context, network, address string, dial func(context.Context, string) (*dns.Conn, error)) (*dns.Conn, error) {
	conn, err := dial(ctx, address)
	if err == nil || network != "udp" || !errors.Is(err, noSocketBuffers) {
		return conn, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Millisecond):
		return dial(ctx, address)
	}
}

func exchangeDNS(ctx context.Context, client *dns.Client, query *dns.Msg, address string) (*dns.Msg, error) {
	conn, err := dialDNS(ctx, client.Net, address, client.DialContext)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	msg, _, err := client.ExchangeWithConnContext(ctx, query, conn)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return msg, err
}

func (c *DNSClient) queryDoH(ctx context.Context, msg *dns.Msg, uc *upstreamClient, start time.Time, live bool) *Result {
	packed, err := msg.Pack()
	if err != nil {
		return &Result{Error: err, ServerUsed: uc.config.Address}
	}

	u, err := url.Parse(uc.config.Address)
	if err != nil {
		return &Result{Error: err}
	}
	query := u.Query()
	query.Set("dns", dnsMsgToBase64URL(packed))
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return &Result{Error: err, ServerUsed: uc.config.Address}
	}
	req.Header.Set("Accept", "application/dns-message")

	resp, err := c.doHTTP(req)
	latency := time.Since(start)

	if err != nil {
		if live {
			xlog.Debug("DoH query to %s failed: %v", uc.config.Address, err)
		}
		return &Result{
			Error:      err,
			Latency:    latency,
			ServerUsed: uc.config.Address,
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
		return &Result{
			Error:      fmt.Errorf("DoH server returned %d: %s", resp.StatusCode, string(body)),
			Latency:    latency,
			ServerUsed: uc.config.Address,
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return &Result{Error: err, Latency: latency, ServerUsed: uc.config.Address}
	}

	if len(body) > 65535 {
		return &Result{Error: fmt.Errorf("DoH response too large")}
	}
	r := new(dns.Msg)
	if err := r.Unpack(body); err != nil {
		return &Result{Error: err, Latency: latency, ServerUsed: uc.config.Address}
	}

	return &Result{
		Msg:        r,
		Latency:    latency,
		ServerUsed: uc.config.Address,
	}
}

func (c *DNSClient) SetTimeout(timeout time.Duration) {
	c.mu.Lock()
	if c.timeout == timeout {
		c.mu.Unlock()
		return
	}
	c.timeout = timeout
	hc := *c.httpClient
	hc.Timeout = timeout
	c.httpClient = &hc
	var retired []*streamPool
	for addr, uc := range c.upstreams {
		cp := *uc
		if uc.streams != nil {
			retired = append(retired, uc.streams)
			cp.streams = &streamPool{}
		}
		if uc.dnsClient != nil {
			dc := *uc.dnsClient
			dc.ReadTimeout = timeout
			dc.WriteTimeout = timeout
			cp.dnsClient = &dc
		}
		c.upstreams[addr] = &cp
	}
	c.mu.Unlock()
	for _, pool := range retired {
		pool.retire()
	}
}

type UpstreamStatusInfo struct {
	// 旧字段（保留，向后兼容）
	Status       string  `json:"status"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
	// 新增：统计
	Requests         int64   `json:"requests"`
	Successes        int64   `json:"successes"`
	Failures         int64   `json:"failures"`
	Timeouts         int64   `json:"timeouts"`
	P95LatencyMs     float64 `json:"p95_latency_ms"`
	P99LatencyMs     float64 `json:"p99_latency_ms"`
	AvgLatencyMsHist float64 `json:"avg_latency_ms_hist"`
	// 新增：熔断
	CurrentState string `json:"current_state"` // closed/open/half_open
	TripCount    int64  `json:"trip_count"`
	RecoverCount int64  `json:"recover_count"`
	// 新增：协议
	Protocol string `json:"protocol"`
}

func (c *DNSClient) UpstreamStatuses() map[string]*UpstreamStatusInfo {
	c.mu.RLock()
	snapshot := make(map[string]*upstreamClient, len(c.upstreams))
	for a, u := range c.upstreams {
		snapshot[a] = u
	}
	c.mu.RUnlock()
	statuses := make(map[string]*UpstreamStatusInfo, len(snapshot))
	for addr, uc := range snapshot {
		stat := uc.stats.Snapshot()
		bs := uc.breaker.Snapshot()
		status := "unknown"
		if stat.Requests > 0 {
			status = "up"
			if bs.CurrentState != "closed" || stat.Successes == 0 {
				status = "down"
			}
		}
		statuses[addr] = &UpstreamStatusInfo{Status: status, AvgLatencyMs: stat.AvgLatencyMs, Requests: stat.Requests, Successes: stat.Successes, Failures: stat.Failures, Timeouts: stat.Timeouts, P95LatencyMs: stat.P95LatencyMs, P99LatencyMs: stat.P99LatencyMs, AvgLatencyMsHist: stat.AvgLatencyMs, CurrentState: bs.CurrentState, TripCount: bs.TripCount, RecoverCount: bs.RecoverCount, Protocol: string(uc.config.Protocol)}
	}
	return statuses
}
func (c *DNSClient) doHTTP(r *http.Request) (*http.Response, error) {
	c.mu.RLock()
	hc := c.httpClient
	c.mu.RUnlock()
	return hc.Do(r)
}

func ensurePort(addr, defaultPort string) string {
	_, _, err := net.SplitHostPort(addr)
	if err != nil {
		return net.JoinHostPort(strings.Trim(addr, "[]"), defaultPort)
	}
	return addr
}

func extractHost(urlStr string) string {
	urlStr = strings.TrimPrefix(urlStr, "https://")
	urlStr = strings.TrimPrefix(urlStr, "http://")
	parts := strings.SplitN(urlStr, "/", 2)
	host := parts[0]
	host = strings.TrimSuffix(host, ":443")
	host = strings.TrimSuffix(host, ":80")
	return host
}

func dnsMsgToBase64URL(data []byte) string {
	const encodeURL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

	var buf []byte
	for i := 0; i < len(data); i += 3 {
		b0, b1, b2 := byte(0), byte(0), byte(0)
		remaining := len(data) - i
		b0 = data[i]
		if remaining > 1 {
			b1 = data[i+1]
		}
		if remaining > 2 {
			b2 = data[i+2]
		}

		buf = append(buf,
			encodeURL[b0>>2],
			encodeURL[(b0&0x03)<<4|(b1>>4)],
		)
		if remaining > 1 {
			buf = append(buf, encodeURL[(b1&0x0f)<<2|(b2>>6)])
		}
		if remaining > 2 {
			buf = append(buf, encodeURL[b2&0x3f])
		}
	}

	return string(buf)
}
