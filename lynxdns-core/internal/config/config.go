package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/lynxdns/lynxdns-core/internal/storage"
	"github.com/robfig/cron/v3"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Enabled    bool   `yaml:"enabled" json:"enabled"`
	ListenAddr string `yaml:"listen_addr" json:"listen_addr"`
	ListenPort int    `yaml:"listen_port" json:"listen_port"`
}

type APIConfig struct {
	Addr   string `yaml:"addr" json:"addr"`
	Port   int    `yaml:"port" json:"port"`
	Secret string `yaml:"secret" json:"secret"`
}

type WebConfig struct {
	Addr          string `yaml:"addr" json:"addr"`
	Interface     string `yaml:"interface,omitempty" json:"interface"`
	Port          int    `yaml:"port" json:"port"`
	TLSCert       string `yaml:"tls_cert,omitempty" json:"tls_cert"`
	TLSKey        string `yaml:"tls_key,omitempty" json:"tls_key"`
	ProxyHTTPS    bool   `yaml:"proxy_https,omitempty" json:"proxy_https"`
	FixedListener bool   `yaml:"fixed_listener,omitempty" json:"fixed_listener"`
}

type DNSConfig struct {
	Domestic  []string `yaml:"domestic" json:"domestic"`
	Remote    []string `yaml:"remote" json:"remote"`
	Default   string   `yaml:"default" json:"default"`
	Bootstrap []string `yaml:"bootstrap" json:"bootstrap"`
}

type CacheConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	Size    int  `yaml:"size" json:"size"`
	Lazy    bool `yaml:"lazy" json:"lazy"`
}

type LeakProtectionConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Mode    string `yaml:"mode" json:"mode"`
}

type AdFilterConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type AdvancedConfig struct {
	Concurrency    int                  `yaml:"concurrency" json:"concurrency"`
	IdleTimeout    int                  `yaml:"idle_timeout" json:"idle_timeout"`
	Cache          CacheConfig          `yaml:"cache" json:"cache"`
	LeakProtection LeakProtectionConfig `yaml:"leak_protection" json:"leak_protection"`
	AdFilter       AdFilterConfig       `yaml:"ad_filter" json:"ad_filter"`
}

// Persist empty Geo backup lists: an omitted YAML key reloads the default mirrors.
type GeoConfig struct {
	AutoUpdate        bool     `yaml:"auto_update" json:"auto_update"`
	UpdateCron        string   `yaml:"update_cron" json:"update_cron"`
	GeositeURL        string   `yaml:"geosite_url" json:"geosite_url"`
	GeositeBackupURL  []string `yaml:"geosite_backup_url" json:"geosite_backup_url,omitempty"`
	GeoipURL          string   `yaml:"geoip_url" json:"geoip_url"`
	GeoipBackupURL    []string `yaml:"geoip_backup_url" json:"geoip_backup_url,omitempty"`
	AdFilterURL       string   `yaml:"ad_filter_url" json:"ad_filter_url"`
	AdFilterBackupURL []string `yaml:"ad_filter_backup_url" json:"ad_filter_backup_url,omitempty"`
	DataDir           string   `yaml:"data_dir" json:"data_dir"`
}

type RoutingGroup struct {
	Remote   []string `yaml:"remote" json:"remote"`
	Domestic []string `yaml:"domestic" json:"domestic"`
	AdFilter []string `yaml:"ad_filter,omitempty" json:"ad_filter,omitempty"`
}

type RoutingConfig struct {
	Geosite RoutingGroup `yaml:"geosite" json:"geosite"`
	Geoip   RoutingGroup `yaml:"geoip" json:"geoip"`
}

type LogConfig struct {
	RetentionSeconds int    `yaml:"retention_seconds,omitempty" json:"retention_seconds"`
	Level            string `yaml:"level" json:"level"`
	File             string `yaml:"file" json:"file"`
	QueryLevel       string `yaml:"query_level" json:"query_level"`
	CacheLogInterval int    `yaml:"cache_log_interval" json:"cache_log_interval"`
	MaxSize          int    `yaml:"max_size" json:"max_size"`
}

type FullConfig struct {
	Server   ServerConfig   `yaml:"server" json:"server"`
	API      APIConfig      `yaml:"api" json:"api"`
	Web      WebConfig      `yaml:"web" json:"web"`
	DNS      DNSConfig      `yaml:"dns" json:"dns"`
	Advanced AdvancedConfig `yaml:"advanced" json:"advanced"`
	Geo      GeoConfig      `yaml:"geo" json:"geo"`
	Routing  RoutingConfig  `yaml:"routing" json:"routing"`
	Log      LogConfig      `yaml:"log" json:"log"`
}

type Manager struct {
	mu       sync.RWMutex
	config   *FullConfig
	filePath string
	onChange []func(*FullConfig)
}

func DefaultConfig() *FullConfig {
	return &FullConfig{
		Web: WebConfig{Addr: "127.0.0.1", Port: 8088},
		Server: ServerConfig{
			Enabled:    false,
			ListenAddr: "0.0.0.0",
			ListenPort: 5334,
		},
		API: APIConfig{
			Addr:   "127.0.0.1",
			Port:   5335,
			Secret: "",
		},
		DNS: DNSConfig{
			Domestic:  []string{"udp://223.5.5.5:53", "udp://119.29.29.29:53"},
			Remote:    []string{"tls://8.8.8.8:853"},
			Default:   "domestic",
			Bootstrap: []string{"udp://223.5.5.5:53", "udp://119.29.29.29:53"},
		},
		Advanced: AdvancedConfig{
			Concurrency: 3,
			IdleTimeout: 30,
			Cache: CacheConfig{
				Enabled: true,
				Size:    4096,
				Lazy:    true,
			},
			LeakProtection: LeakProtectionConfig{
				Enabled: true,
				Mode:    "loose",
			},
			AdFilter: AdFilterConfig{
				Enabled: true,
			},
		},
		Geo: GeoConfig{
			AutoUpdate: true,
			UpdateCron: "0 3 * * *",
			GeositeURL: "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat",
			GeositeBackupURL: []string{
				"https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat",
				"https://fastly.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat",
			},
			GeoipURL: "https://github.com/Loyalsoldier/geoip/releases/latest/download/geoip.dat",
			GeoipBackupURL: []string{
				"https://cdn.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat",
				"https://fastly.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat",
			},
			AdFilterURL: "https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt",
			AdFilterBackupURL: []string{
				"https://cdn.jsdelivr.net/gh/AdguardTeam/AdguardSDNSFilter@master/Filters/filter.txt",
			},
			DataDir: "/etc/lynxdns/data",
		},
		Routing: RoutingConfig{
			Geosite: RoutingGroup{
				Remote:   []string{"geolocation-!cn", "google", "github", "gfw"},
				Domestic: []string{"cn", "apple-cn", "google-cn"},
				AdFilter: []string{"category-ads-all"},
			},
			Geoip: RoutingGroup{
				Remote: []string{"!cn"},
			},
		},
		Log: LogConfig{
			Level:            "info",
			File:             "/var/log/lynxdns.log",
			QueryLevel:       "info",
			CacheLogInterval: 0,
			MaxSize:          10,
		},
	}
}

func NewManager(filePath string) *Manager {
	return &Manager{
		config:   DefaultConfig(),
		filePath: filePath,
		onChange: make([]func(*FullConfig), 0),
	}
}

func GenerateSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := ReadValidated(m.filePath)
	if err != nil {
		return err
	}
	if err := m.saveConfig(cfg); err != nil {
		return err
	}
	m.config = cfg
	return nil
}

func ReadValidated(path string) (*FullConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return readValidated(data, err == nil)
}

func readValidated(data []byte, exists bool) (*FullConfig, error) {
	cfg := DefaultConfig()
	if exists {
		d := yaml.NewDecoder(bytes.NewReader(data))
		d.KnownFields(true)
		if err := d.Decode(cfg); err != nil {
			return nil, err
		}
	}
	if cfg.API.Secret == "" {
		cfg.API.Secret = GenerateSecret()
	}
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// FillEmptyDNS is used by the installer while the service is stopped.
// Decode separately without defaults to identify missing and null lists.
func FillEmptyDNS(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	cfg, err := readValidated(data, true)
	if err != nil {
		return err
	}
	var saved struct {
		DNS DNSConfig `yaml:"dns"`
	}
	if err := yaml.Unmarshal(data, &saved); err != nil {
		return err
	}
	defaults := DefaultConfig().DNS
	changed := false
	for _, group := range []struct {
		saved, defaults []string
		destination     *[]string
	}{
		{saved.DNS.Domestic, defaults.Domestic, &cfg.DNS.Domestic},
		{saved.DNS.Remote, defaults.Remote, &cfg.DNS.Remote},
		{saved.DNS.Bootstrap, defaults.Bootstrap, &cfg.DNS.Bootstrap},
	} {
		if len(group.saved) == 0 {
			*group.destination = group.defaults
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := Validate(cfg); err != nil {
		return err
	}
	return NewManager(path).saveConfig(cfg)
}

func (m *Manager) saveConfig(cfg *FullConfig) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return storage.WriteFile(m.filePath, data)
}
func (m *Manager) Save() error { m.mu.Lock(); defer m.mu.Unlock(); return m.saveConfig(m.config) }

func (m *Manager) Get() *FullConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := *m.config
	cp.DNS.Domestic = make([]string, len(m.config.DNS.Domestic))
	copy(cp.DNS.Domestic, m.config.DNS.Domestic)
	cp.DNS.Remote = make([]string, len(m.config.DNS.Remote))
	copy(cp.DNS.Remote, m.config.DNS.Remote)
	cp.DNS.Bootstrap = make([]string, len(m.config.DNS.Bootstrap))
	copy(cp.DNS.Bootstrap, m.config.DNS.Bootstrap)
	cp.Routing.Geosite.Remote = make([]string, len(m.config.Routing.Geosite.Remote))
	copy(cp.Routing.Geosite.Remote, m.config.Routing.Geosite.Remote)
	cp.Routing.Geosite.Domestic = make([]string, len(m.config.Routing.Geosite.Domestic))
	copy(cp.Routing.Geosite.Domestic, m.config.Routing.Geosite.Domestic)
	cp.Routing.Geosite.AdFilter = make([]string, len(m.config.Routing.Geosite.AdFilter))
	copy(cp.Routing.Geosite.AdFilter, m.config.Routing.Geosite.AdFilter)
	cp.Routing.Geoip.Domestic = append([]string(nil), m.config.Routing.Geoip.Domestic...)
	cp.Routing.Geoip.AdFilter = append([]string(nil), m.config.Routing.Geoip.AdFilter...)
	cp.Routing.Geoip.Remote = make([]string, len(m.config.Routing.Geoip.Remote))
	copy(cp.Routing.Geoip.Remote, m.config.Routing.Geoip.Remote)
	cp.Geo.GeositeBackupURL = make([]string, len(m.config.Geo.GeositeBackupURL))
	copy(cp.Geo.GeositeBackupURL, m.config.Geo.GeositeBackupURL)
	cp.Geo.GeoipBackupURL = make([]string, len(m.config.Geo.GeoipBackupURL))
	copy(cp.Geo.GeoipBackupURL, m.config.Geo.GeoipBackupURL)
	cp.Geo.AdFilterBackupURL = make([]string, len(m.config.Geo.AdFilterBackupURL))
	copy(cp.Geo.AdFilterBackupURL, m.config.Geo.AdFilterBackupURL)
	return &cp
}

func (m *Manager) Update(partial map[string]interface{}) error {
	m.mu.Lock()
	candidate := Clone(m.config)
	patchData, err := yaml.Marshal(partial)
	if err == nil {
		d := yaml.NewDecoder(bytes.NewReader(patchData))
		d.KnownFields(true)
		err = d.Decode(candidate)
	}
	if err == nil {
		err = Validate(candidate)
	}
	if err == nil {
		err = m.saveConfig(candidate)
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.config = candidate
	callbacks := append([]func(*FullConfig){}, m.onChange...)
	m.mu.Unlock()
	for _, fn := range callbacks {
		fn(Clone(candidate))
	}
	return nil
}
func (m *Manager) Reload() error {
	if err := m.Load(); err != nil {
		return err
	}
	m.mu.RLock()
	callbacks := append([]func(*FullConfig){}, m.onChange...)
	cfg := Clone(m.config)
	m.mu.RUnlock()
	for _, fn := range callbacks {
		fn(Clone(cfg))
	}
	return nil
}
func Clone(cfg *FullConfig) *FullConfig {
	data, _ := json.Marshal(cfg)
	var cp FullConfig
	_ = json.Unmarshal(data, &cp)
	return &cp
}

func validWebInterface(name string) bool {
	if len(name) > 64 {
		return false
	}
	for i, ch := range name {
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || (i > 0 && (ch == '-' || ch == '.')) {
			continue
		}
		return false
	}
	return name != ""
}

func Validate(c *FullConfig) error {
	if c.Log.RetentionSeconds < 0 || c.Log.RetentionSeconds > 2592000 {
		return fmt.Errorf("invalid log retention")
	}
	webIP := net.ParseIP(c.Web.Addr)
	if webIP == nil || c.Web.Port < 1 || c.Web.Port > 65535 {
		return fmt.Errorf("invalid web listen address or port")
	}
	if c.Web.Interface != "" {
		if !validWebInterface(c.Web.Interface) {
			return fmt.Errorf("invalid OpenWrt management interface name")
		}
		if !webIP.IsLoopback() || c.Web.TLSCert != "" || c.Web.TLSKey != "" || c.Web.ProxyHTTPS {
			return fmt.Errorf("management interface mode requires loopback fallback and direct HTTP without a TLS proxy")
		}
	}
	if (c.Web.TLSCert == "") != (c.Web.TLSKey == "") {
		return fmt.Errorf("web TLS certificate and key must be configured together")
	}
	if c.Web.ProxyHTTPS && (!webIP.IsLoopback() || c.Web.TLSCert != "") {
		return fmt.Errorf("web HTTPS proxy mode requires loopback without direct TLS")
	}
	if c.Web.TLSCert == "" && !webIP.IsLoopback() && !webIP.IsPrivate() {
		return fmt.Errorf("web HTTP requires a specific private management IP or loopback address; use TLS for other addresses")
	}
	if c.Server.ListenPort < 1 || c.Server.ListenPort > 65535 || c.API.Port < 1 || c.API.Port > 65535 {
		return fmt.Errorf("port must be 1..65535")
	}
	for _, addr := range []string{c.Server.ListenAddr, c.API.Addr} {
		if net.ParseIP(addr) == nil {
			return fmt.Errorf("listen address must be an IP")
		}
	}
	if c.API.Secret == "" || strings.ContainsAny(c.API.Secret, "\r\n") {
		return fmt.Errorf("API secret must not be empty or contain newlines")
	}
	if c.Advanced.Concurrency < 1 || c.Advanced.Concurrency > 64 {
		return fmt.Errorf("concurrency must be 1..64")
	}
	if c.Advanced.IdleTimeout < 1 || c.Advanced.IdleTimeout > 300 {
		return fmt.Errorf("idle_timeout must be 1..300")
	}
	if c.Advanced.Cache.Size < 1 || c.Advanced.Cache.Size > 1000000 {
		return fmt.Errorf("cache size must be 1..1000000")
	}
	if c.DNS.Default != "domestic" && c.DNS.Default != "remote" {
		return fmt.Errorf("invalid default DNS group")
	}
	switch c.Advanced.LeakProtection.Mode {
	case "loose", "standard", "strict":
	default:
		return fmt.Errorf("invalid leak protection mode")
	}
	for _, group := range [][]string{c.DNS.Domestic, c.DNS.Remote, c.DNS.Bootstrap} {
		for _, addr := range group {
			if !strings.Contains(addr, "://") {
				addr = "udp://" + addr
			}
			u, err := url.Parse(addr)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				return fmt.Errorf("invalid upstream URL")
			}
			switch u.Scheme {
			case "udp", "tcp", "tls":
				if u.Path != "" && u.Path != "/" {
					return fmt.Errorf("invalid DNS address path")
				}
			case "https":
			default:
				return fmt.Errorf("unsupported DNS protocol")
			}
			if u.Port() != "" {
				n, err := strconv.Atoi(u.Port())
				if err != nil || n < 1 || n > 65535 {
					return fmt.Errorf("invalid upstream port")
				}
			}
		}
	}
	for _, group := range [][]string{{c.Geo.GeositeURL, c.Geo.GeoipURL, c.Geo.AdFilterURL}, c.Geo.GeositeBackupURL, c.Geo.GeoipBackupURL, c.Geo.AdFilterBackupURL} {
		for _, addr := range group {
			if addr == "" {
				continue
			}
			u, err := url.Parse(addr)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
				return fmt.Errorf("geo source must be an HTTP(S) URL")
			}
		}
	}
	if c.Geo.DataDir == "" {
		return fmt.Errorf("data directory is required")
	}
	if c.Geo.AutoUpdate {
		if _, err := cron.ParseStandard(c.Geo.UpdateCron); err != nil {
			return fmt.Errorf("invalid update cron: %w", err)
		}
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid log level")
	}
	switch c.Log.QueryLevel {
	case "off", "debug", "info":
	default:
		return fmt.Errorf("invalid query log level")
	}
	if c.Log.MaxSize < 1 || c.Log.MaxSize > 1024 || c.Log.CacheLogInterval < 0 {
		return fmt.Errorf("invalid log limits")
	}
	return nil
}

func (m *Manager) OnChange(fn func(*FullConfig)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = append(m.onChange, fn)
}

func (m *Manager) GetStartTime() time.Time {
	return time.Now()
}
