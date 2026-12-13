package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/storage"
	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Enabled    bool               `yaml:"enabled" json:"enabled"`
	ListenAddr string             `yaml:"listen_addr" json:"listen_addr"`
	ListenPort int                `yaml:"listen_port" json:"listen_port"`
	Encrypted  EncryptedDNSConfig `yaml:"encrypted,omitempty" json:"encrypted"`
}

// Empty addresses leave the corresponding encrypted listener disabled.
type EncryptedDNSConfig struct {
	ClientIDHost   string   `yaml:"client_id_host,omitempty" json:"client_id_host,omitempty"`
	DoT            string   `yaml:"dot,omitempty" json:"dot"`
	DoH            string   `yaml:"doh,omitempty" json:"doh"`
	DoQ            string   `yaml:"doq,omitempty" json:"doq"`
	DoH3           string   `yaml:"doh3,omitempty" json:"doh3"`
	CertFile       string   `yaml:"cert_file,omitempty" json:"cert_file"`
	KeyFile        string   `yaml:"key_file,omitempty" json:"key_file"`
	ClientCAFile   string   `yaml:"client_ca_file,omitempty" json:"client_ca_file,omitempty"`
	TrustedProxies []string `yaml:"trusted_proxies,omitempty" json:"trusted_proxies,omitempty"`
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
	Enabled      bool    `yaml:"enabled" json:"enabled"`
	Size         int     `yaml:"size" json:"size"`
	Lazy         bool    `yaml:"lazy" json:"lazy"`
	ClientTTLMax *uint32 `yaml:"client_ttl_max,omitempty" json:"client_ttl_max"`
	RedirectTTL  uint32  `yaml:"redirect_ttl" json:"redirect_ttl"`
}

type LeakProtectionConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Mode    string `yaml:"mode" json:"mode"`
}

type AdFilterConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type AdvancedConfig struct {
	Protection     ProtectionConfig     `yaml:"protection,omitempty" json:"protection"`
	Access         AccessConfig         `yaml:"access,omitempty" json:"access"`
	Discovery      DiscoveryConfig      `yaml:"discovery,omitempty" json:"discovery"`
	Concurrency    int                  `yaml:"concurrency" json:"concurrency"`
	IdleTimeout    int                  `yaml:"idle_timeout" json:"idle_timeout"`
	Cache          CacheConfig          `yaml:"cache" json:"cache"`
	LeakProtection LeakProtectionConfig `yaml:"leak_protection" json:"leak_protection"`
	AdFilter       AdFilterConfig       `yaml:"ad_filter" json:"ad_filter"` // Legacy download preference.
	FilterClients  []FilterClientConfig `yaml:"filter_clients,omitempty" json:"filter_clients,omitempty"`
	ClientDefaults ClientPolicy         `yaml:"client_defaults,omitempty" json:"client_defaults"`
	ClientGroups   []ClientPolicyGroup  `yaml:"client_groups,omitempty" json:"client_groups"`
	Family         FamilyPolicyConfig   `yaml:"family,omitempty" json:"family"`
}

// Persist empty Geo backup lists: an omitted YAML key reloads the default mirrors.
type GeoConfig struct {
	AutoUpdate          bool     `yaml:"auto_update" json:"auto_update"`
	UpdateCron          string   `yaml:"update_cron" json:"update_cron"`
	GeositeURL          string   `yaml:"geosite_url" json:"geosite_url"`
	GeositeBackupURL    []string `yaml:"geosite_backup_url" json:"geosite_backup_url,omitempty"`
	GeoipURL            string   `yaml:"geoip_url" json:"geoip_url"`
	GeoipBackupURL      []string `yaml:"geoip_backup_url" json:"geoip_backup_url,omitempty"`
	AdFilterURL         string   `yaml:"ad_filter_url" json:"ad_filter_url"`
	AdFilterBackupURL   []string `yaml:"ad_filter_backup_url" json:"ad_filter_backup_url,omitempty"`
	AdFilterUpdateHours *int     `yaml:"ad_filter_update_hours" json:"ad_filter_update_hours"`
	AdFilterEnabled     *bool    `yaml:"ad_filter_enabled" json:"ad_filter_enabled"`
	FilterRuleLimit     int      `yaml:"filter_rule_limit,omitempty" json:"filter_rule_limit,omitempty"`
	FilterLegacyIndex   bool     `yaml:"filter_legacy_index,omitempty" json:"filter_legacy_index,omitempty"`
	DataDir             string   `yaml:"data_dir" json:"data_dir"`
}

func (c GeoConfig) FilterUpdateHours() int {
	if c.AdFilterUpdateHours != nil {
		return *c.AdFilterUpdateHours
	}
	if c.AutoUpdate {
		return 24
	}
	return 0
}

func (c *FullConfig) BuiltinAdFilterEnabled() bool {
	if c.Geo.AdFilterURL == "" && len(c.Geo.AdFilterBackupURL) == 0 {
		return false
	}
	if c.Geo.AdFilterEnabled != nil {
		return *c.Geo.AdFilterEnabled
	}
	return c.Advanced.AdFilter.Enabled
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
	RetentionSeconds   int    `yaml:"retention_seconds,omitempty" json:"retention_seconds"`
	Level              string `yaml:"level" json:"level"`
	File               string `yaml:"file" json:"file"`
	QueryLevel         string `yaml:"query_level" json:"query_level"`
	CacheLogInterval   int    `yaml:"cache_log_interval" json:"cache_log_interval"`
	MaxSize            int    `yaml:"max_size" json:"max_size"`
	QueryPrivacy       string `yaml:"query_privacy,omitempty" json:"query_privacy"`
	PersistQueries     bool   `yaml:"persist_queries,omitempty" json:"persist_queries"`
	QueryRetention     int    `yaml:"query_retention_seconds,omitempty" json:"query_retention_seconds"`
	QueryHistorySizeMB int    `yaml:"query_history_size_mb,omitempty" json:"query_history_size_mb"`
}

type FullConfig struct {
	Server                           ServerConfig   `yaml:"server" json:"server"`
	API                              APIConfig      `yaml:"api" json:"api"`
	Web                              WebConfig      `yaml:"web" json:"web"`
	DNS                              DNSConfig      `yaml:"dns" json:"dns"`
	Advanced                         AdvancedConfig `yaml:"advanced" json:"advanced"`
	Geo                              GeoConfig      `yaml:"geo" json:"geo"`
	Routing                          RoutingConfig  `yaml:"routing" json:"routing"`
	Log                              LogConfig      `yaml:"log" json:"log"`
	clientPolicies                   *clientPolicyIndex
	domesticCacheKey, remoteCacheKey string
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
				Enabled:     true,
				Size:        4096,
				Lazy:        true,
				RedirectTTL: 60,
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
			DataDir: "/etc/lynxdns/data",
		},
		Routing: RoutingConfig{
			Geosite: RoutingGroup{
				Remote:   []string{"geolocation-!cn", "google", "github", "gfw"},
				Domestic: []string{"cn", "apple-cn", "google-cn"},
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

// yaml.v3 decodes fractional numbers into integer struct fields by truncation.
// Validate TTL wire values before applying the regular strict configuration merge.
func decodeConfig(data []byte, cfg *FullConfig) error {
	var raw struct {
		Advanced struct {
			Cache      map[string]yaml.Node `yaml:"cache"`
			Protection map[string]yaml.Node `yaml:"protection"`
			Access     map[string]yaml.Node `yaml:"access"`
		} `yaml:"advanced"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, key := range []string{"client_ttl_max", "redirect_ttl"} {
		node, ok := raw.Advanced.Cache[key]
		if !ok || (key == "client_ttl_max" && node.ShortTag() == "!!null") {
			continue
		}
		var seconds float64
		if (node.ShortTag() != "!!int" && node.ShortTag() != "!!float") || node.Decode(&seconds) != nil ||
			seconds != math.Trunc(seconds) || seconds < 0 || seconds > math.MaxInt32 {
			return fmt.Errorf("%s must be an integer between 0 and 2147483647", key)
		}
	}
	for _, fields := range []map[string]yaml.Node{raw.Advanced.Protection, raw.Advanced.Access} {
		for _, key := range []string{"paused_until", "blocked_response_ttl", "ratelimit", "ratelimit_subnet_len_ipv4", "ratelimit_subnet_len_ipv6"} {
			node, ok := fields[key]
			if !ok || node.ShortTag() == "!!null" {
				continue
			}
			var value float64
			if (node.ShortTag() != "!!int" && node.ShortTag() != "!!float") || node.Decode(&value) != nil || value != math.Trunc(value) || value < 0 || value > 253402300799 {
				return fmt.Errorf("%s must be a nonnegative integer", key)
			}
		}
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(cfg); err != nil {
		return err
	}
	// Accept the old key on upgrade and omit it when saving the configuration.
	cfg.Routing.Geosite.AdFilter = nil
	return nil
}

func readValidated(data []byte, exists bool) (*FullConfig, error) {
	cfg := DefaultConfig()
	if exists {
		if err := decodeConfig(data, cfg); err != nil {
			return nil, err
		}
	}
	if cfg.API.Secret == "" {
		cfg.API.Secret = GenerateSecret()
	}
	// Store the legacy automatic-update preference once, so later Geo
	// schedule changes never change the filtering cadence.
	hours := cfg.Geo.FilterUpdateHours()
	cfg.Geo.AdFilterUpdateHours = &hours
	enabled := cfg.BuiltinAdFilterEnabled()
	cfg.Geo.AdFilterEnabled = &enabled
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

func (m *Manager) StateDir() string {
	dir, err := filepath.Abs(filepath.Dir(m.filePath))
	if err != nil {
		return ""
	}
	return dir
}

// CheckWebGeoDir confines directory changes from the web console to app storage.
func (m *Manager) CheckWebGeoDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("invalid Geo data directory")
	}
	stateDir := m.StateDir()
	rel, err := filepath.Rel(stateDir, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("invalid Geo data directory")
	}
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for part := rel; part != "."; part = filepath.Dir(part) {
		info, err := root.Lstat(part)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			return fmt.Errorf("invalid Geo data directory component")
		}
	}
	for _, name := range []string{"geosite.dat", "geoip.dat", "ad-filter.txt"} {
		info, err := root.Lstat(filepath.Join(rel, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("invalid Geo data file")
		}
	}
	return nil
}

func (m *Manager) Get() *FullConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return snapshotConfig(m.config)
}

// Startup and reload callbacks use the same representation of empty lists.
func snapshotConfig(cfg *FullConfig) *FullConfig {
	cp := *cfg
	cp.Server.Encrypted.TrustedProxies = slices.Clone(cfg.Server.Encrypted.TrustedProxies)
	cp.clonePolicies(cfg)
	cp.domesticCacheKey, cp.remoteCacheKey = "", ""
	cp.Advanced.FilterClients = slices.Clone(cfg.Advanced.FilterClients)
	for i := range cp.Advanced.FilterClients {
		client := &cp.Advanced.FilterClients[i]
		client.Addresses = slices.Clone(client.Addresses)
		client.Tags = slices.Clone(client.Tags)
		client.MACs = slices.Clone(client.MACs)
		client.Policy = client.Policy.copy()
	}
	if cp.Advanced.Cache.ClientTTLMax != nil {
		seconds := *cp.Advanced.Cache.ClientTTLMax
		cp.Advanced.Cache.ClientTTLMax = &seconds
	}
	cp.DNS.Domestic = append([]string{}, cfg.DNS.Domestic...)
	cp.DNS.Remote = append([]string{}, cfg.DNS.Remote...)
	cp.DNS.Bootstrap = append([]string{}, cfg.DNS.Bootstrap...)
	cp.Routing.Geosite.Remote = append([]string{}, cfg.Routing.Geosite.Remote...)
	cp.Routing.Geosite.Domestic = append([]string{}, cfg.Routing.Geosite.Domestic...)
	cp.Routing.Geoip.Domestic = append([]string(nil), cfg.Routing.Geoip.Domestic...)
	cp.Routing.Geoip.AdFilter = append([]string(nil), cfg.Routing.Geoip.AdFilter...)
	cp.Routing.Geoip.Remote = append([]string{}, cfg.Routing.Geoip.Remote...)
	cp.Geo.GeositeBackupURL = append([]string{}, cfg.Geo.GeositeBackupURL...)
	cp.Geo.GeoipBackupURL = append([]string{}, cfg.Geo.GeoipBackupURL...)
	cp.Geo.AdFilterBackupURL = append([]string{}, cfg.Geo.AdFilterBackupURL...)
	if cp.Geo.AdFilterUpdateHours != nil {
		hours := *cp.Geo.AdFilterUpdateHours
		cp.Geo.AdFilterUpdateHours = &hours
	}
	if cp.Geo.AdFilterEnabled != nil {
		enabled := *cp.Geo.AdFilterEnabled
		cp.Geo.AdFilterEnabled = &enabled
	}
	return &cp
}

func (m *Manager) Update(partial map[string]interface{}) error {
	m.mu.Lock()
	candidate := Clone(m.config)
	patchData, err := yaml.Marshal(partial)
	if err == nil {
		err = decodeConfig(patchData, candidate)
	}
	if err == nil {
		if candidate.Geo.AdFilterUpdateHours == nil {
			hours := m.config.Geo.FilterUpdateHours()
			candidate.Geo.AdFilterUpdateHours = &hours
		}
		if candidate.Geo.AdFilterEnabled == nil {
			enabled := m.config.BuiltinAdFilterEnabled()
			candidate.Geo.AdFilterEnabled = &enabled
		}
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
		fn(snapshotConfig(candidate))
	}
	return nil
}
func (m *Manager) Reload() error {
	if err := m.Load(); err != nil {
		return err
	}
	m.mu.RLock()
	callbacks := append([]func(*FullConfig){}, m.onChange...)
	cfg := snapshotConfig(m.config)
	m.mu.RUnlock()
	for _, fn := range callbacks {
		fn(snapshotConfig(cfg))
	}
	return nil
}
func Clone(cfg *FullConfig) *FullConfig {
	data, _ := json.Marshal(cfg)
	var cp FullConfig
	_ = json.Unmarshal(data, &cp)
	cp.clientPolicies = newClientPolicyIndex(&cp)
	cp.domesticCacheKey = upstreamCacheKey(cp.DNS.Domestic)
	cp.remoteCacheKey = upstreamCacheKey(cp.DNS.Remote)
	return &cp
}

func upstreamCacheKey(group []string) string {
	digest := sha256.Sum256([]byte(strings.Join(group, "\x00")))
	return hex.EncodeToString(digest[:])
}

func (c *FullConfig) UpstreamCacheKey(group []string) string {
	switch {
	case c.domesticCacheKey != "" && slices.Equal(c.DNS.Domestic, group):
		return c.domesticCacheKey
	case c.remoteCacheKey != "" && slices.Equal(c.DNS.Remote, group):
		return c.remoteCacheKey
	default:
		return upstreamCacheKey(group)
	}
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

// Keep whole-second retention settings portable across 32- and 64-bit targets.
const MaxQueryRetentionSeconds = math.MaxInt32

func Validate(c *FullConfig) error {
	if err := c.Server.Encrypted.validate(); err != nil {
		return err
	}
	if c.Log.QueryHistorySizeMB < 0 || c.Log.QueryHistorySizeMB > 1024 {
		return fmt.Errorf("query_history_size_mb must be between 0 and 1024")
	}
	if c.Log.QueryRetention < 0 || c.Log.QueryRetention > MaxQueryRetentionSeconds {
		return fmt.Errorf("invalid query history retention")
	}
	switch c.Log.QueryPrivacy {
	case "", "full", "redacted", "off":
	default:
		return fmt.Errorf("invalid query privacy mode")
	}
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
	if c.Advanced.Cache.RedirectTTL > math.MaxInt32 || (c.Advanced.Cache.ClientTTLMax != nil && *c.Advanced.Cache.ClientTTLMax > math.MaxInt32) {
		return fmt.Errorf("DNS TTL must be an integer between 0 and 2147483647")
	}
	if err := validateFilterClients(c.Advanced.FilterClients); err != nil {
		return err
	}
	if err := c.validateProtection(); err != nil {
		return err
	}
	if err := c.Advanced.validateClientPolicies(); err != nil {
		return err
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
			if err := ValidateUpstream(addr); err != nil {
				return err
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
	if hours := c.Geo.FilterUpdateHours(); hours < 0 || hours > 168 {
		return fmt.Errorf("filter update interval must be between 0 and 168 hours")
	}
	if c.Geo.FilterRuleLimit < 0 || c.Geo.FilterRuleLimit > filters.MaxSubscriptionRules {
		return fmt.Errorf("filter_rule_limit must be between 0 and %d", filters.MaxSubscriptionRules)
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

func ValidateUpstream(addr string) error {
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
