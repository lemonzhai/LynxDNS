package server

import (
	"context"
	"fmt"
	"net"
	"sync"

	"github.com/lynxdns/lynxdns-core/internal/config"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/miekg/dns"

	"github.com/lynxdns/lynxdns-core/internal/client"
)

type Handler func(msg *dns.Msg, proto string, clientAddr net.Addr) *dns.Msg
type ContextHandler func(context.Context, *dns.Msg, string, net.Addr) *dns.Msg

var udpReplyBuffers = sync.Pool{New: func() any { return new([dns.MinMsgSize + 1]byte) }}

type DNSServer struct {
	mu              sync.Mutex
	udp             *dns.Server
	tcp             *dns.Server
	addr            string
	port            int
	handler         ContextHandler
	running         bool
	stopCh          chan struct{}
	cancel          context.CancelFunc
	encryptedConfig config.EncryptedDNSConfig
	encrypted       *encryptedListeners
}

func New(addr string, port int, handler Handler) *DNSServer {
	return NewContext(addr, port, func(_ context.Context, msg *dns.Msg, proto string, peer net.Addr) *dns.Msg {
		return handler(msg, proto, peer)
	})
}

func NewContext(addr string, port int, handler ContextHandler) *DNSServer {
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
	ctx, cancel := context.WithCancel(context.Background())

	dnsHandler := dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		peer := w.RemoteAddr()
		proto := "udp"
		if _, ok := peer.(*net.TCPAddr); ok {
			proto = "tcp"
		}

		resp := s.handler(ctx, r, proto, peer)
		if resp != nil {
			if proto == "udp" {
				writeUDPReply(w, r, resp)
				return
			}
			w.WriteMsg(resp)
		}
	})

	udpConn, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		cancel()
		return err
	}
	tcpConn, err := net.Listen("tcp", listenAddr)
	if err != nil {
		cancel()
		udpConn.Close()
		return err
	}
	encrypted, err := prepareEncrypted(ctx, s.encryptedConfig, s.handler)
	if err != nil {
		cancel()
		_ = udpConn.Close()
		_ = tcpConn.Close()
		return err
	}
	s.cancel, s.encrypted = cancel, encrypted
	s.stopCh = make(chan struct{})
	s.udp = &dns.Server{
		PacketConn: dnsPacketConn(udpConn),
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
	if encrypted != nil {
		encrypted.start()
	}
	s.running = true
	xlog.Info("DNS server started on %s (UDP/TCP)", listenAddr)
	return nil
}

func writeUDPReply(w dns.ResponseWriter, request, reply *dns.Msg) {
	size := uint16(dns.MinMsgSize)
	if opt := request.IsEdns0(); opt != nil {
		size = max(size, min(opt.UDPSize(), client.MaxEDNSSize))
	}
	if request.IsTsig() != nil || reply.IsTsig() != nil {
		if reply.Len() > int(size) {
			reply.Truncate(int(size))
		}
		_ = w.WriteMsg(reply)
		return
	}
	buf := udpReplyBuffers.Get().(*[dns.MinMsgSize + 1]byte)
	defer udpReplyBuffers.Put(buf)
	wire, err := reply.PackBuffer(buf[:])
	if err != nil {
		return
	}
	if len(wire) > int(size) {
		reply.Truncate(int(size))
		wire, err = reply.PackBuffer(buf[:])
		if err != nil {
			return
		}
	}
	_, _ = w.Write(wire)
}

func (s *DNSServer) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.running {
		return nil
	}
	s.cancel()
	if s.encrypted != nil {
		s.encrypted.stop()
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

// ConfigureEncrypted applies to the next start.
func (s *DNSServer) ConfigureEncrypted(c config.EncryptedDNSConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.encryptedConfig = c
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
