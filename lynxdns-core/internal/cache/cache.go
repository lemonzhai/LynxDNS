package cache

import (
	"cmp"
	"container/list"
	"fmt"
	"hash/maphash"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

const maxShards = 16

var cacheSeed = maphash.MakeSeed()

// Key keeps query semantics separate from the domain so a cache hit need not
// assemble or split a composite string.
type Key struct {
	name, upstream string
	flags          uint32
	qtype          uint16
}

func NewKey(domain, upstream string, qtype uint16, flags uint32) Key {
	return Key{name: strings.ToLower(strings.TrimSuffix(domain, ".")), upstream: upstream, qtype: qtype, flags: flags}
}

type CacheEntry struct {
	Key        Key
	Msg        *dns.Msg
	ExpireAt   time.Time
	ServerUsed string
	CreatedAt  time.Time
	negative   bool
	lastUse    atomic.Int64
}

type Stats struct {
	TotalEntries int     `json:"total_entries"`
	MaxSize      int     `json:"max_size"`
	Hits         int64   `json:"hits"`
	Misses       int64   `json:"misses"`
	HitRate      float64 `json:"hit_rate"`
}

type DNSCache struct {
	state atomic.Pointer[cacheState]
	admin sync.Mutex
}

type cacheState struct {
	shards []cacheShard
	size   int
	lazy   bool
}

type cacheShard struct {
	mu      sync.RWMutex
	entries map[Key]*list.Element
	lru     list.List
	maxSize int
	hits    atomic.Int64
	misses  atomic.Int64
}

func New(maxSize int, lazy bool) *DNSCache {
	c := new(DNSCache)
	c.state.Store(newState(maxSize, lazy))
	return c
}

func newState(size int, lazy bool) *cacheState {
	size = max(size, 1)
	n := 1
	for n < maxShards && size/(2*n) >= 64 {
		n *= 2
	}
	s := &cacheState{shards: make([]cacheShard, n), size: size, lazy: lazy}
	for i := range s.shards {
		shard := &s.shards[i]
		shard.maxSize = size / n
		if i < size%n {
			shard.maxSize++
		}
		shard.entries = make(map[Key]*list.Element, shard.maxSize)
	}
	return s
}

func (s *cacheState) shard(key Key) *cacheShard {
	if len(s.shards) == 1 {
		return &s.shards[0]
	}
	return &s.shards[maphash.Comparable(cacheSeed, key)&uint64(len(s.shards)-1)]
}

func (c *DNSCache) Get(domain string, qtype uint16) (*dns.Msg, bool) {
	msg, _, ok := c.GetWithStaleness(domain, qtype)
	return msg, ok
}

func (c *DNSCache) GetWithStaleness(domain string, qtype uint16) (*dns.Msg, bool, bool) {
	return c.GetKey(NewKey(domain, "", qtype, 0))
}

// GetKey returns a private message and the stale state of that same snapshot.
func (c *DNSCache) GetKey(key Key) (*dns.Msg, bool, bool) {
	state := c.state.Load()
	shard := state.shard(key)
	now := time.Now()
	entry, stale := shard.lookup(key, now, state.lazy)
	if entry == nil {
		return nil, false, false
	}
	msg := copyCachedReply(entry.Msg)
	age := uint32(max(0, now.Sub(entry.CreatedAt).Seconds()))
	for _, section := range [][]dns.RR{msg.Answer, msg.Ns, msg.Extra} {
		for _, rr := range section {
			if rr == nil || rr.Header().Rrtype == dns.TypeOPT {
				continue
			}
			h := rr.Header()
			if stale {
				h.Ttl = 1
			} else {
				h.Ttl -= min(h.Ttl, age)
			}
		}
	}
	return msg, stale, true
}

type cachedAReply struct {
	msg      dns.Msg
	question [1]dns.Question
	answer   [1]dns.RR
	record   dns.A
	address  [16]byte
}

// The common single-address reply needs one private allocation, including
// the mutable fields and IP bytes normally copied separately by dns.Msg.
func copyCachedReply(msg *dns.Msg) *dns.Msg {
	if len(msg.Question) == 1 && len(msg.Answer) == 1 && len(msg.Ns) == 0 && len(msg.Extra) == 0 {
		if rr, ok := msg.Answer[0].(*dns.A); ok && rr != nil && len(rr.A) <= 16 {
			out := new(cachedAReply)
			out.msg.MsgHdr, out.msg.Compress = msg.MsgHdr, msg.Compress
			out.question[0], out.record.Hdr = msg.Question[0], rr.Hdr
			copy(out.address[:], rr.A)
			out.record.A = out.address[:len(rr.A):len(rr.A)]
			out.answer[0] = &out.record
			out.msg.Question, out.msg.Answer = out.question[:], out.answer[:]
			return &out.msg
		}
	}
	return msg.Copy()
}

func (s *cacheShard) lookup(key Key, now time.Time, lazy bool) (*CacheEntry, bool) {
	s.mu.RLock()
	elem := s.entries[key]
	if elem == nil {
		s.mu.RUnlock()
		s.misses.Add(1)
		return nil, false
	}
	entry := elem.Value.(*CacheEntry)
	stale := !now.Before(entry.ExpireAt)
	expired := stale && (entry.negative || !lazy || now.Sub(entry.ExpireAt) > 30*time.Second)
	front := s.lru.Front() == elem
	s.mu.RUnlock()
	if expired || !front {
		s.mu.Lock()
		// A concurrent insert or clear may have replaced this entry.
		if current := s.entries[key]; current != nil && current.Value == entry {
			if expired {
				s.lru.Remove(current)
				delete(s.entries, key)
			} else {
				s.lru.MoveToFront(current)
			}
		}
		s.mu.Unlock()
	}
	if expired {
		s.misses.Add(1)
		return nil, false
	}
	s.hits.Add(1)
	entry.lastUse.Store(now.UnixNano())
	return entry, stale
}

func (c *DNSCache) Set(domain string, qtype uint16, msg *dns.Msg, serverUsed string) {
	c.SetKey(NewKey(domain, "", qtype, 0), msg, serverUsed)
}

func (c *DNSCache) SetKey(key Key, msg *dns.Msg, serverUsed string) {
	ttl, soa := cacheTTL(msg)
	if ttl == 0 {
		return
	}
	now := time.Now()
	copied := msg.Copy()
	if soa != nil {
		for _, rr := range copied.Ns {
			if rr.Header().Rrtype == dns.TypeSOA && strings.EqualFold(rr.Header().Name, soa.Hdr.Name) {
				rr.Header().Ttl = ttl
			}
		}
	}
	entry := &CacheEntry{Key: key, Msg: copied, ExpireAt: now.Add(time.Duration(ttl) * time.Second),
		ServerUsed: serverUsed, CreatedAt: now, negative: soa != nil}
	entry.lastUse.Store(now.UnixNano())
	s := c.state.Load().shard(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if elem := s.entries[key]; elem != nil {
		elem.Value = entry
		s.lru.MoveToFront(elem)
		return
	}
	if len(s.entries) >= s.maxSize {
		oldest := s.lru.Back()
		delete(s.entries, oldest.Value.(*CacheEntry).Key)
		s.lru.Remove(oldest)
	}
	s.entries[key] = s.lru.PushFront(entry)
}

func (c *DNSCache) IsLazy() bool { return c.state.Load().lazy }

func (c *DNSCache) IsExpired(domain string, qtype uint16) (bool, error) {
	key := NewKey(domain, "", qtype, 0)
	s := c.state.Load().shard(key)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if elem := s.entries[key]; elem != nil {
		return !time.Now().Before(elem.Value.(*CacheEntry).ExpireAt), nil
	}
	return false, fmt.Errorf("cache entry not found: %s/%d", key.name, key.qtype)
}

func (c *DNSCache) Delete(domain string, qtype uint16) {
	key := NewKey(domain, "", qtype, 0)
	s := c.state.Load().shard(key)
	s.mu.Lock()
	if elem := s.entries[key]; elem != nil {
		s.lru.Remove(elem)
		delete(s.entries, key)
	}
	s.mu.Unlock()
}

func (c *DNSCache) Clear() int {
	c.admin.Lock()
	defer c.admin.Unlock()
	previous := c.state.Load()
	c.state.Store(newState(previous.size, previous.lazy))
	return previous.stats().TotalEntries
}

func (c *DNSCache) Stats() Stats { return c.state.Load().stats() }

func (s *cacheState) stats() Stats {
	stats := Stats{MaxSize: s.size}
	for i := range s.shards {
		shard := &s.shards[i]
		shard.mu.RLock()
		stats.TotalEntries += len(shard.entries)
		shard.mu.RUnlock()
		stats.Hits += shard.hits.Load()
		stats.Misses += shard.misses.Load()
	}
	if total := stats.Hits + stats.Misses; total > 0 {
		stats.HitRate = float64(stats.Hits) / float64(total) * 100
	}
	return stats
}

func (c *DNSCache) Entries(page, pageSize int, domainFilter string) ([]CacheEntryView, int) {
	if page < 1 || pageSize < 1 || pageSize > 1000 {
		return []CacheEntryView{}, 0
	}
	type viewItem struct {
		entry *CacheEntry
		used  int64
	}
	filter := strings.ToLower(domainFilter)
	state := c.state.Load()
	var selected []viewItem
	for i := range state.shards {
		s := &state.shards[i]
		s.mu.RLock()
		for elem := s.lru.Front(); elem != nil; elem = elem.Next() {
			entry := elem.Value.(*CacheEntry)
			if strings.Contains(entry.Key.name, filter) {
				selected = append(selected, viewItem{entry: entry, used: entry.lastUse.Load()})
			}
		}
		s.mu.RUnlock()
	}
	total := len(selected)
	if page-1 > total/pageSize || (page-1)*pageSize >= total {
		return []CacheEntryView{}, total
	}
	slices.SortStableFunc(selected, func(a, b viewItem) int { return cmp.Compare(b.used, a.used) })
	start := (page - 1) * pageSize
	end := min(start+pageSize, total)
	result := make([]CacheEntryView, 0, end-start)
	now := time.Now()
	for _, item := range selected[start:end] {
		entry := item.entry
		qtype := dns.TypeToString[entry.Key.qtype]
		if qtype == "" {
			qtype = "TYPE" + strconv.Itoa(int(entry.Key.qtype))
		}
		domain := entry.Key.name
		if entry.Key.upstream == "" {
			domain = dns.Fqdn(domain)
		}
		ttl := int(max(0, entry.ExpireAt.Sub(now)).Seconds())
		result = append(result, CacheEntryView{Domain: domain, Type: qtype, TTL: ttl, RemainingTTL: ttl,
			ExpireAt: entry.ExpireAt, Value: extractIPs(entry.Msg), ServerUsed: entry.ServerUsed})
	}
	return result, total
}

type CacheEntryView struct {
	Domain       string    `json:"domain"`
	Type         string    `json:"type"`
	TTL          int       `json:"ttl"`
	RemainingTTL int       `json:"remaining_ttl"`
	ExpireAt     time.Time `json:"expire_at"`
	Value        []string  `json:"value"`
	ServerUsed   string    `json:"server_used"`
}

func extractIPs(msg *dns.Msg) []string {
	var ips []string
	for _, rr := range msg.Answer {
		switch v := rr.(type) {
		case *dns.A:
			ips = append(ips, v.A.String())
		case *dns.AAAA:
			ips = append(ips, v.AAAA.String())
		case *dns.CNAME:
			ips = append(ips, v.Target)
		}
	}
	return ips
}

// Reconfigure preserves the cache object shared with the API and invalidates old policy data.
func (c *DNSCache) Reconfigure(size int, lazy bool) {
	c.admin.Lock()
	defer c.admin.Unlock()
	stats := c.state.Load().stats()
	next := newState(size, lazy)
	next.shards[0].hits.Store(stats.Hits)
	next.shards[0].misses.Store(stats.Misses)
	c.state.Store(next)
}
