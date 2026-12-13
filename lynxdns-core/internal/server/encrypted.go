package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

const dnsMediaType = "application/dns-message"

type encryptedListeners struct {
	ctx       context.Context
	cancel    context.CancelFunc
	handler   ContextHandler
	options   config.EncryptedDNSConfig
	cert      atomic.Pointer[tls.Certificate]
	sockets   []io.Closer
	tasks     sync.WaitGroup
	requests  chan struct{}
	quicPeers chan struct{}
	proxies   []netip.Prefix
	dot       *dns.Server
	doh       *http.Server
	dohSocket net.Listener
	h3        *http3.Server
	h3Socket  net.PacketConn
	doq       *quic.Listener
}

func prepareEncrypted(parent context.Context, cfg config.EncryptedDNSConfig, handle ContextHandler) (_ *encryptedListeners, err error) {
	if cfg.DoT == "" && cfg.DoH == "" && cfg.DoQ == "" && cfg.DoH3 == "" {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(parent)
	e := &encryptedListeners{
		ctx: ctx, cancel: cancel, handler: handle, options: cfg,
		requests: make(chan struct{}, 128), quicPeers: make(chan struct{}, 64),
	}
	defer func() {
		if err != nil {
			e.stop()
		}
	}()
	if err := e.reloadCertificate(); err != nil {
		return nil, fmt.Errorf("encrypted DNS certificate: %w", err)
	}
	cert := &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return e.cert.Load(), nil },
	}
	if e.proxies, err = cfg.TrustedProxyPrefixes(); err != nil {
		return nil, err
	}
	if cfg.ClientCAFile != "" {
		data, err := os.ReadFile(cfg.ClientCAFile)
		if err != nil {
			return nil, fmt.Errorf("encrypted DNS client CA: %w", err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("encrypted DNS client CA does not contain a certificate")
		}
		cert.ClientCAs, cert.ClientAuth = roots, tls.VerifyClientCertIfGiven
	}
	if cfg.DoT != "" {
		ln, err := net.Listen("tcp", cfg.DoT)
		if err != nil {
			return nil, fmt.Errorf("DoT listener: %w", err)
		}
		e.sockets = append(e.sockets, ln)
		e.dot = &dns.Server{
			Listener: tls.NewListener(ln, cert.Clone()), Net: "tcp",
			ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
			Handler: dns.HandlerFunc(func(w dns.ResponseWriter, msg *dns.Msg) {
				if !e.acquire() {
					_ = w.WriteMsg(new(dns.Msg).SetRcode(msg, dns.RcodeServerFailure))
					return
				}
				defer e.release()
				clientCtx := ctx
				if cfg.ClientCAFile != "" || cfg.ClientIDHost != "" {
					if conn, ok := w.(dns.ConnectionStater); ok {
						clientCtx = e.identity(ctx, conn.ConnectionState(), "")
					}
				}
				if reply := handle(clientCtx, msg, "dot", w.RemoteAddr()); reply != nil {
					_ = w.WriteMsg(reply)
				}
			}),
		}
	}
	if cfg.DoH != "" {
		ln, err := net.Listen("tcp", cfg.DoH)
		if err != nil {
			return nil, fmt.Errorf("DoH listener: %w", err)
		}
		e.sockets = append(e.sockets, ln)
		e.dohSocket = ln
		e.doh = &http.Server{
			Handler: http.HandlerFunc(e.serveHTTPS), TLSConfig: cert.Clone(),
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second,
			WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 96 << 10,
			BaseContext: func(net.Listener) context.Context { return ctx },
		}
	}
	if cfg.DoH3 != "" {
		sock, err := net.ListenPacket("udp", cfg.DoH3)
		if err != nil {
			return nil, fmt.Errorf("HTTP/3 listener: %w", err)
		}
		e.sockets = append(e.sockets, sock)
		e.h3Socket = sock
		e.h3 = &http3.Server{
			TLSConfig: http3.ConfigureTLSConfig(cert.Clone()), Handler: http.HandlerFunc(e.serveHTTPS),
			MaxHeaderBytes: 96 << 10, IdleTimeout: time.Minute,
		}
	}
	if cfg.DoQ != "" {
		sock, err := net.ListenPacket("udp", cfg.DoQ)
		if err != nil {
			return nil, fmt.Errorf("DoQ socket: %w", err)
		}
		e.sockets = append(e.sockets, sock)
		tlsQUIC := cert.Clone()
		tlsQUIC.MinVersion, tlsQUIC.NextProtos = tls.VersionTLS13, []string{"doq"}
		e.doq, err = quic.Listen(sock, tlsQUIC, &quic.Config{
			MaxIdleTimeout: 30 * time.Second, MaxIncomingStreams: 16, MaxIncomingUniStreams: -1,
		})
		if err != nil {
			return nil, fmt.Errorf("DoQ listener: %w", err)
		}
	}
	return e, nil
}

func (e *encryptedListeners) reloadCertificate() error {
	pair, err := tls.LoadX509KeyPair(e.options.CertFile, e.options.KeyFile)
	if err != nil {
		return err
	}
	leaf := pair.Leaf
	if leaf == nil {
		leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return err
		}
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return fmt.Errorf("certificate is outside its validity period")
	}
	e.cert.Store(&pair)
	return nil
}

func (e *encryptedListeners) start() {
	serve := func(name string, run func() error) {
		e.tasks.Go(func() {
			if err := run(); err != nil && e.ctx.Err() == nil {
				xlog.Error("%s listener: %v", name, err)
			}
		})
	}
	if e.dot != nil {
		ready := make(chan struct{})
		e.dot.NotifyStartedFunc = func() { close(ready) }
		serve("DoT", e.dot.ActivateAndServe)
		<-ready
	}
	if e.doh != nil {
		serve("DoH", func() error { return e.doh.ServeTLS(e.dohSocket, "", "") })
	}
	if e.h3 != nil {
		serve("DoH HTTP/3", func() error { return e.h3.Serve(e.h3Socket) })
	}
	if e.doq != nil {
		serve("DoQ", e.serveQUIC)
	}
	e.tasks.Go(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := e.reloadCertificate(); err != nil {
					xlog.Warn("keeping existing encrypted DNS certificate: %v", err)
				}
			case <-e.ctx.Done():
				return
			}
		}
	})
}

func (e *encryptedListeners) stop() {
	e.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if e.doq != nil {
		_ = e.doq.Close()
	}
	if e.h3 != nil {
		_ = e.h3.Close()
	}
	if e.doh != nil {
		if e.doh.Shutdown(ctx) != nil {
			_ = e.doh.Close()
		}
	}
	if e.dot != nil {
		_ = e.dot.ShutdownContext(ctx)
	}
	for _, socket := range e.sockets {
		_ = socket.Close()
	}
	e.tasks.Wait()
}

func (e *encryptedListeners) acquire() bool {
	select {
	case e.requests <- struct{}{}:
		return true
	default:
		return false
	}
}

func (e *encryptedListeners) release() { <-e.requests }

func (e *encryptedListeners) serveHTTPS(w http.ResponseWriter, r *http.Request) {
	label, labeled := strings.CutPrefix(r.URL.Path, "/dns-query/")
	if !labeled {
		label = ""
	}
	if r.URL.Path != "/dns-query" && (!labeled || e.options.ClientIDHost == "" || !config.ValidDNSLabel(label) || r.URL.EscapedPath() != r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	if !e.acquire() {
		http.Error(w, "DNS resolver is busy", http.StatusTooManyRequests)
		return
	}
	defer e.release()
	var data []byte
	var err error
	switch r.Method {
	case http.MethodGet:
		raw := r.URL.Query().Get("dns")
		if len(raw) > base64.RawURLEncoding.EncodedLen(dns.MaxMsgSize) {
			http.Error(w, "DNS message is too large", http.StatusRequestURITooLong)
			return
		}
		data, err = base64.RawURLEncoding.DecodeString(raw)
	case http.MethodPost:
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != dnsMediaType {
			http.Error(w, "expected "+dnsMediaType, http.StatusUnsupportedMediaType)
			return
		}
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, dns.MaxMsgSize))
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var msg dns.Msg
	if err != nil || msg.Unpack(data) != nil || msg.Response {
		http.Error(w, "invalid DNS query", http.StatusBadRequest)
		return
	}
	proto := "doh"
	if r.ProtoMajor == 3 {
		proto = "doh3"
	}
	peer := e.forwardedPeer(r)
	reply := e.handler(e.identity(r.Context(), r.TLS, label), &msg, proto, peer)
	if reply == nil {
		http.Error(w, "DNS response unavailable", http.StatusBadGateway)
		return
	}
	data, err = reply.Pack()
	if err != nil {
		http.Error(w, "DNS response unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", dnsMediaType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

type httpPeer string

func (p httpPeer) Network() string { return "http" }
func (p httpPeer) String() string  { return string(p) }

func (e *encryptedListeners) identity(ctx context.Context, state *tls.ConnectionState, label string) context.Context {
	ctx = certificateIdentity(ctx, state)
	if config.VerifiedClientID(ctx) != "" || e.options.ClientIDHost == "" {
		return ctx
	}
	if state != nil && label == "" {
		name := strings.ToLower(strings.TrimSuffix(state.ServerName, "."))
		if prefix, ok := strings.CutSuffix(name, "."+e.options.ClientIDHost); ok {
			label = prefix
		}
	}
	return config.WithDNSLabel(ctx, label)
}

func certificateIdentity(ctx context.Context, state *tls.ConnectionState) context.Context {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return ctx
	}
	return config.WithVerifiedClientID(ctx, state.PeerCertificates[0].Subject.CommonName)
}

func (e *encryptedListeners) forwardedPeer(request *http.Request) net.Addr {
	peer := httpPeer(request.RemoteAddr)
	if len(e.proxies) == 0 {
		return peer
	}
	remote, err := netip.ParseAddrPort(request.RemoteAddr)
	trusted := func(addr netip.Addr) bool {
		return slices.ContainsFunc(e.proxies, func(prefix netip.Prefix) bool { return prefix.Contains(addr.Unmap()) })
	}
	if err != nil || !trusted(remote.Addr()) {
		return peer
	}
	chain := strings.Join(request.Header.Values("X-Forwarded-For"), ",")
	for range 16 {
		offset := strings.LastIndexByte(chain, ',')
		addr, err := netip.ParseAddr(strings.TrimSpace(chain[offset+1:]))
		if err != nil || addr.Zone() != "" {
			return peer
		}
		if offset < 0 || !trusted(addr) {
			return httpPeer(addr.Unmap().String())
		}
		chain = chain[:offset]
	}
	return peer
}

func (e *encryptedListeners) serveQUIC() error {
	for {
		conn, err := e.doq.Accept(e.ctx)
		if err != nil {
			return err
		}
		select {
		case e.quicPeers <- struct{}{}:
			e.tasks.Go(func() {
				defer func() { <-e.quicPeers }()
				e.serveQUICConnection(conn)
			})
		default:
			_ = conn.CloseWithError(4, "DNS resolver is busy")
		}
	}
}

func (e *encryptedListeners) serveQUICConnection(conn *quic.Conn) {
	defer conn.CloseWithError(0, "")
	tlsState := conn.ConnectionState().TLS
	identity := e.identity(e.ctx, &tlsState, "")
	clientID, label := config.VerifiedClientID(identity), config.DNSLabel(identity)
	for {
		stream, err := conn.AcceptStream(e.ctx)
		if err != nil {
			return
		}
		if !e.acquire() {
			stream.CancelRead(4)
			stream.CancelWrite(4)
			continue
		}
		e.tasks.Go(func() {
			defer e.release()
			e.serveQUICStream(stream, conn.RemoteAddr(), clientID, label)
		})
	}
}

func (e *encryptedListeners) serveQUICStream(stream *quic.Stream, peer net.Addr, clientID, label string) {
	_ = stream.SetDeadline(time.Now().Add(12 * time.Second))
	var length [2]byte
	if _, err := io.ReadFull(stream, length[:]); err != nil {
		stream.CancelWrite(2)
		return
	}
	data := make([]byte, binary.BigEndian.Uint16(length[:]))
	var msg dns.Msg
	if _, err := io.ReadFull(stream, data); err != nil || msg.Unpack(data) != nil || msg.Response || msg.Id != 0 {
		stream.CancelRead(2)
		stream.CancelWrite(2)
		return
	}
	if _, err := io.ReadFull(stream, length[:1]); !errors.Is(err, io.EOF) {
		stream.CancelRead(2)
		stream.CancelWrite(2)
		return
	}
	if msg.IsTsig() == nil {
		msg.Id = dns.Id()
	}
	ctx := config.WithVerifiedClientID(stream.Context(), clientID)
	ctx = config.WithDNSLabel(ctx, label)
	reply := e.handler(ctx, &msg, "doq", peer)
	if reply == nil {
		stream.CancelWrite(1)
		return
	}
	reply.Id = 0
	data, err := reply.Pack()
	if err != nil || len(data) > dns.MaxMsgSize {
		stream.CancelWrite(1)
		return
	}
	binary.BigEndian.PutUint16(length[:], uint16(len(data)))
	if _, err := stream.Write(length[:]); err == nil {
		_, _ = stream.Write(data)
	}
	_ = stream.Close()
}
