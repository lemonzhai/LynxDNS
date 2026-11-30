package server

import (
	"context"
	"fmt"
	"net"
	"sync"

	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/miekg/dns"

	"github.com/lynxdns/lynxdns-core/internal/client"
)

type Handler func(msg *dns.Msg, proto string, clientAddr net.Addr) *dns.Msg

type DNSServer struct {
	mu      sync.Mutex
	udp     *dns.Server
	tcp     *dns.Server
	addr    string
	port    int
	handler Handler
	running bool
	stopCh  chan struct{}
}

func New(addr string, port int, handler Handler) *DNSServer {
	return &DNSServer{
		addr:    addr,
		port:    port,
		handler: handler,
		stopCh:  make(chan struct{}),
	}
}

func (s *DNSServer) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		return nil
	}

	listenAddr := net.JoinHostPort(s.addr, dnsPort(s.port))

	dnsHandler := dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		proto := "udp"
		if _, ok := w.RemoteAddr().(*net.TCPAddr); ok {
			proto = "tcp"
		}

		resp := s.handler(r, proto, w.RemoteAddr())
		if resp != nil {
			if proto == "udp" {
				maxSize := uint16(dns.MinMsgSize)
				if opt := r.IsEdns0(); opt != nil && opt.UDPSize() >= dns.MinMsgSize {
					maxSize = opt.UDPSize()
				}
				if maxSize > client.MaxEDNSSize {
					maxSize = client.MaxEDNSSize
				}
				if uint16(resp.Len()) > maxSize {
					resp.Truncate(int(maxSize))
				}
			}
			w.WriteMsg(resp)
		}
	})

	udpConn, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return err
	}
	tcpConn, err := net.Listen("tcp", listenAddr)
	if err != nil {
		udpConn.Close()
		return err
	}
	s.stopCh = make(chan struct{})
	s.udp = &dns.Server{
		PacketConn: udpConn,
		Addr:       listenAddr,
		Net:        "udp",
		Handler:    dnsHandler,
		UDPSize:    int(client.MaxEDNSSize),
	}

	s.tcp = &dns.Server{
		Listener: tcpConn,
		Addr:     listenAddr,
		Net:      "tcp",
		Handler:  dnsHandler,
	}

	udp := s.udp
	tcp := s.tcp
	udpReady := make(chan struct{})
	tcpReady := make(chan struct{})
	udp.NotifyStartedFunc = func() { close(udpReady) }
	tcp.NotifyStartedFunc = func() { close(tcpReady) }
	go func() {
		if err := udp.ActivateAndServe(); err != nil {
			xlog.Error("DNS UDP server error: %v", err)
		}
	}()

	go func() {
		if err := tcp.ActivateAndServe(); err != nil {
			xlog.Error("DNS TCP server error: %v", err)
		}
	}()

	<-udpReady
	<-tcpReady
	s.running = true
	xlog.Info("DNS server started on %s (UDP/TCP)", listenAddr)
	return nil
}

func (s *DNSServer) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.running {
		return nil
	}

	if s.udp != nil {
		s.udp.Shutdown()
	}
	if s.tcp != nil {
		s.tcp.Shutdown()
	}

	s.running = false
	close(s.stopCh)
	xlog.Info("DNS server stopped")
	return nil
}

func (s *DNSServer) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *DNSServer) Addr() string {
	return net.JoinHostPort(s.addr, dnsPort(s.port))
}

func (s *DNSServer) WaitForShutdown(ctx context.Context) {
	s.mu.Lock()
	ch := s.stopCh
	s.mu.Unlock()
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

func dnsPort(port int) string {
	if port == 0 {
		return "5334"
	}
	return fmt.Sprintf("%d", port)
}

// Reconfigure must be called while stopped.
func (s *DNSServer) Configure(addr string, port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addr = addr
	s.port = port
}
