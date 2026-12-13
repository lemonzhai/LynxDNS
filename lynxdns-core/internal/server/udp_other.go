//go:build !windows

package server

import "net"

// Keep the original UDP connection so the DNS server can preserve destination
// address control messages on a multi-address listener.
func dnsPacketConn(conn net.PacketConn) net.PacketConn { return conn }
