package resolver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/miekg/dns"
)

type LookupResult struct {
	QueryLog
	Rcode      string         `json:"rcode"`
	Match      *LookupMatch   `json:"match,omitempty"`
	Answers    []LookupRecord `json:"answers"`
	Authority  []LookupRecord `json:"authority"`
	Additional []LookupRecord `json:"additional"`
	Trace      *LookupTrace   `json:"trace,omitempty"`
}

type LookupTrace struct {
	Client         LookupClient               `json:"client"`
	Routing        *LookupMatch               `json:"routing,omitempty"`
	Filter         *LookupMatch               `json:"filter,omitempty"`
	FilterAction   string                     `json:"filter_action,omitempty"`
	UpstreamGroup  string                     `json:"upstream_group,omitempty"`
	UpstreamReason string                     `json:"upstream_reason,omitempty"`
	UpstreamName   string                     `json:"upstream_name,omitempty"`
	Attempts       []client.DiagnosticAttempt `json:"attempts,omitempty"`
	ResponseFilter *LookupMatch               `json:"response_filter,omitempty"`
	DurationMS     float64                    `json:"duration_ms"`
	Error          string                     `json:"error,omitempty"`
}

type LookupClient struct {
	Label        string   `json:"dns_label,omitempty"`
	SafeBrowsing bool     `json:"safe_browsing"`
	Parental     bool     `json:"parental"`
	Services     bool     `json:"service_filtering"`
	ClientID     string   `json:"client_id,omitempty"`
	IP           string   `json:"ip,omitempty"`
	Name         string   `json:"name,omitempty"`
	Group        string   `json:"group,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Filtering    bool     `json:"filtering"`
	Family       bool     `json:"family"`
	Upstream     string   `json:"upstream,omitempty"`
}

func (trace *LookupTrace) setClient(p config.EffectiveClientPolicy) {
	trace.Client = LookupClient{
		SafeBrowsing: p.SafeBrowsing, Parental: p.Parental, Services: p.HasServices(), Name: p.Client.Name, Group: p.Group, Tags: slices.Clone(p.Client.Tags),
		Filtering: p.Filtering, Family: p.Family, Upstream: p.Upstream,
	}
	if p.Client.IP.IsValid() {
		trace.Client.IP = p.Client.IP.String()
	}
}

func (trace *LookupTrace) chooseUpstream(group, reason string) {
	if trace != nil {
		trace.UpstreamGroup, trace.UpstreamReason = group, reason
	}
}

type LookupMatch struct {
	Source      string `json:"source"`
	SourceName  string `json:"source_name,omitempty"`
	Rule        string `json:"rule,omitempty"`
	Line        int    `json:"line,omitempty"`
	RecordType  string `json:"record_type,omitempty"`
	RecordValue string `json:"record_value,omitempty"`
}

type LookupRecord struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"`
	TTL  uint32 `json:"ttl"`
}

func filterLookupMatch(decision filters.Decision) LookupMatch {
	return LookupMatch{Source: decision.Source, SourceName: decision.SourceName, Rule: decision.Rule, Line: decision.Line}
}

func (result *LookupResult) withReply(reply *dns.Msg) *LookupResult {
	result.Rcode = dns.RcodeToString[reply.Rcode]
	if result.Rcode == "" {
		result.Rcode = fmt.Sprintf("RCODE %d", reply.Rcode)
	}
	result.ResultIPs = extractIPsFromMsg(reply)
	result.TTL = firstAnswerTTL(reply)
	result.Answers = lookupRecords(reply.Answer)
	result.Authority = lookupRecords(reply.Ns)
	result.Additional = lookupRecords(reply.Extra)
	return result
}

func lookupRecords(records []dns.RR) []LookupRecord {
	result := make([]LookupRecord, 0, len(records))
	for _, record := range records {
		if record == nil || record.Header().Rrtype == dns.TypeOPT {
			continue
		}
		header := record.Header()
		result = append(result, LookupRecord{
			Name: header.Name, Type: dns.Type(header.Rrtype).String(), TTL: header.Ttl,
			Data: strings.TrimPrefix(record.String(), header.String()),
		})
	}
	return result
}
