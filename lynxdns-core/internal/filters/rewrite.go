package filters

import (
	"net/netip"
	"strings"

	"github.com/miekg/dns"
)

type rewriteRule struct {
	record   dns.RR
	cname    string
	rcode    int
	empty    bool
	wildcard bool
}

func parseRewrite(value string, exception bool) *rewriteRule {
	if value == "" {
		if exception {
			return &rewriteRule{wildcard: true}
		}
		return nil
	}
	value = strings.ReplaceAll(value, "\\,", ",")
	parts := strings.SplitN(value, ";", 3)
	switch len(parts) {
	case 1:
		return shortRewrite(value)
	case 2:
		return nil
	}
	code, valid := dns.StringToRcode[strings.ToUpper(parts[0])]
	if !valid {
		return nil
	}
	if code != dns.RcodeSuccess || (parts[1] == "" && parts[2] == "") {
		return &rewriteRule{rcode: code, empty: true}
	}

	rrType := strings.ToUpper(parts[1])
	payload := parts[2]
	switch rrType {
	case "CNAME":
		return cnameRewrite(payload)
	case "TXT":
		if len(payload) > 255 {
			return nil
		}
		return &rewriteRule{record: &dns.TXT{Hdr: answerHeader(dns.TypeTXT), Txt: []string{strings.ReplaceAll(payload, "\\", "\\\\")}}}
	case "A", "AAAA":
		ip, err := netip.ParseAddr(payload)
		if err != nil || ip.Zone() != "" || (rrType == "A" && !ip.Is4()) || (rrType == "AAAA" && !ip.Is6()) {
			return nil
		}
		return &rewriteRule{record: addressRecord(ip)}
	case "PTR", "MX", "SRV", "HTTPS", "SVCB":
		if !validRecordTarget(rrType, payload) {
			return nil
		}
		rr, err := dns.NewRR(". 0 IN " + rrType + " " + payload)
		if err == nil {
			return &rewriteRule{record: rr}
		}
	}
	return nil
}

func shortRewrite(value string) *rewriteRule {
	switch value {
	case "NOERROR", "NXDOMAIN", "SERVFAIL", "REFUSED":
		return &rewriteRule{rcode: dns.StringToRcode[value], empty: true}
	}
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		return &rewriteRule{record: addressRecord(ip)}
	}
	// Only an all-letter, all-uppercase token is reserved for an RCODE.
	if strings.IndexFunc(value, func(r rune) bool { return r < 'A' || r > 'Z' }) < 0 {
		return nil
	}
	return cnameRewrite(value)
}

func cnameRewrite(value string) *rewriteRule {
	name := rewriteHostname(value)
	if name == "" {
		return nil
	}
	return &rewriteRule{cname: dns.Fqdn(name)}
}

// A record target is a hostname, even when its owner is a service label
// such as _sip._tcp. Validate the original spelling before dns.NewRR adds
// a final dot and loses that distinction.
func rewriteHostname(value string) string {
	if strings.HasSuffix(value, ".") {
		return ""
	}
	name := NormalizeDomain(value)
	if name == "" || strings.ContainsRune(name, '_') {
		return ""
	}
	var last string
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		last = label
	}
	if strings.Trim(last, "0123456789") == "" {
		return ""
	}
	return name
}

func validRecordTarget(kind, payload string) bool {
	fields := strings.Fields(payload)
	index := 1
	switch kind {
	case "PTR":
		return len(fields) == 1 && rewriteHostname(strings.TrimSuffix(fields[0], ".")) != ""
	case "SRV":
		index = 3
	}
	if len(fields) <= index {
		return false
	}
	target := fields[index]
	return (target == "." && kind != "MX") || rewriteHostname(target) != ""
}

func answerHeader(qtype uint16) dns.RR_Header {
	return dns.RR_Header{Name: ".", Rrtype: qtype, Class: dns.ClassINET}
}

func addressRecord(address netip.Addr) dns.RR {
	if address.Is4() {
		return &dns.A{Hdr: answerHeader(dns.TypeA), A: address.AsSlice()}
	}
	return &dns.AAAA{Hdr: answerHeader(dns.TypeAAAA), AAAA: address.AsSlice()}
}

func (rw *rewriteRule) same(other *rewriteRule) bool {
	if rw.cname != other.cname || rw.rcode != other.rcode || rw.empty != other.empty {
		return false
	}
	if rw.record == nil || other.record == nil {
		return rw.record == other.record
	}
	return rw.record.String() == other.record.String()
}
