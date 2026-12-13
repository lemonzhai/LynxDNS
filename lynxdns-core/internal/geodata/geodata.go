package geodata

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
)

type GeoStatus struct {
	Loaded          bool      `json:"loaded"`
	Version         string    `json:"version"`
	LastUpdate      time.Time `json:"last_update"`
	SizeBytes       int64     `json:"size_bytes"`
	CategoriesCount int       `json:"categories_count,omitempty"`
	EntriesCount    int       `json:"entries_count,omitempty"`
	RuleCount       int       `json:"rule_count,omitempty"`
	UpdateStatus    string    `json:"update_status"`
}

type DownloadProgress struct {
	Target      string `json:"target"`
	Status      string `json:"status"`
	URL         string `json:"url"`
	Percent     int    `json:"percent"`
	Downloaded  int64  `json:"downloaded_bytes"`
	Total       int64  `json:"total_bytes"`
	SpeedBPS    int64  `json:"speed_bps"`
	SourceIndex int    `json:"source_index"`
	SourceTotal int    `json:"source_total"`
	Message     string `json:"message,omitempty"`
}

type Manager struct {
	mu             sync.RWMutex
	dataDir        string
	geosite        atomic.Pointer[GeoSiteMatcher]
	adFilter       atomic.Pointer[filters.RuleSet]
	geoLoadMu      sync.Mutex
	adFilterLoadMu sync.Mutex
	filterLists    *filters.Store
	geositeStatus  GeoStatus
	geoipStatus    GeoStatus
	adFilterStatus GeoStatus
	progress       map[string]*DownloadProgress
	historyMu      sync.RWMutex
	history        []UpdateHistoryEntry
}

func (m *Manager) SetFilterLists(store *filters.Store) { m.filterLists = store }

func (m *Manager) FilterLists() *filters.Store { return m.filterLists }

func NewManager(dataDir string) *Manager {
	return &Manager{
		dataDir:        dataDir,
		geositeStatus:  GeoStatus{UpdateStatus: "idle"},
		geoipStatus:    GeoStatus{UpdateStatus: "idle"},
		adFilterStatus: GeoStatus{UpdateStatus: "idle"},
		progress:       make(map[string]*DownloadProgress),
		history:        loadUpdateHistory(dataDir),
	}
}

func (m *Manager) LoadGeosite(path string) error {
	return m.InstallGeo("geosite", path, nil)
}

func (m *Manager) LoadGeoip(path string) error {
	return m.InstallGeo("geoip", path, nil)
}

// InstallGeo builds the entire replacement outside the reader lock. A non-nil
// commit installs a synchronized download on disk before readers can use it.
func (m *Manager) InstallGeo(target, path string, commit func() (bool, error)) error {
	m.geoLoadMu.Lock()
	defer m.geoLoadMu.Unlock()

	var status *GeoStatus
	switch target {
	case "geosite":
		status = &m.geositeStatus
	case "geoip":
		status = &m.geoipStatus
	default:
		return fmt.Errorf("unknown Geo data target %q", target)
	}
	m.mu.Lock()
	status.UpdateStatus = "updating"
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		status.UpdateStatus = "idle"
		m.mu.Unlock()
	}()

	data, info, err := readData(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", target, err)
	}
	next := GeoStatus{
		Loaded:       true,
		Version:      info.ModTime().Format("2006010215"),
		LastUpdate:   info.ModTime(),
		SizeBytes:    info.Size(),
		UpdateStatus: "idle",
	}
	var matcher *GeoSiteMatcher
	if target == "geosite" {
		matcher, err = parseGeositeData(data)
		if err == nil {
			next.CategoriesCount = len(matcher.groups)
			for _, group := range matcher.groups {
				next.EntriesCount += group.entries
			}
		}
	} else {
		next.CategoriesCount, next.EntriesCount, err = countGeoIP(data)
	}
	if err != nil {
		return fmt.Errorf("validate %s: %w", target, err)
	}
	if next.EntriesCount == 0 {
		return fmt.Errorf("empty or invalid %s data", target)
	}
	if commit != nil {
		ok, err := commit()
		if !ok {
			if err == nil {
				return fmt.Errorf("%s file was not installed", target)
			}
			return err
		}
		if err != nil {
			xlog.Warn("%s installed but directory synchronization failed: %v", target, err)
		}
	}

	m.mu.Lock()
	if matcher != nil {
		m.geosite.Store(matcher)
	}
	*status = next
	m.mu.Unlock()
	xlog.Info("%s loaded: %d categories, %d entries", target, next.CategoriesCount, next.EntriesCount)
	return nil
}

func (m *Manager) LoadAdFilter(path string) error {
	m.adFilterLoadMu.Lock()
	defer m.adFilterLoadMu.Unlock()
	m.mu.Lock()
	m.adFilterStatus.UpdateStatus = "updating"
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.adFilterStatus.UpdateStatus = "idle"
		m.mu.Unlock()
	}()

	matcher, info, err := prepareAdFilter(path)
	if err != nil {
		return err
	}
	m.publishAdFilter(matcher, info)
	return nil
}

func prepareAdFilter(path string) (*filters.RuleSet, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open ad filter: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("read ad filter file metadata: %w", err)
	}
	if info.Size() == 0 || info.Size() > MaxDataSize {
		return nil, nil, fmt.Errorf("invalid ad filter size: %d bytes", info.Size())
	}
	data := &io.LimitedReader{R: f, N: MaxDataSize + 1}
	matcher, err := filters.ParseListReader(data)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid ad filter: %w", err)
	}
	if data.N == 0 {
		return nil, nil, fmt.Errorf("ad filter exceeds %d bytes", MaxDataSize)
	}
	return matcher, info, nil
}

// InstallAdFilter validates a staged download once and publishes that same
// immutable index only after replacement of the persistent file.
func (m *Manager) InstallAdFilter(staged string, commit func() (bool, error)) error {
	m.adFilterLoadMu.Lock()
	defer m.adFilterLoadMu.Unlock()
	matcher, info, err := prepareAdFilter(staged)
	if err != nil {
		return err
	}
	committed, err := commit()
	if !committed {
		return err
	}
	m.publishAdFilter(matcher, info)
	if err != nil {
		xlog.Warn("ad filter installed but directory synchronization failed: %v", err)
	}
	return nil
}

func (m *Manager) publishAdFilter(matcher *filters.RuleSet, info os.FileInfo) {
	m.mu.Lock()
	m.adFilter.Store(matcher)
	m.adFilterStatus.Loaded = true
	m.adFilterStatus.LastUpdate = info.ModTime()
	m.adFilterStatus.SizeBytes = info.Size()
	m.adFilterStatus.RuleCount = matcher.Count()
	m.mu.Unlock()

	xlog.Info("Ad filter loaded: %d rules", matcher.Count())
}

// MatchedGeosite returns the first matching category in configuration order.
func (m *Manager) MatchedGeosite(domain string, categories []string) string {
	if len(categories) == 0 {
		return ""
	}
	return m.GeositeSnapshot().MatchedGeosite(domain, categories)
}

// GeositeSnapshot pins an immutable matcher for request/answer classification.
// LoadGeosite publishes only fully validated replacements.
func (m *Manager) GeositeSnapshot() *GeoSiteMatcher {
	if m == nil {
		return nil
	}
	return m.geosite.Load()
}

func (m *Manager) HasGeositeCategories(categories []string) bool {
	return m.GeositeSnapshot().HasGeositeCategories(categories)
}

// GeositeCategories returns the nonempty categories of the active matcher.
func (m *Manager) GeositeCategories() (loaded bool, names []string) {
	snapshot := m.GeositeSnapshot()
	if snapshot == nil {
		return false, []string{}
	}
	names = make([]string, 0, len(snapshot.groups))
	for name, group := range snapshot.groups {
		if group.entries > 0 {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return true, names
}

func (m *Manager) AdFilterRules() *filters.RuleSet {
	return m.adFilter.Load()
}

// MatchedAdFilter reports a block for a name in the built-in list.
func (m *Manager) MatchedAdFilter(domain string) string {
	var store *filters.Store
	decision := store.Evaluation(m.AdFilterRules(), nil, filters.Client{}).Decide(domain, dns.TypeA)
	if decision.Action == filters.ActionBlock {
		return decision.Rule
	}
	return ""
}

func (m *Manager) GetGeositeStatus() GeoStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.geositeStatus
}

func (m *Manager) GetGeoipStatus() GeoStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.geoipStatus
}

func (m *Manager) GetAdFilterStatus() GeoStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.adFilterStatus
}

func (m *Manager) SetProgress(target string, p *DownloadProgress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progress[target] = p
}

func (m *Manager) GetProgress(target string) *DownloadProgress {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if p, ok := m.progress[target]; ok {
		cp := *p
		return &cp
	}
	return nil
}

func (m *Manager) GetAllProgress() map[string]*DownloadProgress {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]*DownloadProgress)
	for k, v := range m.progress {
		cp := *v
		result[k] = &cp
	}
	return result
}

func (m *Manager) ClearProgress(target string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.progress, target)
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

func (m *Manager) EnsureDataDir() error {
	return os.MkdirAll(m.dataDir, 0755)
}

func (m *Manager) GeositePath() string {
	return filepath.Join(m.dataDir, "geosite.dat")
}

func (m *Manager) GeoipPath() string {
	return filepath.Join(m.dataDir, "geoip.dat")
}

func (m *Manager) AdFilterPath() string {
	return filepath.Join(m.dataDir, "ad-filter.txt")
}

func (m *Manager) LoadAll() error {
	if err := m.EnsureDataDir(); err != nil {
		return err
	}

	geositePath := m.GeositePath()
	if _, err := os.Stat(geositePath); err == nil {
		if err := m.LoadGeosite(geositePath); err != nil {
			xlog.Warn("failed to load GeoSite: %v", err)
		}
	}

	geoipPath := m.GeoipPath()
	if _, err := os.Stat(geoipPath); err == nil {
		if err := m.LoadGeoip(geoipPath); err != nil {
			xlog.Warn("failed to load GeoIP: %v", err)
		}
	}

	adFilterPath := m.AdFilterPath()
	if _, err := os.Stat(adFilterPath); err == nil {
		if err := m.LoadAdFilter(adFilterPath); err != nil {
			xlog.Warn("failed to load ad filter: %v", err)
		}
	}

	return nil
}

const MaxDataSize int64 = 64 << 20

func readData(path string) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxDataSize {
		return nil, nil, fmt.Errorf("invalid Geo data file size or type: %d bytes", info.Size())
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, nil, err
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, nil, fmt.Errorf("Geo data file changed while loading")
	}
	return data, info, nil
}

// ValidateFile parses downloaded data without replacing the active matcher.
func ValidateFile(target, path string) error {
	m := NewManager("")
	switch target {
	case "geosite":
		return m.LoadGeosite(path)
	case "geoip":
		return m.LoadGeoip(path)
	case "ad_filter":
		return m.LoadAdFilter(path)
	}
	return fmt.Errorf("invalid data target")
}
