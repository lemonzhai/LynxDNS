package cache

import (
	"container/list"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

type CacheEntry struct {
	Key        string
	Msg        *dns.Msg
	ExpireAt   time.Time
	ServerUsed string
	CreatedAt  time.Time
}

type Stats struct {
	TotalEntries int     `json:"total_entries"`
	MaxSize      int     `json:"max_size"`
	Hits         int64   `json:"hits"`
	Misses       int64   `json:"misses"`
	HitRate      float64 `json:"hit_rate"`
}

type DNSCache struct {
	mu      sync.RWMutex
	entries map[string]*list.Element
	lruList *list.List
	maxSize int
	lazy    bool
	hits    int64
	misses  int64
}

func New(maxSize int, lazy bool) *DNSCache {
	if maxSize < 1 {
		maxSize = 1
	}
	return &DNSCache{
		entries: make(map[string]*list.Element, maxSize),
		lruList: list.New(),
		maxSize: maxSize,
		lazy:    lazy,
	}
}

func key(domain string, qtype uint16) string {
	return strings.ToLower(dns.Fqdn(domain)) + "/" + strconv.Itoa(int(qtype))
}

func (c *DNSCache) Get(domain string, qtype uint16) (*dns.Msg, bool) {
	k := key(domain, qtype)
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[k]
	if !ok {
		c.misses++
		return nil, false
	}
	entry := elem.Value.(*CacheEntry)
	now := time.Now()
	stale := !now.Before(entry.ExpireAt)
	// Stale answers are bounded to 30 seconds and returned with a one-second TTL.
	if stale && (!c.lazy || now.Sub(entry.ExpireAt) > 30*time.Second) {
		c.misses++
		delete(c.entries, k)
		c.lruList.Remove(elem)
		return nil, false
	}
	c.hits++
	c.lruList.MoveToFront(elem)
	msg := copyMsg(entry.Msg)
	age := uint32(max(0, now.Sub(entry.CreatedAt).Seconds()))
	for _, section := range [][]dns.RR{msg.Answer, msg.Ns, msg.Extra} {
		for _, rr := range section {
			if rr == nil || rr.Header().Rrtype == dns.TypeOPT {
				continue
			}
			h := rr.Header()
			if stale {
				h.Ttl = 1
			} else if h.Ttl > age {
				h.Ttl -= age
			} else {
				h.Ttl = 0
			}
		}
	}
	return msg, true
}

func (c *DNSCache) Set(domain string, qtype uint16, msg *dns.Msg, serverUsed string) {
	if msg == nil || len(msg.Answer) == 0 || msg.Truncated || msg.Rcode != dns.RcodeSuccess {
		return
	}

	ttl := extractMinTTL(msg)
	if ttl == 0 {
		return
	}

	k := key(domain, qtype)
	entry := &CacheEntry{
		Key:        k,
		Msg:        copyMsg(msg),
		ExpireAt:   time.Now().Add(time.Duration(ttl) * time.Second),
		ServerUsed: serverUsed,
		CreatedAt:  time.Now(),
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.entries[k]; ok {
		elem.Value = entry
		c.lruList.MoveToFront(elem)
		return
	}

	if len(c.entries) >= c.maxSize {
		c.evictOne()
	}

	elem := c.lruList.PushFront(entry)
	c.entries[k] = elem
}

func (c *DNSCache) IsLazy() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lazy
}

func (c *DNSCache) IsExpired(domain string, qtype uint16) (bool, error) {
	k := key(domain, qtype)
	c.mu.RLock()
	defer c.mu.RUnlock()
	elem, ok := c.entries[k]

	if !ok {
		return false, fmt.Errorf("cache entry not found: %s", k)
	}
	entry := elem.Value.(*CacheEntry)
	return time.Now().After(entry.ExpireAt), nil
}

func (c *DNSCache) Delete(domain string, qtype uint16) {
	k := key(domain, qtype)
	c.mu.Lock()
	if elem, ok := c.entries[k]; ok {
		c.lruList.Remove(elem)
		delete(c.entries, k)
	}
	c.mu.Unlock()
}

func (c *DNSCache) Clear() int {
	c.mu.Lock()
	count := len(c.entries)
	c.entries = make(map[string]*list.Element, c.maxSize)
	c.lruList.Init()
	c.hits = 0
	c.misses = 0
	c.mu.Unlock()
	return count
}

func (c *DNSCache) Stats() Stats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	total := c.hits + c.misses
	var hitRate float64
	if total > 0 {
		hitRate = float64(c.hits) / float64(total) * 100
	}

	return Stats{
		TotalEntries: len(c.entries),
		MaxSize:      c.maxSize,
		Hits:         c.hits,
		Misses:       c.misses,
		HitRate:      hitRate,
	}
}

func (c *DNSCache) Entries(page, pageSize int, domainFilter string) ([]CacheEntryView, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if page < 1 || pageSize < 1 || pageSize > 1000 {
		return []CacheEntryView{}, 0
	}
	var all []CacheEntryView
	for e := c.lruList.Front(); e != nil; e = e.Next() {
		entry := e.Value.(*CacheEntry)
		parts := strings.SplitN(entry.Key, "/", 2)
		domain := parts[0]
		domain = strings.SplitN(domain, "|", 2)[0]
		qtype := ""
		if len(parts) > 1 {
			n, _ := strconv.Atoi(parts[1])
			qtype = dns.TypeToString[uint16(n)]
			if qtype == "" {
				qtype = "TYPE" + parts[1]
			}
		}

		if domainFilter != "" && !strings.Contains(strings.ToLower(domain), strings.ToLower(domainFilter)) {
			continue
		}

		ips := extractIPs(entry.Msg)
		ttl := entry.ExpireAt.Sub(time.Now())
		if ttl < 0 {
			ttl = 0
		}

		all = append(all, CacheEntryView{
			Domain:       domain,
			Type:         qtype,
			TTL:          int(ttl.Seconds()),
			RemainingTTL: int(ttl.Seconds()),
			ExpireAt:     entry.ExpireAt,
			Value:        ips,
			ServerUsed:   entry.ServerUsed,
		})
	}

	total := len(all)
	if page-1 > total/pageSize {
		return []CacheEntryView{}, total
	}
	start := (page - 1) * pageSize
	if start >= total {
		return []CacheEntryView{}, total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	return all[start:end], total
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

func (c *DNSCache) evictOne() {
	oldest := c.lruList.Back()
	if oldest != nil {
		entry := oldest.Value.(*CacheEntry)
		delete(c.entries, entry.Key)
		c.lruList.Remove(oldest)
	}
}

func copyMsg(msg *dns.Msg) *dns.Msg {
	return msg.Copy()
}

func extractMinTTL(msg *dns.Msg) uint32 {
	var minTTL uint32 = ^uint32(0)
	found := false
	for _, rr := range msg.Answer {
		if rr != nil {
			ttl := rr.Header().Ttl
			if ttl < minTTL {
				minTTL = ttl
			}
			found = true
		}
	}
	if !found {
		return 0
	}
	return minTTL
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
	if size < 1 {
		size = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxSize = size
	c.lazy = lazy
	c.entries = make(map[string]*list.Element, size)
	c.lruList.Init()
}
