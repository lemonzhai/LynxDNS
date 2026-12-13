package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	randv2 "math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

func encryptedTestCertificate(t testing.TB) (string, string, *x509.CertPool) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		DNSNames:    []string{"dns.example", "*.dns.example"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	crtPath, keyPath := filepath.Join(t.TempDir(), "tls.crt"), filepath.Join(t.TempDir(), "tls.key")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
	if err := os.WriteFile(crtPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cert)
	return crtPath, keyPath, pool
}

func TestEncryptedDNSListeners(t *testing.T) {
	cert, key, roots := encryptedTestCertificate(t)
	s := NewContext("127.0.0.1", 0, func(_ context.Context, query *dns.Msg, proto string, _ net.Addr) *dns.Msg {
		answer := new(dns.Msg).SetReply(query)
		rr, _ := dns.NewRR(query.Question[0].Name + " 60 IN TXT " + proto)
		answer.Answer = []dns.RR{rr}
		return answer
	})
	s.ConfigureEncrypted(config.EncryptedDNSConfig{
		DoT: "127.0.0.1:0", DoH: "127.0.0.1:0", DoQ: "127.0.0.1:0", DoH3: "127.0.0.1:0",
		CertFile: cert, KeyFile: key,
	})
	var err error
	for range 32 {
		s.Configure("127.0.0.1", 18000+randv2.IntN(31000))
		if err = s.Start(); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	e := s.encrypted
	initial := e.cert.Load()
	if err := os.WriteFile(key, []byte("invalid key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.reloadCertificate(); err == nil || e.cert.Load() != initial {
		t.Fatal("invalid key rotation replaced the active certificate")
	}

	query := new(dns.Msg).SetQuestion("encrypted.example.", dns.TypeTXT)
	check := func(t *testing.T, reply *dns.Msg, proto string, id uint16) {
		t.Helper()
		if reply.Id != id || reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 1 ||
			reply.Answer[0].(*dns.TXT).Txt[0] != proto {
			t.Fatalf("unexpected %s reply: %s", proto, reply)
		}
	}
	t.Run("DOT", func(t *testing.T) {
		client := &dns.Client{Net: "tcp-tls", TLSConfig: &tls.Config{RootCAs: roots}, Timeout: 2 * time.Second}
		reply, _, err := client.Exchange(query, e.dot.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		check(t, reply, "dot", query.Id)
	})
	t.Run("DOH", func(t *testing.T) {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
		endpoint := "https://" + e.dohSocket.Addr().String() + "/dns-query"
		data, _ := query.Pack()
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			var response *http.Response
			var err error
			if method == http.MethodGet {
				response, err = client.Get(endpoint + "?dns=" + base64.RawURLEncoding.EncodeToString(data))
			} else {
				response, err = client.Post(endpoint, dnsMediaType, bytes.NewReader(data))
			}
			if err != nil {
				t.Fatal(err)
			}
			reply := readEncryptedHTTPReply(t, response, 2)
			check(t, reply, "doh", query.Id)
		}
	})
	t.Run("HTTP3", func(t *testing.T) {
		tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
		defer tr.Close()
		client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
		data, _ := query.Pack()
		response, err := client.Post("https://"+e.h3Socket.LocalAddr().String()+"/dns-query", dnsMediaType, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		check(t, readEncryptedHTTPReply(t, response, 3), "doh3", query.Id)
	})
	t.Run("DOQ", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := quic.DialAddr(ctx, e.doq.Addr().String(), &tls.Config{RootCAs: roots, NextProtos: []string{"doq"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseWithError(0, "")
		req := query.Copy()
		req.Id = 0
		reply, err := exchangeTestDoQ(ctx, conn, req)
		if err != nil {
			t.Fatal(err)
		}
		check(t, reply, "doq", 0)
	})
}

func exchangeTestDoQ(ctx context.Context, conn *quic.Conn, req *dns.Msg) (*dns.Msg, error) {
	data, err := req.Pack()
	if err != nil {
		return nil, err
	}
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	_ = stream.SetDeadline(deadline)
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(data)))
	if _, err := stream.Write(append(frame, data...)); err != nil {
		return nil, err
	}
	if err := stream.Close(); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(stream, frame); err != nil {
		return nil, err
	}
	data = make([]byte, binary.BigEndian.Uint16(frame))
	if _, err := io.ReadFull(stream, data); err != nil {
		return nil, err
	}
	var reply dns.Msg
	return &reply, reply.Unpack(data)
}

func readEncryptedHTTPReply(t testing.TB, response *http.Response, version int) *dns.Msg {
	t.Helper()
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, dns.MaxMsgSize+1))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || response.ProtoMajor != version || response.Header.Get("Content-Type") != dnsMediaType {
		t.Fatalf("unexpected HTTP reply: %s %s %q", response.Proto, response.Status, data)
	}
	var reply dns.Msg
	if err := reply.Unpack(data); err != nil {
		t.Fatal(err)
	}
	return &reply
}

func BenchmarkEncryptedDNSListeners(b *testing.B) {
	cert, key, roots := encryptedTestCertificate(b)
	query := new(dns.Msg).SetQuestion("benchmark.example.", dns.TypeA)
	query.Id = 0
	rr, _ := dns.NewRR("benchmark.example. 60 IN A 192.0.2.10")
	e, err := prepareEncrypted(context.Background(), config.EncryptedDNSConfig{
		DoT: "127.0.0.1:0", DoH: "127.0.0.1:0", DoQ: "127.0.0.1:0", DoH3: "127.0.0.1:0",
		CertFile: cert, KeyFile: key,
	}, func(_ context.Context, request *dns.Msg, _ string, _ net.Addr) *dns.Msg {
		answer := new(dns.Msg).SetReply(request)
		answer.Answer = []dns.RR{rr}
		return answer
	})
	if err != nil {
		b.Fatal(err)
	}
	// Measure steady-state DoT without the library's default connection recycle.
	e.dot.MaxTCPQueries = -1
	e.start()
	defer e.stop()
	b.Run("DoT", func(b *testing.B) {
		client := &dns.Client{Net: "tcp-tls", TLSConfig: &tls.Config{RootCAs: roots}, Timeout: 3 * time.Second}
		conn, err := client.Dial(e.dot.Listener.Addr().String())
		if err != nil {
			b.Fatal(err)
		}
		defer conn.Close()
		benchmarkEncryptedQueries(b, func() (*dns.Msg, error) {
			reply, _, err := client.ExchangeWithConn(query, conn)
			return reply, err
		})
	})
	b.Run("DoQ", func(b *testing.B) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := quic.DialAddr(ctx, e.doq.Addr().String(), &tls.Config{RootCAs: roots, NextProtos: []string{"doq"}}, nil)
		if err != nil {
			b.Fatal(err)
		}
		defer conn.CloseWithError(0, "")
		benchmarkEncryptedQueries(b, func() (*dns.Msg, error) {
			return exchangeTestDoQ(ctx, conn, query)
		})
	})
	b.Run("DoH-HTTP2", func(b *testing.B) {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		benchmarkHTTPQueries(b, tr, e.dohSocket.Addr().String(), 2, query)
	})
	b.Run("DoH-HTTP3", func(b *testing.B) {
		tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
		defer tr.Close()
		benchmarkHTTPQueries(b, tr, e.h3Socket.LocalAddr().String(), 3, query)
	})
}

func benchmarkHTTPQueries(b *testing.B, transport http.RoundTripper, address string, version int, query *dns.Msg) {
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	endpoint := "https://" + address + "/dns-query"
	benchmarkEncryptedQueries(b, func() (*dns.Msg, error) {
		data, err := query.Pack()
		if err != nil {
			return nil, err
		}
		res, err := client.Post(endpoint, dnsMediaType, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return readEncryptedHTTPReply(b, res, version), nil
	})
}

func benchmarkEncryptedQueries(b *testing.B, exchange func() (*dns.Msg, error)) {
	check := func() {
		reply, err := exchange()
		if err != nil || reply.Rcode != dns.RcodeSuccess || len(reply.Answer) != 1 {
			b.Fatalf("invalid encrypted DNS reply: %v, %v", reply, err)
		}
	}
	check() // Establish the connection before measuring request latency.
	var samples []time.Duration
	for b.Loop() {
		start := time.Now()
		check()
		samples = append(samples, time.Since(start))
	}
	slices.Sort(samples)
	b.ReportMetric(float64(len(samples))/b.Elapsed().Seconds(), "queries/s")
	b.ReportMetric(float64(samples[(99*len(samples)+99)/100-1])/float64(time.Microsecond), "p99-us")
}
