package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os/exec"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
)

// netifd owns the logical interface (which may be named lan, DNS, or something
// else). Never infer a trusted interface from the default route or bind to all IPs.
func managementIP(ctx context.Context, name string) string {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "ubus", "call", "network.interface."+name, "status").Output()
	if err != nil {
		return ""
	}
	return managementIPv4(data)
}

func managementIPv4(data []byte) string {
	var status struct {
		Up   bool `json:"up"`
		IPv4 []struct {
			Address string `json:"address"`
		} `json:"ipv4-address"`
	}
	if json.Unmarshal(data, &status) != nil || !status.Up {
		return ""
	}
	for _, address := range status.IPv4 {
		ip, err := netip.ParseAddr(address.Address)
		if err == nil && ip.Is4() && ip.IsPrivate() {
			return ip.String()
		}
	}
	return ""
}

// StartManaged keeps only the Web listener in sync with the selected OpenWrt
// interface. The private LuCI bridge, DNS, internal API and sessions stay up.
func (w *WebServer) StartManaged(c config.WebConfig) error {
	return w.startManaged(c, managementIP, 2*time.Second)
}

func (w *WebServer) startManaged(c config.WebConfig, lookup func(context.Context, string) string, interval time.Duration) error {
	ctx, cancel := context.WithCancel(context.Background())
	w.lifecycle.Lock()
	if w.listener != nil || w.managedCancel != nil {
		w.lifecycle.Unlock()
		cancel()
		return errors.New("console already listening")
	}
	w.managedCancel = cancel
	w.lifecycle.Unlock()

	syncListener := func() error {
		next := c
		if ip := lookup(ctx, c.Interface); ip != "" {
			next.Addr = ip
		}
		w.lifecycle.Lock()
		defer w.lifecycle.Unlock()
		if ctx.Err() != nil || (w.listener != nil && w.listenIP == next.Addr) {
			return nil
		}
		if old := w.listener; old != nil {
			w.listener = nil
			w.listenIP = ""
			w.running.Store(false)
			_ = old.Close()
		}
		return w.startLocked(next)
	}
	initialErr := syncListener()
	go func() {
		last := ""
		if initialErr != nil {
			last = initialErr.Error()
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := syncListener(); err != nil {
					if msg := err.Error(); msg != last {
						xlog.Warn("management interface %s: %s", c.Interface, msg)
						last = msg
					}
				} else {
					last = ""
				}
			}
		}
	}()
	return initialErr
}
