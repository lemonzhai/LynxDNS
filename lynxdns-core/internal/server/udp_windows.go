//go:build windows

package server

import (
	"net"
	"net/netip"
)

// The Windows miekg/dns session path uses no socket control messages.
// Keep peer addresses in value form through receive and send.
func dnsPacketConn(conn net.PacketConn) net.PacketConn {
	if udp, ok := conn.(*net.UDPConn); ok {
		return addrPortPacketConn{udp}
	}
	return conn
}

type addrPortPacketConn struct{ *net.UDPConn }

type udpEndpoint struct{ netip.AddrPort }

func (udpEndpoint) Network() string { return "udp" }

func (c addrPortPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := c.ReadFromUDPAddrPort(b)
	if err != nil {
		return n, nil, err
	}
	return n, udpEndpoint{addr}, nil
}

func (c addrPortPacketConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	if peer, ok := addr.(udpEndpoint); ok {
		return c.WriteToUDPAddrPort(b, peer.AddrPort)
	}
	return c.UDPConn.WriteTo(b, addr)
}
