// dns-audit-load generates repeatable loopback traffic for the DNS benchmark.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

type loadOptions struct {
	address    string
	mode       string
	workers    int
	queries    int
	rules      int
	targetRate int
}

type observation struct {
	latency time.Duration
	ok      bool
}

func main() {
	upstream := flag.Bool("upstream", false, "run the loopback DNS and control listeners")
	var options loadOptions
	flag.StringVar(&options.address, "address", "", "DNS loopback address and port")
	flag.StringVar(&options.mode, "mode", "cache", "cache, cold or block")
	flag.IntVar(&options.workers, "workers", 8, "parallel DNS clients")
	flag.IntVar(&options.queries, "queries", 10000, "total queries")
	flag.IntVar(&options.rules, "rules", 1, "numbered block rules")
	flag.IntVar(&options.targetRate, "rate", 0, "scheduled queries per second, or zero for closed loop")
	flag.Parse()
	if *upstream {
		log.Fatal(serveFixture())
	}
	result, err := measure(options)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}

func serveFixture() error {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer pc.Close()
	control, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer control.Close()
	var requests atomic.Uint64
	var silent atomic.Bool
	controlHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"requests": requests.Load(), "silent": silent.Load()})
		case http.MethodPost:
			var body struct{ Silent bool }
			if json.NewDecoder(io.LimitReader(r.Body, 128)).Decode(&body) != nil {
				http.Error(w, "invalid fixture state", http.StatusBadRequest)
				return
			}
			silent.Store(body.Silent)
			_ = json.NewEncoder(w).Encode(map[string]bool{"silent": silent.Load()})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	srv := &http.Server{Handler: controlHandler, ReadHeaderTimeout: time.Second}
	defer srv.Close()
	go srv.Serve(control)
	if err := json.NewEncoder(os.Stdout).Encode(map[string]int{
		"udp_port": pc.LocalAddr().(*net.UDPAddr).Port, "control_port": control.Addr().(*net.TCPAddr).Port,
	}); err != nil {
		return err
	}
	server := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		requests.Add(1)
		if silent.Load() || len(q.Question) != 1 {
			return
		}
		reply := new(dns.Msg).SetReply(q)
		reply.RecursionAvailable = true
		rr := &dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Class: dns.ClassINET, Rrtype: dns.TypeA, Ttl: 60}, A: net.IPv4(192, 0, 2, 42)}
		reply.Answer = []dns.RR{rr}
		_ = w.WriteMsg(reply)
	})}
	return server.ActivateAndServe()
}

func measure(opts loadOptions) (map[string]any, error) {
	address, err := netip.ParseAddrPort(opts.address)
	if err != nil || !address.Addr().IsLoopback() || address.Port() == 0 || opts.workers < 1 ||
		opts.queries < opts.workers || opts.rules < 1 || opts.targetRate < 0 || !slices.Contains([]string{"cache", "cold", "block"}, opts.mode) {
		return nil, errors.New("invalid loopback load options")
	}
	conns := make([]*net.UDPConn, 0, opts.workers)
	for range opts.workers {
		conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(address))
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		conns = append(conns, conn)
	}
	rows := make([]observation, opts.queries)
	start := benchmarkNow()
	if opts.targetRate > 0 {
		start += 50 * time.Millisecond
	}
	var workers sync.WaitGroup
	for offset, conn := range conns {
		workers.Go(func() {
			var packet, answer [dns.MaxMsgSize]byte
			for i := offset; i < opts.queries; i += opts.workers {
				when := benchmarkNow()
				if opts.targetRate > 0 {
					when = start + time.Duration(i)*time.Second/time.Duration(opts.targetRate)
					if delay := when - benchmarkNow(); delay > 0 {
						time.Sleep(delay)
					}
				}
				ok := exchange(conn, opts, i, packet[:], answer[:])
				rows[i] = observation{ok: ok, latency: benchmarkNow() - when}
			}
		})
	}
	workers.Wait()
	elapsed := benchmarkNow() - start
	var samples []time.Duration
	for _, row := range rows {
		if row.ok {
			samples = append(samples, row.latency)
		}
	}
	slices.Sort(samples)
	result := map[string]any{"qps": float64(len(samples)) / elapsed.Seconds(), "errors": opts.queries - len(samples), "clock": benchmarkClock}
	for _, pct := range []int{50, 95, 99} {
		name := "p" + strconv.Itoa(pct) + "_ms"
		if len(samples) > 0 {
			result[name] = float64(samples[(len(samples)*pct+99)/100-1]) / float64(time.Millisecond)
		} else {
			result[name] = nil
		}
	}
	return result, nil
}

func exchange(conn *net.UDPConn, opts loadOptions, index int, packet, answer []byte) bool {
	name := "hot.bench.test."
	switch opts.mode {
	case "block":
		name = "blocked-" + strconv.Itoa(index%opts.rules) + ".fixture.test."
	case "cold":
		name = "cold-" + strconv.Itoa(index) + ".bench.test."
	}
	query := new(dns.Msg).SetQuestion(name, dns.TypeA)
	query.Id = uint16(index)
	wire, err := query.PackBuffer(packet)
	if err != nil || conn.SetDeadline(time.Now().Add(2*time.Second)) != nil {
		return false
	}
	if _, err := conn.Write(wire); err != nil {
		return false
	}
	for {
		n, err := conn.Read(answer)
		if err != nil {
			return false
		}
		var reply dns.Msg
		if reply.Unpack(answer[:n]) != nil {
			return false
		}
		if reply.Id != query.Id {
			continue
		}
		if !reply.Response || reply.Truncated || len(reply.Question) != 1 || reply.Question[0] != query.Question[0] {
			return false
		}
		if opts.mode == "block" {
			return reply.Rcode == dns.RcodeNameError || reply.Rcode == dns.RcodeSuccess && len(reply.Answer) == 0
		}
		return reply.Rcode == dns.RcodeSuccess && len(reply.Answer) > 0
	}
}
