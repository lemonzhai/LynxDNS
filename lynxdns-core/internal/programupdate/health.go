package programupdate

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/miekg/dns"
)

func loopbackDestination(addr string) string {
	switch addr {
	case "0.0.0.0":
		return "127.0.0.1"
	case "::":
		return "::1"
	default:
		return addr
	}
}

// CheckHealth checks the running build, console readiness, and both DNS transports.
func CheckHealth(path, version, build string) bool {
	c, err := config.ReadValidated(path)
	if err != nil {
		return false
	}
	req, err := http.NewRequest("GET", "http://"+net.JoinHostPort(loopbackDestination(c.API.Addr), strconv.Itoa(c.API.Port))+"/api/v1/version", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+c.API.Secret)
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var out struct {
		Code int
		Data struct {
			Version string
			Build   string `json:"build_time"`
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&out) != nil || out.Code != 0 || (version != "" && out.Data.Version != version) || (build != "" && out.Data.Build != build) {
		return false
	}
	status, err := http.NewRequest("GET", "http://"+net.JoinHostPort(loopbackDestination(c.API.Addr), strconv.Itoa(c.API.Port))+"/api/v1/status", nil)
	if err != nil {
		return false
	}
	status.Header.Set("Authorization", "Bearer "+c.API.Secret)
	rs, err := client.Do(status)
	if err != nil {
		return false
	}
	defer rs.Body.Close()
	var sr struct {
		Code int
		Data struct {
			Ready bool `json:"web_ready"`
		}
	}
	if rs.StatusCode != 200 || json.NewDecoder(io.LimitReader(rs.Body, 65536)).Decode(&sr) != nil || sr.Code != 0 || !sr.Data.Ready {
		return false
	}
	if !c.Server.Enabled {
		return true
	}
	addr := net.JoinHostPort(loopbackDestination(c.Server.ListenAddr), strconv.Itoa(c.Server.ListenPort))
	// A non-QUERY opcode is rejected locally and does not depend on a WAN resolver.
	query := new(dns.Msg)
	query.SetQuestion("health.lynxdns.invalid.", dns.TypeA)
	query.Opcode = dns.OpcodeStatus
	for _, network := range []string{"udp", "tcp"} {
		r, _, e := (&dns.Client{Net: network, Timeout: time.Second}).Exchange(query, addr)
		if e != nil || r == nil || r.Id != query.Id || r.Rcode == dns.RcodeSuccess {
			return false
		}
	}
	return true
}
