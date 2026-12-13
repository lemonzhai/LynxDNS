package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
)

type upstreamTestResult struct {
	Status    string   `json:"status"`
	LatencyMS *float64 `json:"latency_ms,omitempty"`
	Rcode     string   `json:"rcode,omitempty"`
}

func testUpstream(out http.ResponseWriter, r *http.Request) {
	var input struct {
		Address string `json:"address"`
	}
	r.Body = http.MaxBytesReader(out, r.Body, 8192)
	if !decodeFilterInput(r, &input) {
		writeError(out, http.StatusBadRequest, "无效的 DNS 上游地址")
		return
	}
	address := strings.TrimSpace(input.Address)
	if config.ValidateUpstream(address) != nil {
		writeError(out, http.StatusBadRequest, "无效的 DNS 上游地址")
		return
	}
	const timeout = 4 * time.Second
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	query := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	query.SetEdns0(client.DefaultEDNSSize, false)
	result := client.Probe(ctx, query, address, timeout)
	data := upstreamTestResult{Status: "failed"}
	switch {
	case errors.Is(result.Error, context.DeadlineExceeded) || os.IsTimeout(result.Error):
		data.Status = "timeout"
	case result.Error == nil && result.Msg != nil && result.Msg.Response && len(result.Msg.Question) == 1 &&
		strings.EqualFold(result.Msg.Question[0].Name, query.Question[0].Name) &&
		result.Msg.Question[0].Qtype == dns.TypeA && result.Msg.Question[0].Qclass == dns.ClassINET:
		elapsed := float64(result.Latency) / float64(time.Millisecond)
		data.LatencyMS = &elapsed
		data.Rcode = dns.RcodeToString[result.Msg.Rcode]
		if result.Msg.Rcode == dns.RcodeSuccess {
			data.Status = "ok"
		} else {
			data.Status = "dns_error"
		}
	}
	writeOK(out, data)
}
