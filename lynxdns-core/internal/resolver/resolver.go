package resolver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xcache "github.com/lynxdns/lynxdns-core/internal/cache"
	xclient "github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	"github.com/miekg/dns"
)

type Action string

const (
	ActionCacheHit  Action = "cache_hit"
	ActionDomestic  Action = "domestic"
	ActionRemote    Action = "remote"
	ActionAdBlock   Action = "ad_block"
	ActionLeakBlock Action = "leak_block"
	ActionRuleBlock Action = "rule_block"
	ActionRedirect  Action = "redirected"
	ActionDefault   Action = "default"
	ActionFailed    Action = "failed"
)

type QueryLog struct {
	ResponseCode string    `json:"response_code,omitempty"`
	Timestamp    time.Time `json:"timestamp"`
	Domain       string    `json:"domain"`
	Type         string    `json:"type"`
	ClientIP     string    `json:"client_ip"`
	ServerUsed   string    `json:"server_used"`
	ResultIPs    []string  `json:"ips"`
	LatencyMs    float64   `json:"latency_ms"`
	Action       Action    `json:"action"`
	MatchedRule  string    `json:"matched_rule"`
	Cached       bool      `json:"cached"`
	TTL          uint32    `json:"ttl"`
}

type Stats struct {
	TotalQueries      int64            `json:"total_queries"`
	CacheHits         int64            `json:"cache_hits"`
	CacheHitRate      float64          `json:"cache_hit_rate"`
	AvgLatencyMs      float64          `json:"avg_latency_ms"`
	QueriesPerSecond  float64          `json:"queries_per_second"`
	BlockedQueries    int64            `json:"blocked_queries"`
	RedirectedQueries int64            `json:"redirected_queries"`
	ByType            map[string]int64 `json:"by_type"`
	ByStatus          map[string]int64 `json:"by_status"`
	ByAction          map[string]int64 `json:"by_action"`
}

var localDomainSuffixes = []string{
	".lan",
	".local",
	".localhost",
	".home",
	".internal",
	".test",
	".example",
	".invalid",
	".onion",
	".arpa",
}

type queryLogCfg struct {
	queryLevel       string
	cacheLogInterval int
	privacy          string
	persist          bool
	retention        time.Duration
	sizeBytes        int64
}

func queryLogging(log config.LogConfig) queryLogCfg {
	return queryLogCfg{
		queryLevel: log.QueryLevel, cacheLogInterval: log.CacheLogInterval,
		privacy: log.QueryPrivacy, persist: log.PersistQueries,
		retention: time.Duration(log.QueryRetention) * time.Second,
		sizeBytes: int64(log.QueryHistorySizeMB) << 20,
	}
}

type Resolver struct {
	registry   atomic.Pointer[config.ServiceRegistry]
	registryMu sync.Mutex
	leases     atomic.Pointer[localLeases]
	ingress    ingress
	hosts      localHosts
	mu         sync.RWMutex
	cfg        *config.FullConfig
	client     *xclient.DNSClient
	cache      *xcache.DNSCache
	ruleEngine *rules.Engine
	geoManager *geodata.Manager

	totalQueries      int64
	cacheHits         int64
	blockedQueries    int64
	redirectedQueries int64
	totalLatencyNs    int64
	byType            sync.Map
	byStatus          sync.Map
	byAction          sync.Map

	subscribers []chan QueryLog
	subMu       sync.Mutex
	startTime   time.Time

	queryHistory        [QueryHistoryCapacity]*QueryLog
	querySequence       uint64
	queryFloor          uint64
	queryEvictedThrough time.Time
	histMu              sync.Mutex
	historyFile         queryHistoryFile

	queryLogConfig atomic.Value
	cacheLogTimes  sync.Map
	refreshing     sync.Map
	flights        queryFlights
}

func New(cfg *config.FullConfig, client *xclient.DNSClient, cache *xcache.DNSCache, ruleEngine *rules.Engine, geoMgr *geodata.Manager) *Resolver {
	r := &Resolver{
		cfg:        config.Clone(cfg),
		client:     client,
		cache:      cache,
		ruleEngine: ruleEngine,
		geoManager: geoMgr,
		startTime:  time.Now(),
	}
	r.queryLogConfig.Store(queryLogging(cfg.Log))
	r.refreshLeases(cfg.Advanced.Discovery.DHCPLeases)
	if cfg.Advanced.Protection.SystemHosts {
		_ = r.hosts.refresh(systemHostsPath(), true)
	}
	r.initUpstreams()
	return r
}

func (r *Resolver) UpdateConfig(cfg *config.FullConfig) {
	next := config.Clone(cfg)
	_ = r.hosts.refresh(systemHostsPath(), cfg.Advanced.Protection.SystemHosts)
	r.refreshLeases(cfg.Advanced.Discovery.DHCPLeases)
	r.mu.Lock()
	previous := *r.cfg
	// These settings only change outgoing replies. Cached packets retain their upstream TTL.
	previous.Advanced.Cache.ClientTTLMax = next.Advanced.Cache.ClientTTLMax
	previous.Advanced.Cache.RedirectTTL = next.Advanced.Cache.RedirectTTL
	r.cfg = next
	if reflect.DeepEqual(&previous, next) {
		r.mu.Unlock()
		return
	}
	r.queryLogConfig.Store(queryLogging(cfg.Log))
	r.cache.Reconfigure(cfg.Advanced.Cache.Size, cfg.Advanced.Cache.Lazy)
	r.mu.Unlock()
	if previous.Log.QueryPrivacy != next.Log.QueryPrivacy && next.Log.QueryPrivacy != "" && next.Log.QueryPrivacy != "full" {
		if err := r.ClearQueryHistory(); err != nil {
			xlog.Warn("could not clear query history after privacy change: %v", err)
		}
	} else if previous.Log.PersistQueries && !next.Log.PersistQueries {
		if err := r.purgeQueryArchive(); err != nil {
			xlog.Warn("could not remove persisted query history: %v", err)
		}
	}
	r.client.SetTimeout(time.Duration(cfg.Advanced.IdleTimeout) * time.Second)
	r.initUpstreams()
}

func (r *Resolver) initUpstreams() {
	r.mu.RLock()
	defer r.mu.RUnlock()

	seen := make(map[string]bool)
	addUpstream := func(addr string) {
		if !seen[addr] {
			seen[addr] = true
			r.client.AddUpstream(addr)
		}
	}

	for _, addr := range r.cfg.DNS.Domestic {
		addUpstream(addr)
	}
	for _, addr := range r.cfg.DNS.Remote {
		addUpstream(addr)
	}
	for _, addr := range r.cfg.DNS.Bootstrap {
		addUpstream(addr)
	}
}

type ResolutionSample struct {
	Recorded, Timeout, Cached bool
	Elapsed                   time.Duration
	Action                    Action
}

func (r *Resolver) recordAction(action Action, sample *ResolutionSample) {
	r.incrementMap(&r.byAction, string(action))
	if sample != nil {
		sample.Action = action
	}
}

func (r *Resolver) Resolve(msg *dns.Msg, clientAddr string) *dns.Msg {
	return r.ResolveMeasured(msg, clientAddr, nil)
}
func (r *Resolver) ResolveMeasured(msg *dns.Msg, clientAddr string, sample *ResolutionSample) *dns.Msg {
	return r.ResolveMeasuredContext(context.Background(), msg, clientAddr, sample)
}

func (r *Resolver) ResolveMeasuredContext(ctx context.Context, msg *dns.Msg, clientAddr string, sample *ResolutionSample) *dns.Msg {
	if len(msg.Question) != 1 || msg.Opcode != dns.OpcodeQuery {
		return new(dns.Msg).SetRcode(msg, dns.RcodeFormatError)
	}

	q := msg.Question[0]
	domain := strings.TrimSuffix(q.Name, ".")
	qtypeStr := dns.TypeToString[q.Qtype]
	cfg := r.getConfig()
	if r.ingress.check(cfg, clientAddr, config.VerifiedClientID(ctx), q, true) != "" {
		return localResponse(msg, dns.RcodeRefused)
	}

	atomic.AddInt64(&r.totalQueries, 1)
	r.incrementMap(&r.byType, qtypeStr)

	start := time.Now()

	result := r.resolveWithRules(ctx, msg, domain, q, clientAddr, sample, cfg)

	latency := time.Since(start)
	if sample != nil {
		sample.Recorded = true
		sample.Elapsed = latency
	}
	atomic.AddInt64(&r.totalLatencyNs, latency.Nanoseconds())

	if result != nil && result.Rcode == dns.RcodeSuccess {
		r.incrementMap(&r.byStatus, "success")
	} else {
		r.incrementMap(&r.byStatus, "failed")
	}

	return result
}

func (r *Resolver) resolveWithRules(ctx context.Context, msg *dns.Msg, domain string, q dns.Question, clientAddr string, sample *ResolutionSample, cfg *config.FullConfig) *dns.Msg {
	policy := r.selectQueryPolicy(msg, domain, cfg, clientAddr, config.VerifiedClientID(ctx), config.DNSLabel(ctx), nil)
	if policy.reply != nil {
		return r.recordLocalReply(policy.reply, domain, clientAddr, q.Qtype, policy.action, policy.logRule, sample)
	}
	return r.forwardToGroup(ctx, msg, domain, q, clientAddr, cfg, policy, sample)
}

func (r *Resolver) recordLocalReply(reply *dns.Msg, domain, clientAddr string, qtype uint16, action Action, matchedRule string, sample *ResolutionSample) *dns.Msg {
	switch action {
	case ActionRuleBlock, ActionAdBlock, ActionLeakBlock:
		atomic.AddInt64(&r.blockedQueries, 1)
	case ActionRedirect:
		atomic.AddInt64(&r.redirectedQueries, 1)
	}
	r.recordAction(action, sample)
	r.emitLog(QueryLog{
		Domain: domain, Type: dns.TypeToString[qtype], ClientIP: clientAddr,
		Action: action, MatchedRule: matchedRule,
	}, reply)
	return reply
}

func (r *Resolver) forwardToGroup(ctx context.Context, msg *dns.Msg, domain string, q dns.Question, clientAddr string, cfg *config.FullConfig, policy queryPolicy, sample *ResolutionSample) *dns.Msg {
	policy.responseFilter.cfg = cfg
	servers := policy.servers
	upstream := policy.upstreamQuery(msg)
	// Cache only ordinary IN questions. EDNS options, DNSSEC, CD and non-IN
	// questions must not share an answer with queries of different semantics.
	cacheable := cfg.Advanced.Cache.Enabled && q.Qclass == dns.ClassINET && !msg.CheckingDisabled && len(msg.Question) == 1 && !transactionSigned(msg)
	var queryFlags uint32
	if opt := msg.IsEdns0(); opt != nil {
		if opt.Do() || len(opt.Option) > 0 || opt.Version() != 0 {
			cacheable = false
		}
		queryFlags = uint32(opt.UDPSize())
	}
	if upstream.RecursionDesired {
		queryFlags |= 1 << 16
	}
	if upstream.AuthenticatedData {
		queryFlags |= 1 << 17
	}
	key := xcache.NewKey(upstream.Question[0].Name, cfg.UpstreamCacheKey(servers), q.Qtype, queryFlags)
	if cacheable {
		if cached, stale, ok := r.cache.GetKey(key); ok {
			if stale {
				if _, running := r.refreshing.LoadOrStore(key, true); !running {
					request := upstream.Copy()
					go func() {
						defer r.refreshing.Delete(key)
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						result := r.client.QueryGroup(ctx, request, servers, cfg.Advanced.Concurrency)
						if result.Error == nil {
							r.cacheIfCurrent(cfg, key, result)
						}
					}()
				}
			}
			cached.Id = msg.Id
			if policy.rewriteName == "" {
				cached.Question = append(cached.Question[:0], msg.Question...)
			}
			if reason := policy.responseFilter.inspect(upstream.Question[0], cached); reason.value != "" {
				return r.recordLocalReply(blockedReply(msg, cfg, reason.decision), domain, clientAddr, q.Qtype, ActionAdBlock, reason.logRule(), sample)
			}
			limitClientTTL(cached, cfg.Advanced.Cache.ClientTTLMax)
			policy.applyCNAME(msg, cached, cfg.Advanced.Cache.RedirectTTL)
			atomic.AddInt64(&r.cacheHits, 1)
			action, matched := ActionCacheHit, ""
			if policy.rewriteName != "" {
				action, matched = ActionRedirect, policy.logRule
				atomic.AddInt64(&r.redirectedQueries, 1)
			}
			r.recordAction(action, sample)
			if sample != nil {
				sample.Cached = true
			}
			r.emitLog(QueryLog{
				Domain: domain, Type: dns.TypeToString[q.Qtype], ClientIP: clientAddr,
				ServerUsed: "cache", Action: action, MatchedRule: matched, Cached: true,
			}, cached)
			return cached
		}
	}
	// EDNS UDP size and other sections can affect the upstream result. Share
	// only plain questions, then patch each copy for the original caller.
	shared := cacheable && len(upstream.Answer) == 0 && len(upstream.Ns) == 0 && len(upstream.Extra) == 0
	var result *xclient.Result
	if shared {
		request := upstream.Copy()
		result = r.flights.resolve(ctx, queryFlightKey{config: cfg, cache: key}, func(ctx context.Context) *xclient.Result {
			result := r.client.QueryGroup(ctx, request, servers, cfg.Advanced.Concurrency)
			if result.Error == nil && ctx.Err() == nil {
				r.cacheIfCurrent(cfg, key, result)
			}
			return result
		})
		if result.Msg != nil {
			result.Msg.Id = msg.Id
			result.Msg.Question = append(result.Msg.Question[:0], upstream.Question...)
		}
	} else {
		attempt, cancel := context.WithTimeout(ctx, upstreamDeadline)
		result = r.client.QueryGroup(attempt, upstream, servers, cfg.Advanced.Concurrency)
		cancel()
	}

	if result.Error != nil {
		if errors.Is(result.Error, context.DeadlineExceeded) || os.IsTimeout(result.Error) {
			r.incrementMap(&r.byStatus, "timeout")
			if sample != nil {
				sample.Timeout = true
			}
		}
		r.recordAction(ActionFailed, sample)
		r.emitLog(QueryLog{
			Domain:      domain,
			Type:        dns.TypeToString[q.Qtype],
			ClientIP:    clientAddr,
			ServerUsed:  fmt.Sprintf("%v", servers),
			LatencyMs:   float64(result.Latency.Microseconds()) / 1000.0,
			Action:      ActionFailed,
			MatchedRule: result.Error.Error(),
		}, nil)
		return new(dns.Msg).SetRcode(msg, dns.RcodeServerFailure)
	}

	if cacheable && !shared {
		r.cacheIfCurrent(cfg, key, result)
	}
	if reason := policy.responseFilter.inspect(upstream.Question[0], result.Msg); reason.value != "" {
		return r.recordLocalReply(blockedReply(msg, cfg, reason.decision), domain, clientAddr, q.Qtype, ActionAdBlock, reason.logRule(), sample)
	}
	// Set stores a deep copy with the upstream TTL, and Get returns a private, aged copy.
	limitClientTTL(result.Msg, cfg.Advanced.Cache.ClientTTLMax)
	policy.applyCNAME(msg, result.Msg, cfg.Advanced.Cache.RedirectTTL)
	if policy.rewriteName != "" {
		atomic.AddInt64(&r.redirectedQueries, 1)
	}
	r.recordAction(policy.action, sample)

	r.emitLog(QueryLog{
		Domain:      domain,
		Type:        dns.TypeToString[q.Qtype],
		ClientIP:    clientAddr,
		ServerUsed:  result.ServerUsed,
		LatencyMs:   float64(result.Latency.Microseconds()) / 1000.0,
		Action:      policy.action,
		MatchedRule: policy.logRule,
	}, result.Msg)

	return result.Msg
}

func (r *Resolver) cacheIfCurrent(cfg *config.FullConfig, key xcache.Key, result *xclient.Result) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.cfg == cfg && !transactionSigned(result.Msg) {
		r.cache.SetKey(key, result.Msg, result.ServerUsed)
	}
}

// Lookup runs a fresh diagnostic query without updating the resolver cache or statistics.
func (r *Resolver) Lookup(ctx context.Context, domain string, qtype uint16) (*LookupResult, error) {
	return r.LookupWithOptions(ctx, domain, qtype, LookupOptions{})
}

type LookupOptions struct {
	DNSLabel string
	ClientIP string
	ClientID string
	Trace    bool
}

// LookupWithOptions can simulate a client for this diagnostic invocation.
// Live listeners obtain certificate identity exclusively from their transport.
func (r *Resolver) LookupWithOptions(ctx context.Context, domain string, qtype uint16, options LookupOptions) (*LookupResult, error) {
	begin := time.Now()
	msg := new(dns.Msg).SetQuestion(dns.Fqdn(domain), qtype)
	msg.RecursionDesired = true
	msg.SetEdns0(uint16(xclient.DefaultEDNSSize), false)

	ql := &LookupResult{QueryLog: QueryLog{
		Timestamp: begin.UTC(),
		Domain:    domain,
		Type:      dns.TypeToString[qtype],
		ClientIP:  options.ClientIP,
	}}
	if options.Trace {
		ql.Trace = new(LookupTrace)
		defer func() { ql.Trace.DurationMS = float64(time.Since(begin)) / float64(time.Millisecond) }()
	}
	cfg := r.getConfig()
	policy := r.selectQueryPolicy(msg, strings.TrimSuffix(msg.Question[0].Name, "."), cfg, options.ClientIP, options.ClientID, options.DNSLabel, ql)
	if ql.Trace != nil {
		ql.Trace.Client.ClientID = options.ClientID
		ql.Trace.Client.Label = options.DNSLabel
	}
	if policy.match.Source != "" {
		ql.Match = &policy.match
	}
	if policy.reply != nil {
		if ql.Trace != nil {
			// A local rule may have superseded an earlier routing decision.
			ql.Trace.UpstreamGroup, ql.Trace.UpstreamReason = "", ""
		}
		ql.Action, ql.MatchedRule = policy.action, policy.lookupRule
		return ql.withReply(policy.reply), nil
	}

	start := time.Now()
	query := policy.upstreamQuery(msg)
	result, attempts := r.client.InspectGroup(ctx, query, policy.servers, cfg.Advanced.Concurrency, options.Trace)
	ql.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
	if ql.Trace != nil {
		ql.Trace.UpstreamName = query.Question[0].Name
		ql.Trace.Attempts = attempts
	}
	if result.Error != nil {
		if ql.Trace != nil {
			switch {
			case errors.Is(result.Error, context.DeadlineExceeded), os.IsTimeout(result.Error):
				ql.Trace.Error = "timeout"
			case errors.Is(result.Error, context.Canceled):
				ql.Trace.Error = "canceled"
			default:
				ql.Trace.Error = "upstream_failed"
			}
			ql.Action = ActionFailed
			ql.withReply(new(dns.Msg).SetRcode(msg, dns.RcodeServerFailure))
		}
		return ql, result.Error
	}

	ql.ServerUsed = result.ServerUsed
	if options.Trace {
		ql.ServerUsed = xclient.DiagnosticAddress(result.ServerUsed)
	}
	policy.responseFilter.cfg = cfg
	if reason := policy.responseFilter.inspect(query.Question[0], result.Msg); reason.value != "" {
		ql.Action, ql.MatchedRule = ActionAdBlock, reason.logRule()
		match := filterLookupMatch(reason.decision)
		match.RecordType = dns.Type(reason.rrtype).String()
		match.RecordValue = reason.value
		ql.Match = &match
		if ql.Trace != nil {
			ql.Trace.ResponseFilter = &match
		}
		return ql.withReply(blockedReply(msg, cfg, reason.decision)), nil
	}
	ql.Action = policy.action
	ql.MatchedRule = string(policy.action)
	limitClientTTL(result.Msg, cfg.Advanced.Cache.ClientTTLMax)
	if policy.rewriteName != "" {
		ql.MatchedRule = policy.lookupRule
		policy.applyCNAME(msg, result.Msg, cfg.Advanced.Cache.RedirectTTL)
	}
	return ql.withReply(result.Msg), nil
}

func (r *Resolver) GetStats() Stats {
	total := atomic.LoadInt64(&r.totalQueries)
	hits := atomic.LoadInt64(&r.cacheHits)
	blocked := atomic.LoadInt64(&r.blockedQueries)
	redirected := atomic.LoadInt64(&r.redirectedQueries)
	totalLatNs := atomic.LoadInt64(&r.totalLatencyNs)

	var avgLat float64
	if total > 0 {
		avgLat = float64(totalLatNs) / float64(total) / 1e6
	}

	var hitRate float64
	if total > 0 {
		hitRate = float64(hits) / float64(total) * 100
	}

	uptime := time.Since(r.startTime).Seconds()
	var qps float64
	if uptime > 0 {
		qps = float64(total) / uptime
	}

	return Stats{
		TotalQueries:      total,
		CacheHits:         hits,
		CacheHitRate:      hitRate,
		AvgLatencyMs:      avgLat,
		QueriesPerSecond:  qps,
		BlockedQueries:    blocked,
		RedirectedQueries: redirected,
		ByType:            r.syncMapToMap(&r.byType),
		ByStatus:          r.syncMapToMap(&r.byStatus),
		ByAction:          r.syncMapToMap(&r.byAction),
	}
}

func (r *Resolver) Subscribe() chan QueryLog {
	r.subMu.Lock()
	defer r.subMu.Unlock()
	ch := make(chan QueryLog, 256)
	r.subscribers = append(r.subscribers, ch)
	return ch
}

func (r *Resolver) Unsubscribe(ch chan QueryLog) {
	r.subMu.Lock()
	defer r.subMu.Unlock()
	for i, sub := range r.subscribers {
		if sub == ch {
			r.subscribers = append(r.subscribers[:i], r.subscribers[i+1:]...)
			close(ch)
			return
		}
	}
}

func (r *Resolver) Uptime() time.Duration {
	return time.Since(r.startTime)
}

var queryLogLabels = map[Action]string{
	ActionDomestic:  "国内",
	ActionRemote:    "远程",
	ActionCacheHit:  "缓存",
	ActionAdBlock:   "广告拦截",
	ActionLeakBlock: "防泄漏",
	ActionRuleBlock: "规则拦截",
	ActionRedirect:  "重定向",
	ActionDefault:   "默认",
	ActionFailed:    "超时",
}

func actionLabel(a Action) string {
	if label, ok := queryLogLabels[a]; ok {
		return label
	}
	return string(a)
}

// IsQueryLogMessage recognizes the action label and separator in a plain DNS query log line.
func IsQueryLogMessage(message string) bool {
	label, rest, ok := strings.Cut(message, "  ")
	if !ok || rest == "" {
		return false
	}
	for _, queryLabel := range queryLogLabels {
		if label == queryLabel {
			return true
		}
	}
	return false
}

func isIP(s string) bool {
	return net.ParseIP(s) != nil
}

func hasTypePrefix(s string) bool {
	return strings.HasPrefix(s, "HTTPS:") ||
		strings.HasPrefix(s, "SVCB:") ||
		strings.HasPrefix(s, "MX:") ||
		strings.HasPrefix(s, "TXT:") ||
		strings.HasPrefix(s, "NS:")
}

func formatResults(ips []string) string {
	if len(ips) == 0 {
		return "(无记录)"
	}
	var cnames []string
	var addrs []string
	var others []string
	for _, ip := range ips {
		if isIP(ip) {
			addrs = append(addrs, ip)
		} else if hasTypePrefix(ip) {
			others = append(others, ip)
		} else {
			cnames = append(cnames, ip)
		}
	}
	var parts []string
	if len(cnames) > 0 {
		parts = append(parts, "CNAME:"+strings.Join(cnames, ","))
	}
	if len(addrs) > 0 {
		if len(addrs) > 3 {
			parts = append(parts, addrs[0]+",+"+fmt.Sprintf("%d", len(addrs)-1))
		} else {
			parts = append(parts, strings.Join(addrs, ","))
		}
	}
	parts = append(parts, others...)
	return strings.Join(parts, " | ")
}

func formatRule(rule string) string {
	if rule == "" || rule == "geosite:matched" || rule == "default_policy" {
		return ""
	}
	return rule
}

func (r *Resolver) emitLog(ql QueryLog, reply *dns.Msg) {
	qlc := r.queryLogConfig.Load().(queryLogCfg)
	if qlc.privacy == "off" {
		return
	}
	ql.Timestamp = time.Now().UTC()
	if reply != nil {
		ql.ResponseCode = dns.RcodeToString[reply.Rcode]
		ql.TTL = firstAnswerTTL(reply)
		if qlc.privacy != "redacted" {
			ql.ResultIPs = extractIPsFromMsg(reply)
		}
	}
	ql = redactQuery(ql, qlc.privacy)
	queryLevel := qlc.queryLevel
	cacheLogInterval := qlc.cacheLogInterval

	shouldLog := queryLevel != "off"

	if shouldLog && ql.Action == ActionCacheHit && cacheLogInterval > 0 {
		key := ql.Type + ":" + ql.Domain
		now := time.Now()
		if last, ok := r.cacheLogTimes.Load(key); ok {
			if now.Sub(last.(time.Time)) < time.Duration(cacheLogInterval)*time.Second {
				shouldLog = false
			} else {
				r.cacheLogTimes.Store(key, now)
			}
		} else {
			if cacheLogInterval > 0 {
				var count int
				r.cacheLogTimes.Range(func(_, _ interface{}) bool {
					count++
					return count < 8192
				})
				if count >= 8192 {
					r.cacheLogTimes.Range(func(k, v interface{}) bool {
						if now.Sub(v.(time.Time)) > time.Duration(cacheLogInterval)*time.Second {
							r.cacheLogTimes.Delete(k)
						}
						return true
					})
				}
			}
			r.cacheLogTimes.Store(key, now)
		}
	}

	if shouldLog {
		var color string
		switch ql.Action {
		case ActionDomestic:
			color = xlog.ColorDomestic
		case ActionRemote:
			color = xlog.ColorRemote
		case ActionCacheHit:
			color = xlog.ColorCacheHit
		case ActionAdBlock:
			color = xlog.ColorAdBlock
		case ActionLeakBlock:
			color = xlog.ColorLeakBlock
		case ActionRuleBlock:
			color = xlog.ColorRuleBlock
		case ActionFailed:
			color = xlog.ColorFailed
		case ActionRedirect:
			color = xlog.ColorRedirect
		case ActionDefault:
			color = xlog.ColorDefault
		default:
			color = xlog.ColorDefault
		}

		label := actionLabel(ql.Action)
		labelColored := color + label + xlog.ColorDefault

		switch ql.Action {
		case ActionCacheHit:
			results := formatResults(ql.ResultIPs)
			if results == "(无记录)" {
				xlog.ColorInfoMulti(color, "%s  %s", labelColored, ql.Domain)
			} else {
				xlog.ColorInfoMulti(color, "%s  %s → %s  cache", labelColored, ql.Domain, results)
			}
		case ActionAdBlock, ActionLeakBlock, ActionRuleBlock:
			rule := formatRule(ql.MatchedRule)
			if rule != "" {
				xlog.ColorInfoMulti(color, "%s  %s  [%s]", labelColored, ql.Domain, rule)
			} else {
				xlog.ColorInfoMulti(color, "%s  %s", labelColored, ql.Domain)
			}
		case ActionFailed:
			xlog.ColorInfoMulti(color, "%s  %s  %.0fms %s  %s", labelColored, ql.Domain, ql.LatencyMs, ql.ServerUsed, ql.MatchedRule)
		default:
			results := formatResults(ql.ResultIPs)
			rule := formatRule(ql.MatchedRule)
			var debugExtra string
			if queryLevel == "debug" {
				parts := make([]string, 0, 2)
				if ql.TTL > 0 {
					parts = append(parts, fmt.Sprintf("TTL=%d", ql.TTL))
				}
				if ql.ClientIP != "" {
					parts = append(parts, "client="+ql.ClientIP)
				}
				if len(parts) > 0 {
					debugExtra = "  " + strings.Join(parts, " ")
				}
			}
			if rule != "" {
				xlog.ColorInfoMulti(color, "%s  %s → %s  %.0fms %s  [%s]%s", labelColored, ql.Domain, results, ql.LatencyMs, ql.ServerUsed, rule, debugExtra)
			} else {
				xlog.ColorInfoMulti(color, "%s  %s → %s  %.0fms %s%s", labelColored, ql.Domain, results, ql.LatencyMs, ql.ServerUsed, debugExtra)
			}
		}
	}

	r.recordQuery(ql)

	r.subMu.Lock()
	defer r.subMu.Unlock()

	for _, sub := range r.subscribers {
		select {
		case sub <- ql:
		default:
		}
	}
}

// QueryObservationIdentity keeps per-domain and per-client metrics anonymous
// under the same privacy preference as the query history.
func (r *Resolver) QueryObservationIdentity(domain, client string) (string, string) {
	switch r.queryLogConfig.Load().(queryLogCfg).privacy {
	case "off", "redacted":
		return "", ""
	default:
		return domain, client
	}
}

func redirectTTL(match *rules.MatchResult, cfg *config.FullConfig) uint32 {
	if match.TTL != nil {
		return *match.TTL
	}
	return cfg.Advanced.Cache.RedirectTTL
}

func firstAnswerTTL(msg *dns.Msg) uint32 {
	if len(msg.Answer) == 0 {
		return 0
	}
	return msg.Answer[0].Header().Ttl
}

// A transaction signature covers the TTLs and other fields of the entire message.
func transactionSigned(msg *dns.Msg) bool {
	for _, rr := range msg.Extra {
		switch sig := rr.(type) {
		case *dns.TSIG:
			return true
		case *dns.SIG:
			if sig.TypeCovered == 0 {
				return true
			}
		}
	}
	return false
}

func limitClientTTL(msg *dns.Msg, maxTTL *uint32) {
	if maxTTL == nil || transactionSigned(msg) {
		return
	}
	// OPT uses its TTL field for EDNS metadata. Only change RR headers:
	// SOA.MINIMUM and RRSIG.OrigTtl are record data covered by DNSSEC.
	for _, section := range [][]dns.RR{msg.Answer, msg.Ns, msg.Extra} {
		for _, rr := range section {
			if rr != nil && rr.Header().Rrtype != dns.TypeOPT {
				h := rr.Header()
				h.Ttl = min(h.Ttl, *maxTTL)
			}
		}
	}
}

func redirectResponse(msg *dns.Msg, q dns.Question, targetIP string, ttl uint32) *dns.Msg {
	resp := new(dns.Msg)
	resp.SetReply(msg)
	resp.Authoritative = true
	resp.RecursionAvailable = true

	ip := net.ParseIP(targetIP)
	header := dns.RR_Header{Name: q.Name, Rrtype: q.Qtype, Class: dns.ClassINET, Ttl: ttl}
	switch q.Qtype {
	case dns.TypeAAAA:
		if ip != nil && ip.To4() == nil {
			resp.Answer = []dns.RR{&dns.AAAA{Hdr: header, AAAA: ip}}
		}
	case dns.TypeA:
		if ipv4 := ip.To4(); ipv4 != nil {
			resp.Answer = []dns.RR{&dns.A{Hdr: header, A: ipv4}}
		}
	}

	return resp
}

func isLocalDomain(domain string) bool {
	lower := strings.ToLower(domain)
	for _, suffix := range localDomainSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return !strings.Contains(lower, ".")
}

func (r *Resolver) getConfig() *config.FullConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func (r *Resolver) incrementMap(m *sync.Map, key string) {
	value, ok := m.Load(key)
	if !ok {
		value, _ = m.LoadOrStore(key, new(atomic.Int64))
	}
	value.(*atomic.Int64).Add(1)
}

func (r *Resolver) syncMapToMap(m *sync.Map) map[string]int64 {
	result := make(map[string]int64)
	m.Range(func(key, value interface{}) bool {
		result[key.(string)] = value.(*atomic.Int64).Load()
		return true
	})
	return result
}

func extractIPsFromMsg(msg *dns.Msg) []string {
	var ips []string
	for _, rr := range msg.Answer {
		switch v := rr.(type) {
		case *dns.A:
			ips = append(ips, v.A.String())
		case *dns.AAAA:
			ips = append(ips, v.AAAA.String())
		case *dns.CNAME:
			ips = append(ips, v.Target)
		case *dns.HTTPS:
			if v.Priority == 0 {
				ips = append(ips, "HTTPS:alias "+v.Target)
			} else {
				ips = append(ips, "HTTPS:"+v.Target)
			}
		case *dns.SVCB:
			if v.Priority == 0 {
				ips = append(ips, "SVCB:alias "+v.Target)
			} else {
				ips = append(ips, "SVCB:"+v.Target)
			}
		case *dns.MX:
			ips = append(ips, "MX:"+v.Mx)
		case *dns.TXT:
			if len(v.Txt) > 0 {
				ips = append(ips, "TXT:"+strings.Join(v.Txt, " "))
			}
		case *dns.NS:
			ips = append(ips, "NS:"+v.Ns)
		}
	}
	return ips
}
