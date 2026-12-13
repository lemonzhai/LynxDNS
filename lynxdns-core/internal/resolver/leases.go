package resolver

import (
	"bufio"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

type leaseRecord struct {
	mac     string
	expires int64
}
type localLeases map[netip.Addr]leaseRecord

func scanLeases(src io.Reader) (localLeases, error) {
	entries := make(localLeases)
	scanner := bufio.NewScanner(src)
	for scanner.Scan() {
		columns := strings.Fields(scanner.Text())
		if len(columns) < 3 {
			continue
		}
		expiry, e := strconv.ParseInt(columns[0], 10, 64)
		mac, m := net.ParseMAC(columns[1])
		addr, a := netip.ParseAddr(columns[2])
		if e != nil || expiry < 0 || m != nil || len(mac) != 6 || a != nil || !addr.Is4() {
			continue
		}
		entries[addr] = leaseRecord{mac: mac.String(), expires: expiry}
	}
	return entries, scanner.Err()
}

func (r *Resolver) refreshLeases(enabled bool) {
	if !enabled {
		r.leases.Store(nil)
		return
	}
	file, err := os.Open("/tmp/dhcp.leases")
	if err != nil {
		r.leases.Store(nil)
		return
	}
	defer file.Close()
	reader := &io.LimitedReader{R: file, N: 4<<20 + 1}
	data, err := scanLeases(reader)
	if err != nil || reader.N == 0 {
		r.leases.Store(nil)
		return
	}
	r.leases.Store(&data)
}

func (r *Resolver) clientPolicy(cfg *config.FullConfig, peer, id, label string) config.EffectiveClientPolicy {
	var mac string
	if cfg.Advanced.Discovery.DHCPLeases {
		if leases := r.leases.Load(); leases != nil {
			addr, err := netip.ParseAddr(peer)
			if err != nil {
				if pair, e := netip.ParseAddrPort(peer); e == nil {
					addr = pair.Addr()
				}
			}
			lease := (*leases)[addr.Unmap()]
			if lease.expires == 0 || lease.expires > time.Now().Unix() {
				mac = lease.mac
			}
		}
	}
	return cfg.PolicyForClient(peer, id, label, mac)
}
