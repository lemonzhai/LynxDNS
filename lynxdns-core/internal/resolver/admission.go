package resolver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/miekg/dns"
)

// Rotate entire per-second maps. A stream of unique source addresses cannot
// grow memory indefinitely, even on a public-facing listener.
type ingress struct {
	mu              sync.Mutex
	epoch           int64
	counts          map[netip.Prefix]int
	denied, limited atomic.Uint64
}

func (a *ingress) check(cfg *config.FullConfig, peer, id string, q dns.Question, live bool) string {
	reason, bucket := cfg.CheckAccess(peer, id, q.Name, q.Qtype)
	if reason == "" && cfg.Advanced.Access.RefuseAny && q.Qtype == dns.TypeANY {
		reason = "refuse_any"
	}
	if !live {
		return reason
	}
	if reason != "" {
		a.denied.Add(1)
		return reason
	}
	if !bucket.IsValid() {
		return ""
	}
	a.mu.Lock()
	now := time.Now().Unix()
	defer a.mu.Unlock()
	if a.epoch != now || a.counts == nil {
		a.epoch = now
		clear(a.counts)
		if a.counts == nil {
			a.counts = make(map[netip.Prefix]int)
		}
	}
	n := a.counts[bucket]
	if n >= cfg.Advanced.Access.Rate || n == 0 && len(a.counts) >= 16384 {
		a.limited.Add(1)
		return "ratelimit"
	}
	a.counts[bucket] = n + 1
	return ""
}

type hostsSnapshot struct {
	names   map[string][]netip.Addr
	reverse map[string][]string
}
type localHosts struct {
	snapshot atomic.Pointer[hostsSnapshot]
	mu       sync.Mutex
	path     string
	stamp    time.Time
	size     int64
	failed   atomic.Bool
}

func systemHostsPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

func readHosts(src io.Reader) (*hostsSnapshot, error) {
	rows := &hostsSnapshot{names: make(map[string][]netip.Addr), reverse: make(map[string][]string)}
	scan := bufio.NewScanner(src)
	for scan.Scan() {
		left, _, _ := strings.Cut(scan.Text(), "#")
		parts := strings.Fields(left)
		if len(parts) < 2 {
			continue
		}
		ip, err := netip.ParseAddr(parts[0])
		if err != nil || ip.Zone() != "" {
			continue
		}
		ip = ip.Unmap()
		rev, _ := dns.ReverseAddr(ip.String())
		for _, raw := range parts[1:] {
			name := filters.NormalizeDomain(raw)
			if name == "" {
				continue
			}
			if len(rows.names[name]) < 64 && !slices.Contains(rows.names[name], ip) {
				rows.names[name] = append(rows.names[name], ip)
			}
			if len(rows.reverse[rev]) < 64 && !slices.Contains(rows.reverse[rev], name) {
				rows.reverse[rev] = append(rows.reverse[rev], name)
			}
		}
	}
	return rows, scan.Err()
}

func (h *localHosts) refresh(path string, enabled bool) (err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { h.failed.Store(err != nil) }()
	if !enabled {
		h.snapshot.Store(nil)
		h.path = ""
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return fmt.Errorf("invalid or oversized hosts file")
	}
	if h.path == path && h.size == info.Size() && h.stamp.Equal(info.ModTime()) {
		return nil
	}
	rd := &io.LimitedReader{R: f, N: (4 << 20) + 1}
	table, err := readHosts(rd)
	if err != nil {
		return err
	}
	if rd.N == 0 {
		return fmt.Errorf("oversized hosts file")
	}
	h.path, h.size, h.stamp = path, info.Size(), info.ModTime()
	h.snapshot.Store(table)
	return nil
}

func (r *Resolver) WatchHosts(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if r.getConfig().Advanced.Discovery.DHCPLeases {
				r.refreshLeases(true)
			}
			if r.getConfig().Advanced.Protection.SystemHosts {
				_ = r.hosts.refresh(systemHostsPath(), true)
			}
		}
	}
}

func (h *localHosts) decide(domain string, typ uint16) (filters.Decision, bool) {
	table := h.snapshot.Load()
	if table == nil {
		return filters.Decision{}, false
	}
	name := strings.ToLower(strings.TrimSuffix(domain, "."))
	hdr := dns.RR_Header{Name: ".", Rrtype: typ, Class: dns.ClassINET}
	d := filters.Decision{Action: filters.ActionRewrite, Source: "hosts", Rule: name}
	if typ == dns.TypePTR {
		for _, target := range table.reverse[dns.Fqdn(name)] {
			d.Records = append(d.Records, &dns.PTR{Hdr: hdr, Ptr: dns.Fqdn(target)})
		}
		return d, len(d.Records) > 0
	}
	for _, ip := range table.names[name] {
		if typ == dns.TypeA && ip.Is4() {
			d.Records = append(d.Records, &dns.A{Hdr: hdr, A: ip.AsSlice()})
		} else if typ == dns.TypeAAAA && ip.Is6() {
			d.Records = append(d.Records, &dns.AAAA{Hdr: hdr, AAAA: ip.AsSlice()})
		} else {
			continue
		}
		if d.Address == "" {
			d.Address = ip.String()
		}
	}
	return d, len(table.names[name]) > 0
}

func (r *Resolver) PolicyStatus() map[string]any {
	n := 0
	if current := r.hosts.snapshot.Load(); current != nil {
		n = len(current.names)
	}
	return map[string]any{"denied": r.ingress.denied.Load(), "limited": r.ingress.limited.Load(), "hosts_count": n, "hosts_error": r.hosts.failed.Load(), "paused": r.getConfig().Advanced.Protection.Paused(time.Now())}
}
