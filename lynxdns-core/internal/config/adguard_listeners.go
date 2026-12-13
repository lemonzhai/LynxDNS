package config

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/storage"
	"gopkg.in/yaml.v3"
)

// PreviewAdGuardWithListeners is local CLI opt-in. The web preview never
// resolves paths from uploaded YAML or retains inline private keys.
func PreviewAdGuardWithListeners(input io.Reader, sourceDir string) (*AdGuardImport, error) {
	data, err := io.ReadAll(io.LimitReader(input, MaxAdGuardImportBytes+1))
	if err != nil {
		return nil, err
	}
	plan, err := PreviewAdGuard(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var src struct {
		DNS struct {
			Hosts   []string `yaml:"bind_hosts"`
			Port    *uint16  `yaml:"port"`
			Plain   *bool    `yaml:"serve_plain_dns"`
			HTTP3   bool     `yaml:"serve_http3"`
			Allow   []string `yaml:"allowed_clients"`
			Deny    []string `yaml:"disallowed_clients"`
			Blocked []string `yaml:"blocked_hosts"`
			Rate    *uint    `yaml:"ratelimit"`
		} `yaml:"dns"`
		HTTP struct {
			Address string `yaml:"address"`
			DoH     struct {
				Routes []string `yaml:"routes"`
			} `yaml:"doh"`
		} `yaml:"http"`
		TLS struct {
			Enabled    bool     `yaml:"enabled"`
			HTTPS      *uint16  `yaml:"port_https"`
			DoT        *uint16  `yaml:"port_dns_over_tls"`
			DoQ        *uint16  `yaml:"port_dns_over_quic"`
			Cert       string   `yaml:"certificate_chain"`
			Key        string   `yaml:"private_key"`
			CertPath   string   `yaml:"certificate_path"`
			KeyPath    string   `yaml:"private_key_path"`
			ServerName string   `yaml:"server_name"`
			StrictSNI  bool     `yaml:"strict_sni_check"`
			Ciphers    []string `yaml:"override_tls_ciphers"`
		} `yaml:"tls"`
	}
	// AGH starts from its default routes before unmarshalling YAML. An
	// explicitly empty (or null) list disables DoH even if HTTPS is enabled.
	src.HTTP.DoH.Routes = []string{"GET /dns-query", "POST /dns-query"}
	if yaml.Unmarshal(data, &src) != nil {
		return nil, errors.New("源 DNS 监听字段或证书设置格式无效")
	}
	if len(src.DNS.Hosts) != 1 || src.DNS.Plain != nil && !*src.DNS.Plain {
		return nil, errors.New("恢复监听需要一个明确的 dns.bind_hosts 地址并启用普通 DNS；多地址或纯加密配置请在隔离配置中手动设置")
	}
	addr, err := netip.ParseAddr(src.DNS.Hosts[0])
	if err != nil || addr.Zone() != "" {
		return nil, errors.New("dns.bind_hosts 需要有效的 IP 地址")
	}
	addr = addr.Unmap()
	server := &plan.cfg.Server
	server.ListenAddr, server.ListenPort = addr.String(), 53
	if src.DNS.Port != nil {
		server.ListenPort = int(*src.DNS.Port)
	}
	if server.ListenPort == 0 {
		return nil, errors.New("目标普通 DNS 端口必须大于零")
	}
	plan.Warnings[0] = "已选择恢复 DNS 监听；新控制台使用独立管理凭据。启动前请核对端口和需要人工处理的字段。"
	plan.setListenerField("dns.bind_hosts", "server.listen_addr", "mapped", "")
	plan.setListenerField("dns.port", "server.listen_port", "mapped", "")
	plan.setListenerField("dns.serve_plain_dns", "server.enabled", "mapped", "")

	networkAccess := !addr.IsLoopback()
	enc := &server.Encrypted
	if src.TLS.Enabled {
		port := func(v *uint16, fallback uint16) uint16 {
			if v == nil {
				return fallback
			}
			return *v
		}
		endpoint := func(host string, p uint16) string {
			if p == 0 {
				return ""
			}
			return net.JoinHostPort(host, strconv.Itoa(int(p)))
		}
		enc.DoT = endpoint(server.ListenAddr, port(src.TLS.DoT, 853))
		enc.DoQ = endpoint(server.ListenAddr, port(src.TLS.DoQ, 853))
		routes := src.HTTP.DoH.Routes
		if https := port(src.TLS.HTTPS, 443); https != 0 && len(routes) > 0 {
			if !slices.Contains(routes, "GET /dns-query") || !slices.Contains(routes, "POST /dns-query") {
				return nil, errors.New("源 DoH 路径或请求方法与目标不一致，请在隔离配置中手动设置")
			}
			host, _, err := net.SplitHostPort(src.HTTP.Address)
			webIP, ipErr := netip.ParseAddr(host)
			if err != nil || ipErr != nil || webIP.Zone() != "" {
				return nil, errors.New("恢复 DoH 监听需要 http.address 明确指定 IP 和端口")
			}
			webIP = webIP.Unmap()
			networkAccess = networkAccess || !webIP.IsLoopback()
			enc.DoH = endpoint(webIP.String(), https)
			if src.DNS.HTTP3 {
				enc.DoH3 = enc.DoH
			}
		}
		if enc.DoT != "" || enc.DoQ != "" || enc.DoH != "" {
			if src.TLS.StrictSNI || len(src.TLS.Ciphers) != 0 {
				return nil, errors.New("严格 SNI 或自定义 TLS 密码套件需要手动还原；请先生成隔离配置")
			}
			cert, certPath, err := migrationPEM(src.TLS.Cert, src.TLS.CertPath, sourceDir)
			if err != nil {
				return nil, fmt.Errorf("源 TLS 证书：%w", err)
			}
			key, keyPath, err := migrationPEM(src.TLS.Key, src.TLS.KeyPath, sourceDir)
			if err != nil {
				return nil, fmt.Errorf("源 TLS 私钥：%w", err)
			}
			pair, err := tls.X509KeyPair(cert, key)
			if err != nil {
				return nil, errors.New("源 TLS 证书和私钥未通过配对校验")
			}
			if pair.Leaf != nil && (time.Now().Before(pair.Leaf.NotBefore) || !time.Now().Before(pair.Leaf.NotAfter)) {
				return nil, errors.New("源 TLS 证书不在有效期内")
			}
			enc.CertFile, enc.KeyFile = certPath, keyPath
			if certPath == "" {
				enc.CertFile = "tls.crt"
			}
			if keyPath == "" {
				enc.KeyFile = "tls.key"
			}
			plan.writeListenerFiles = func(dir string, cfg *FullConfig) error {
				if certPath == "" {
					cfg.Server.Encrypted.CertFile = filepath.Join(dir, "tls.crt")
					if err := storage.WriteFile(cfg.Server.Encrypted.CertFile, cert); err != nil {
						return err
					}
				}
				if keyPath == "" {
					cfg.Server.Encrypted.KeyFile = filepath.Join(dir, "tls.key")
					if err := storage.WriteFile(cfg.Server.Encrypted.KeyFile, key); err != nil {
						return err
					}
				}
				return nil
			}
		}
		plan.setListenerField("tls", "server.encrypted", "partial", "已处理 DNS 协议端口及证书；管理端 HTTPS、ClientID 与其他 TLS 行为需复核。")
	}
	if src.TLS.Enabled && ValidDNSHost(strings.ToLower(src.TLS.ServerName)) && (enc.DoT != "" || enc.DoH != "" || enc.DoQ != "" || enc.DoH3 != "") {
		name := strings.ToLower(src.TLS.ServerName)
		plan.cfg.Advanced.Discovery.Hostname = name
		var discovery struct {
			DNS struct {
				DDR bool `yaml:"handle_ddr"`
			} `yaml:"dns"`
		}
		if yaml.Unmarshal(data, &discovery) == nil && discovery.DNS.DDR {
			plan.cfg.Advanced.Discovery.DDR = true
			plan.setListenerField("dns.handle_ddr", "advanced.discovery.handle_ddr", "partial", "已按加密监听和主机名启用发现，需验证设备能访问所公布的端口。")
		}
	}
	if len(src.DNS.Allow)+len(src.DNS.Deny)+len(src.DNS.Blocked) != 0 || networkAccess && (src.DNS.Rate == nil || *src.DNS.Rate > 0) {
		server.Enabled = false
		plan.Warnings = append(plan.Warnings, "源入站访问控制或非环回限流已保留待复核。访问拒绝方式与证书客户端身份可能不同，已保存参数并关闭 DNS 服务。")
	}
	if !server.Enabled {
		plan.setListenerField("dns.serve_plain_dns", "server.enabled", "partial", "源配置存在需要复核的策略，目标 DNS 监听已关闭。")
	}
	if listenerCollision(plan.cfg) || Validate(plan.cfg) != nil {
		return nil, errors.New("恢复后的 DNS 或管理端口冲突，或监听参数无效；可先生成隔离配置")
	}
	return plan, nil
}

func (p *AdGuardImport) setListenerField(source, target, status, reason string) {
	if i, ok := p.fieldIndex[source]; ok {
		p.Fields[i].Target, p.Fields[i].Status, p.Fields[i].Reason = target, status, reason
	}
}

func migrationPEM(inline, path, base string) ([]byte, string, error) {
	if (inline == "") == (path == "") {
		return nil, "", errors.New("需要且仅能提供 PEM 内容或文件路径之一")
	}
	if inline != "" {
		return []byte(inline), "", nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, "", errors.New("无效文件路径")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxAdGuardImportBytes {
		return nil, "", errors.New("需要可读的常规 PEM 文件，最大 2 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", errors.New("无法打开 PEM 文件")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxAdGuardImportBytes+1))
	if err != nil || len(data) > MaxAdGuardImportBytes {
		return nil, "", errors.New("无法读取 PEM 文件")
	}
	return data, path, nil
}

func listenerCollision(cfg *FullConfig) bool {
	plain := net.JoinHostPort(cfg.Server.ListenAddr, strconv.Itoa(cfg.Server.ListenPort))
	enc := cfg.Server.Encrypted
	for _, group := range [][]string{
		{plain, enc.DoT, enc.DoH, net.JoinHostPort(cfg.API.Addr, strconv.Itoa(cfg.API.Port)), net.JoinHostPort(cfg.Web.Addr, strconv.Itoa(cfg.Web.Port))},
		{plain, enc.DoQ, enc.DoH3},
	} {
		for i, addr := range group {
			if addr == "" {
				continue
			}
			a, _ := netip.ParseAddrPort(addr)
			if !a.IsValid() {
				continue
			}
			if slices.ContainsFunc(group[:i], func(other string) bool {
				b, err := netip.ParseAddrPort(other)
				if err != nil || a.Port() != b.Port() {
					return false
				}
				first, second := a.Addr().Unmap(), b.Addr().Unmap()
				return first == second || first.IsUnspecified() || second.IsUnspecified()
			}) {
				return true
			}
		}
	}
	return false
}
