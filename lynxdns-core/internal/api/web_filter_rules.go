package api

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/miekg/dns"
)

func (w *WebServer) getCustomFilterRules(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	_, session, _ := w.session(r)
	writeOK(out, struct {
		filters.CustomConfig
		CanConfigure bool `json:"can_configure"`
	}{store.Custom(), !session.observer})
}

func (w *WebServer) saveCustomFilterRules(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	var in struct {
		Text *string `json:"text"`
	}
	if !decodeFilterInput(r, &in) || in.Text == nil {
		writeError(out, http.StatusBadRequest, "无效的过滤规则请求")
		return
	}
	if err := store.SaveCustom(*in.Text); err != nil {
		var issue *filters.RuleError
		if errors.As(err, &issue) {
			writeFilterIssue(out, issue)
		} else {
			writeError(out, http.StatusInternalServerError, "无法保存自定义过滤规则")
		}
		return
	}
	writeOK(out, store.Custom())
}

func writeFilterIssue(out http.ResponseWriter, issue *filters.RuleError) {
	writeJSON(out, http.StatusBadRequest, APIResponse{Code: http.StatusBadRequest, Message: "过滤规则有误", Data: issue})
}

func (w *WebServer) testCustomFilterRules(out http.ResponseWriter, r *http.Request) {
	if w.filterStore(out) == nil {
		return
	}
	var in struct {
		Domain   string  `json:"domain"`
		Type     string  `json:"type"`
		Draft    *string `json:"draft"`
		ClientIP string  `json:"client_ip"`
	}
	if r.Method == http.MethodGet {
		in.Domain, in.Type = r.URL.Query().Get("domain"), r.URL.Query().Get("type")
		in.ClientIP = r.URL.Query().Get("client_ip")
	} else if !decodeFilterInput(r, &in) || in.Draft == nil {
		writeError(out, http.StatusBadRequest, "无效的过滤规则请求")
		return
	}
	domain := filters.NormalizeDomain(strings.TrimSpace(in.Domain))
	qtype := dns.TypeA
	if in.Type != "" {
		qtype = dns.StringToType[strings.ToUpper(strings.TrimSpace(in.Type))]
	}
	if domain == "" || qtype == 0 {
		writeError(out, http.StatusBadRequest, "请输入有效的测试域名和记录类型")
		return
	}
	in.ClientIP = strings.TrimSpace(in.ClientIP)
	if in.ClientIP != "" {
		ip, err := netip.ParseAddr(in.ClientIP)
		if err != nil || ip.Zone() != "" {
			writeError(out, http.StatusBadRequest, "请输入有效的客户端 IP")
			return
		}
	}
	var draft *filters.CustomRules
	if in.Draft != nil {
		var issue *filters.RuleError
		draft, issue = filters.CompileCustomRules(*in.Draft)
		if issue != nil {
			writeFilterIssue(out, issue)
			return
		}
	}
	writeOK(out, w.api.resolver.PreviewFilter(domain, qtype, draft, in.ClientIP))
}
