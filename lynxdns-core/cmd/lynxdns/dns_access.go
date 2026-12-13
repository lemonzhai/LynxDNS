package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
)

func dnsmasqTarget(cfg *config.FullConfig) (string, error) {
	if !cfg.Server.Enabled || cfg.Server.ListenPort == 53 {
		return "", fmt.Errorf("LynxDNS 必须启用 DNS 并使用 53 以外的端口")
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}
	for _, group := range [][]string{cfg.DNS.Domestic, cfg.DNS.Remote, cfg.DNS.Bootstrap} {
		for _, raw := range group {
			upstream := client.ParseUpstream(raw)
			if upstream.Protocol != client.ProtoUDP && upstream.Protocol != client.ProtoTCP {
				continue
			}
			host, port, err := net.SplitHostPort(upstream.Address)
			if err != nil {
				host, port = upstream.Address, "53"
			}
			if number, _ := strconv.Atoi(port); number != 53 {
				continue
			}
			ip := net.ParseIP(strings.SplitN(strings.Trim(host, "[]"), "%", 2)[0])
			local := strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") || ip.IsLoopback() || ip.IsUnspecified()
			for _, address := range addresses {
				if assigned, _, err := net.ParseCIDR(address.String()); err == nil && assigned.Equal(ip) {
					local = true
					break
				}
			}
			if local {
				return "", fmt.Errorf("LynxDNS 的上游指向路由器本机的 53 端口，会与 dnsmasq 形成循环")
			}
		}
	}
	addr := cfg.Server.ListenAddr
	switch addr {
	case "0.0.0.0":
		addr = "127.0.0.1"
	case "::":
		addr = "::1"
	}
	return addr + "#" + strconv.Itoa(cfg.Server.ListenPort), nil
}
