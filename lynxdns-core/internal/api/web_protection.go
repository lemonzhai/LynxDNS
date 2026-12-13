package api

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

type profileRequest struct {
	Protocol  string   `json:"protocol"`
	Host      string   `json:"hostname"`
	Addresses []string `json:"addresses"`
	SSID      string   `json:"ssid"`
	All       bool     `json:"all_networks"`
	Label     string   `json:"dns_label"`
}
type profileDownload struct {
	Name     string `json:"filename"`
	Content  string `json:"content"`
	Endpoint string `json:"endpoint"`
}

func uuid4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func plistString(text string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(text))
	return "<string>" + buf.String() + "</string>"
}

// Only export settings for a local configured listener. No certificate,
// private key, management URL or password is included in the profile.
func makeProfile(cfg *config.FullConfig, in profileRequest) (profileDownload, error) {
	var out profileDownload
	enc := cfg.Server.Encrypted
	if !cfg.Server.Enabled {
		return out, errors.New("请先启用 DNS 服务")
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.Host)), ".")
	if !config.ValidDNSHost(host) {
		return out, errors.New("请输入与证书匹配的 DNS 主机名")
	}
	if in.All == (in.SSID != "") || len(in.SSID) > 32 || !utf8.ValidString(in.SSID) || strings.IndexFunc(in.SSID, unicode.IsControl) >= 0 {
		return out, errors.New("请指定有效的 Wi-Fi 名称或明确选择所有网络")
	}
	if in.Label != "" {
		if enc.ClientIDHost != host || !config.ValidDNSLabel(in.Label) || !slices.ContainsFunc(cfg.Advanced.FilterClients, func(c config.FilterClientConfig) bool { return c.Label == in.Label }) {
			return out, errors.New("请先配置匹配的加密 DNS 标签和域名")
		}
	}
	var settings string
	switch in.Protocol {
	case "doh":
		addr, err := netip.ParseAddrPort(enc.DoH)
		if err != nil {
			return out, errors.New("尚未配置 DoH 监听地址")
		}
		authority := host
		if addr.Port() != 443 {
			authority = net.JoinHostPort(host, fmt.Sprint(addr.Port()))
		}
		out.Endpoint = "https://" + authority + "/dns-query"
		if in.Label != "" {
			out.Endpoint += "/" + in.Label
		}
		settings = "<key>DNSProtocol</key><string>HTTPS</string><key>ServerURL</key>" + plistString(out.Endpoint)
	case "dot":
		addr, err := netip.ParseAddrPort(enc.DoT)
		if err != nil || addr.Port() != 853 {
			return out, errors.New("Apple 的 DoT 描述文件需要监听 853 端口")
		}
		if in.Label != "" {
			host = in.Label + "." + host
		}
		out.Endpoint = host
		settings = "<key>DNSProtocol</key><string>TLS</string><key>ServerName</key>" + plistString(host)
	default:
		return out, errors.New("请选择 DoH 或 DoT")
	}
	pair, err := tls.LoadX509KeyPair(enc.CertFile, enc.KeyFile)
	if err != nil || len(pair.Certificate) == 0 {
		return out, errors.New("无法读取当前加密 DNS 证书")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	now := time.Now()
	if err != nil || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) || leaf.VerifyHostname(host) != nil {
		return out, errors.New("证书已过期、尚未生效或不能覆盖该主机名")
	}
	if len(in.Addresses) > 8 {
		return out, errors.New("最多填写 8 个引导地址")
	}
	if len(in.Addresses) > 0 {
		settings += "<key>ServerAddresses</key><array>"
		for _, raw := range in.Addresses {
			addr, err := netip.ParseAddr(raw)
			if err != nil || addr.Is4In6() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.Zone() != "" || addr.IsLinkLocalUnicast() {
				return out, errors.New("请输入手机能访问的 DNS 服务器 IP")
			}
			settings += plistString(addr.String())
		}
		settings += "</array>"
	}
	id, e := uuid4()
	if e != nil {
		return out, e
	}
	child, e := uuid4()
	if e != nil {
		return out, e
	}
	title := plistString("LynxDNS " + strings.ToUpper(in.Protocol) + " · " + host)
	match := "<dict><key>Action</key><string>Connect</string>"
	if in.All {
		match += "</dict>"
	} else {
		match += "<key>InterfaceTypeMatch</key><string>WiFi</string><key>SSIDMatch</key><array>" + plistString(in.SSID) + "</array></dict><dict><key>Action</key><string>Disconnect</string></dict>"
	}
	out.Name = "LynxDNS-" + in.Protocol + ".mobileconfig"
	out.Content = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>PayloadType</key><string>Configuration</string>
<key>PayloadVersion</key><integer>1</integer>
<key>PayloadDisplayName</key>` + title + `
<key>PayloadUUID</key>` + plistString(id) + `
<key>PayloadIdentifier</key>` + plistString("com.lynxdns.profile."+id) + `
<key>PayloadRemovalDisallowed</key><false/>
<key>PayloadContent</key><array><dict>
<key>PayloadType</key><string>com.apple.dnsSettings.managed</string>
<key>PayloadVersion</key><integer>1</integer>
<key>PayloadDisplayName</key>` + title + `
<key>PayloadUUID</key>` + plistString(child) + `
<key>PayloadIdentifier</key>` + plistString("com.lynxdns.settings."+child) + `
<key>DNSSettings</key><dict>` + settings + `</dict>
<key>OnDemandRules</key><array>` + match + `</array>
</dict></array></dict></plist>`
	return out, nil
}
func (w *WebServer) appleProfile(out http.ResponseWriter, r *http.Request) {
	var request profileRequest
	if !decodeFilterInput(r, &request) {
		writeError(out, 400, "无效的 Apple 描述文件请求")
		return
	}
	p, err := makeProfile(w.api.cfg.Get(), request)
	if err != nil {
		writeError(out, 400, err.Error())
		return
	}
	writeOK(out, p)
}
func (w *WebServer) protectionStatus(out http.ResponseWriter, r *http.Request) {
	status := w.api.resolver.PolicyStatus()
	cfg := w.api.cfg.Get()
	status["dns_enabled"] = cfg.Server.Enabled
	status["registry"] = w.api.resolver.Registry()
	status["extended_services"] = cfg.Advanced.Discovery.ExtendedServices && w.api.resolver.Registry() != nil
	if m := w.api.geoMgr; m != nil {
		status["adult_geo"] = m.HasGeositeCategories([]string{"category-porn", "category-adult", "category-nsfw"})
		status["threat_geo"] = m.HasGeositeCategories([]string{"category-malware", "category-phishing", "category-scam"})
		if store := m.FilterLists(); store != nil {
			for _, row := range store.List() {
				if row.Active {
					status[string(row.Kind)+"_active"] = true
				}
			}
		}
	}
	writeOK(out, status)
}

func (w *WebServer) syncServices(out http.ResponseWriter, r *http.Request) {
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeFilterInput(r, &input) || !input.Confirm {
		writeError(out, 400, "请确认更新服务域名库")
		return
	}
	if err := w.api.resolver.UpdateRegistry(r.Context(), w.api.cfg.StateDir()); err != nil {
		writeError(out, 502, "服务域名库下载、校验或保存失败，保留当前版本。")
		return
	}
	writeOK(out, w.api.resolver.Registry())
}
