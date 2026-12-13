package filters

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/lynxdns/lynxdns-core/internal/storage"
)

type Kind string

const (
	Block         Kind = "block"
	Threat        Kind = "threat"
	Adult         Kind = "adult"
	Allow         Kind = "allow"
	maxDownload        = 16 << 20
	largeDownload      = 64 << 20
	maxCacheBytes      = 256 << 20
)

// MaxSources limits how many subscriptions a profile can store.
const MaxSources = 24

var (
	ErrInvalid   = errors.New("invalid list name, type or HTTP(S) URL")
	ErrDuplicate = errors.New("this URL already exists in the list")
	ErrNotFound  = errors.New("filter list not found")
	ErrBusy      = errors.New("a filter update is already running")
	ErrLimit     = errors.New("up to 24 DNS list sources are supported")
)

type SourceInput struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Kind    Kind   `json:"kind"`
	Enabled bool   `json:"enabled"`
}

type Source struct {
	ID string `json:"id"`
	SourceInput
	revision uint64
}

type SourceStatus struct {
	Source
	Count       int                `json:"rule_count"`
	UpdatedAt   *time.Time         `json:"updated_at"`
	CachedBytes int64              `json:"cached_bytes,omitempty"`
	Skipped     int                `json:"skipped_lines,omitempty"`
	FirstIssue  *RuleError         `json:"first_skipped,omitempty"`
	Active      bool               `json:"active"`
	Updating    bool               `json:"updating"`
	Phase       string             `json:"phase,omitempty"`
	Error       string             `json:"error,omitempty"`
	ErrorDetail *subscriptionIssue `json:"error_detail,omitempty"`
}

type SubscriptionUsage struct {
	ActiveRules          int   `json:"active_rules"`
	ActiveRuleLimit      int   `json:"active_rule_limit"`
	CachedRules          int   `json:"cached_rules"`
	CachedBytes          int64 `json:"cached_bytes"`
	UncountedCachedLists int   `json:"uncounted_cached_lists"`
	UniquePlainRules     int   `json:"unique_plain_rules"`
	ComplexRules         int   `json:"complex_rules"`
	EstimatedActiveBytes int64 `json:"estimated_active_bytes"`
	MaxSourceBytes       int64 `json:"max_source_bytes"`
	CachedByteLimit      int64 `json:"cached_byte_limit"`
}

type sourceFailure struct {
	code   string
	detail *subscriptionIssue
}

type subscriptionIssue struct {
	Reason     string             `json:"reason"`
	HTTPStatus int                `json:"http_status,omitempty"`
	Capacity   *capacityShortfall `json:"capacity,omitempty"`
}

type capacityShortfall struct {
	RequestedRules int `json:"requested_rules"`
	AvailableRules int `json:"available_rules"`
}

func (issue *subscriptionIssue) Error() string {
	if issue.HTTPStatus != 0 {
		return fmt.Sprintf("filter download returned HTTP %d", issue.HTTPStatus)
	}
	return issue.Reason
}

type refreshRequest struct {
	id         string
	revision   uint64
	loadCached bool
}

type liveSubscription struct {
	name  string
	kind  Kind
	rules *RuleSet
}

type liveLists struct {
	addressRules  bool
	threat, adult *liveLists
	lists         []liveSubscription
	custom        *CustomRules
	plain         [plainBucketCount]*sharedPlainBucket
	plainAllow    bool
	plainBlock    bool
	plainKeys     int
	plainBytes    int64
	plainOnly     bool
	plainMemo     [plainBucketCount]plainMemoSlot
}

type CustomConfig struct {
	Text       string     `json:"text"`
	Count      int        `json:"rule_count"`
	Issue      *RuleError `json:"issue,omitempty"`
	Skipped    int        `json:"skipped_lines,omitempty"`
	FirstIssue *RuleError `json:"first_skipped,omitempty"`
}

type Store struct {
	dir          string
	client       *http.Client
	mu           sync.Mutex
	sources      []Source
	cache        map[string]cacheMetadata
	active       map[string]*RuleSet
	errors       map[string]sourceFailure
	refreshQueue []refreshRequest // Includes the in-flight source at the head.
	cancelFetch  context.CancelFunc
	live         atomic.Pointer[liveLists]
	custom       *CustomRules
	config       CustomConfig
	options      StoreOptions
}

type StoreOptions struct {
	MaxActiveRules int
	LegacyIndex    bool
}

func Open(dir string) (*Store, error) {
	return OpenWithOptions(dir, StoreOptions{})
}

func OpenWithOptions(dir string, options StoreOptions) (*Store, error) {
	if options.MaxActiveRules < 0 || options.MaxActiveRules > MaxSubscriptionRules {
		return nil, errors.New("invalid DNS subscription rule limit")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{
		dir:     dir,
		options: options,
		cache:   make(map[string]cacheMetadata),
		active:  make(map[string]*RuleSet),
		errors:  make(map[string]sourceFailure),
	}
	s.client = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !validURL(req.URL) {
			return ErrInvalid
		}
		return nil
	}}
	data, err := os.ReadFile(filepath.Join(dir, "sources.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if json.Unmarshal(data, &s.sources) != nil || len(s.sources) > MaxSources {
			return nil, errors.New("invalid filter list configuration")
		}
		seen := make(map[string]bool)
		for _, source := range s.sources {
			if !validID(source.ID) || seen[source.ID] || validateInput(source.SourceInput) != nil {
				return nil, errors.New("invalid filter list configuration")
			}
			seen[source.ID] = true
			s.restoreOnOpen(source)
		}
	}
	s.loadCustom()
	s.publish()
	s.mu.Lock()
	for _, source := range s.sources {
		s.refreshIfNeededLocked(source)
	}
	s.mu.Unlock()
	return s, nil
}

func (s *Store) ruleLimit() int {
	if s.options.MaxActiveRules == 0 {
		return maxRules
	}
	return s.options.MaxActiveRules
}

func (s *Store) sourceByteLimit() int64 {
	if s.ruleLimit() > maxRules {
		return largeDownload
	}
	return maxDownload
}

func (s *Store) restoreOnOpen(source Source) {
	if !source.Enabled {
		meta, err := s.readCacheMetadata(source)
		if err == nil {
			s.cache[source.ID] = meta
		} else if !errors.Is(err, os.ErrNotExist) {
			s.errors[source.ID] = sourceFailure{code: "cache_unavailable"}
		}
		return
	}
	cache, err := s.readCache(source)
	if err == nil {
		s.restoreCachedLocked(source, cache)
	} else if !errors.Is(err, os.ErrNotExist) {
		s.errors[source.ID] = sourceFailure{code: "cache_unavailable"}
	}
}

func (s *Store) customPath() string { return filepath.Join(s.dir, "custom-rules.txt") }

func (s *Store) loadCustom() {
	f, err := os.Open(s.customPath())
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		s.config.Issue = &RuleError{Reason: "storage"}
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxCustomBytes+1))
	if err != nil {
		s.config.Issue = &RuleError{Reason: "storage"}
		return
	}
	if len(data) > MaxCustomBytes {
		s.config.Issue = &RuleError{Reason: "text_limit"}
		return
	}
	s.config.Text = string(data)
	s.custom, s.config.Issue = compileCustomRules(s.config.Text, true)
	if s.custom != nil {
		s.config.Count = s.custom.Count()
		s.config.Skipped, s.config.FirstIssue = s.custom.skipped, s.custom.firstIssue
	}
}

func (s *Store) Custom() CustomConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config
}

func (s *Store) SaveCustom(text string) error {
	rules, issue := CompileCustomRules(text)
	if issue != nil {
		return issue
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := storage.WriteFile(s.customPath(), []byte(text)); err != nil {
		return err
	}
	s.custom = rules
	s.config = CustomConfig{Text: text, Count: rules.Count(), Skipped: rules.skipped, FirstIssue: rules.firstIssue}
	s.publish()
	return nil
}

func validID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 24 && err == nil && strings.ToLower(id) == id
}

func validURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func validKind(kind Kind) bool {
	return kind == Block || kind == Allow || kind == Threat || kind == Adult
}

func validateInput(input SourceInput) error {
	u, err := url.Parse(input.URL)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 80 || len(input.URL) > 2048 || err != nil || !validURL(u) || !validKind(input.Kind) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) List() []SourceStatus {
	rows, _ := s.Status()
	return rows
}

// Status counts only the current active subscription indexes against the limit.
func (s *Store) Status() ([]SourceStatus, SubscriptionUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	usage := SubscriptionUsage{ActiveRuleLimit: s.ruleLimit(), MaxSourceBytes: s.sourceByteLimit(), CachedByteLimit: maxCacheBytes}
	if active := s.live.Load(); active != nil {
		for _, index := range []*liveLists{active, active.threat, active.adult} {
			if index != nil {
				usage.UniquePlainRules += index.plainKeys
				usage.EstimatedActiveBytes += index.plainBytes
			}
		}
	}
	out := make([]SourceStatus, 0, len(s.sources))
	for _, source := range s.sources {
		position := s.refreshPosition(source.ID)
		failure := s.errors[source.ID]
		rules := s.active[source.ID]
		status := SourceStatus{
			Source: source, Active: rules != nil, Updating: position >= 0,
			Error: failure.code, ErrorDetail: failure.detail,
		}
		usage.ActiveRules += rules.Count()
		if rules != nil {
			status.Skipped, status.FirstIssue = rules.skipped, rules.firstIssue
			usage.ComplexRules += len(rules.rules)
			usage.EstimatedActiveBytes += int64(cap(rules.rules))*96 + int64(len(rules.exact)+len(rules.suffix)+len(rules.shortcuts))*48
		}
		switch {
		case position == 0:
			status.Phase = "downloading"
			if s.refreshQueue[0].loadCached {
				status.Phase = "loading"
			}
		case position > 0:
			status.Phase = "pending"
		}
		if cache, ok := s.cache[source.ID]; ok {
			status.Count = cache.Count
			status.UpdatedAt = &cache.UpdatedAt
			status.CachedBytes = cache.Bytes
			usage.CachedRules += cache.Count
			usage.CachedBytes += cache.Bytes
			if cache.Count == 0 {
				usage.UncountedCachedLists++
			}
		}
		out = append(out, status)
	}
	return out, usage
}

func (s *Store) Save(id string, input SourceInput) (Source, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.URL = strings.TrimSpace(input.URL)
	if err := validateInput(input); err != nil {
		return Source{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, source := range s.sources {
		if source.ID != id && source.Kind == input.Kind && source.URL == input.URL {
			return Source{}, ErrDuplicate
		}
	}
	next := slices.Clone(s.sources)
	i := s.index(id)
	if id == "" {
		if len(next) >= MaxSources {
			return Source{}, ErrLimit
		}
		var random [12]byte
		if _, err := rand.Read(random[:]); err != nil {
			return Source{}, err
		}
		id = hex.EncodeToString(random[:])
		i = len(next)
		next = append(next, Source{})
	} else if i < 0 {
		return Source{}, ErrNotFound
	}
	old := next[i]
	identityChanged := old.URL != input.URL || old.Kind != input.Kind
	intentChanged := identityChanged || old.Enabled != input.Enabled
	next[i] = Source{ID: id, SourceInput: input, revision: old.revision}
	if intentChanged {
		next[i].revision++
	}
	if err := s.saveSources(next); err != nil {
		return Source{}, err
	}
	if intentChanged {
		s.cancelSourceFetchLocked(id)
		delete(s.active, id)
		if s.errors[id].code != "cache_unavailable" || identityChanged {
			delete(s.errors, id)
		}
	}
	if identityChanged {
		delete(s.cache, id)
		_ = os.Remove(s.cachePath(id))
	}
	s.publish()
	if old.ID != "" && !old.Enabled && input.Enabled {
		s.refreshIfNeededLocked(next[i])
	}
	return next[i], nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return ErrNotFound
	}
	if err := s.saveSources(slices.Delete(slices.Clone(s.sources), i, i+1)); err != nil {
		return err
	}
	delete(s.cache, id)
	delete(s.active, id)
	delete(s.errors, id)
	s.cancelSourceFetchLocked(id)
	_ = os.Remove(s.cachePath(id))
	s.publish()
	return nil
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.sources, func(source Source) bool { return source.ID == id })
}

func (s *Store) saveSources(sources []Source) error {
	data, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	if err := storage.WriteFile(filepath.Join(s.dir, "sources.json"), data); err != nil {
		return err
	}
	s.sources = sources
	return nil
}

func (s *Store) publish() {
	state := s.snapshotLists("", nil)
	state.buildPlain(s.live.Load())
	s.live.Store(state)
}

func (s *Store) snapshotLists(candidateID string, candidate *RuleSet) *liveLists {
	state := &liveLists{custom: s.custom}
	for _, source := range s.sources {
		rules := s.active[source.ID]
		if source.ID == candidateID {
			rules = candidate
		}
		if rules != nil {
			index := state
			kind := source.Kind
			// Category indexes use their own buckets and memo. A cached decision
			// for one kind must never affect a client with that category disabled.
			if kind == Threat || kind == Adult {
				child := &state.threat
				if kind == Adult {
					child = &state.adult
				}
				if *child == nil {
					*child = &liveLists{}
				}
				index = *child
				kind = Block
			}
			index.lists = append(index.lists, liveSubscription{name: source.Name, kind: kind, rules: rules})
		}
	}
	return state
}

// prepareSnapshot releases the management lock for the shared index build.
// Recheck both source intent and the parent snapshot before committing.
func (s *Store) prepareSnapshot(source Source, rules *RuleSet) *liveLists {
	rules.reusePlainFrom(s.active[source.ID])
	for {
		parent := s.live.Load()
		state := s.snapshotLists(source.ID, rules)
		s.mu.Unlock()
		state.buildPlain(parent)
		s.mu.Lock()
		i := s.index(source.ID)
		if i < 0 || s.sources[i].revision != source.revision {
			return nil
		}
		if s.live.Load() == parent {
			return state
		}
	}
}

func (s *Store) StartRefresh(id string, kind Kind) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.refreshQueue) > 0 {
		return ErrBusy
	}
	if kind != "" && !validKind(kind) {
		return ErrInvalid
	}
	for _, source := range s.sources {
		if (id != "" && source.ID == id) || (id == "" && source.Enabled && (kind == "" || source.Kind == kind)) {
			s.enqueueLocked(refreshRequest{id: source.ID, revision: source.revision})
		}
	}
	if len(s.refreshQueue) == 0 && id != "" {
		return ErrNotFound
	}
	return nil
}

// RefreshIfNeeded also queues newly enabled sources while another download is in flight.
func (s *Store) RefreshIfNeeded(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		s.refreshIfNeededLocked(s.sources[i])
	}
}

func (s *Store) refreshIfNeededLocked(source Source) {
	if request, ok := s.requestIfNeededLocked(source); ok {
		s.enqueueLocked(request)
	}
}

func (s *Store) requestIfNeededLocked(source Source) (refreshRequest, bool) {
	id := source.ID
	meta, cached := s.cache[id]
	failure := s.errors[id].code
	active := s.active[id] != nil
	if !source.Enabled || failure == "rule_limit" || active && meta.Version == cacheVersion {
		return refreshRequest{}, false
	}
	return refreshRequest{
		id: id, revision: source.revision,
		loadCached: !active && (cached || failure == "cache_unavailable"),
	}, true
}

func (s *Store) refreshPosition(id string) int {
	return slices.IndexFunc(s.refreshQueue, func(request refreshRequest) bool { return request.id == id })
}

func (s *Store) enqueueLocked(request refreshRequest) {
	if s.refreshPosition(request.id) >= 0 {
		return
	}
	s.refreshQueue = append(s.refreshQueue, request)
	delete(s.errors, request.id)
	if len(s.refreshQueue) == 1 {
		go s.runRefreshQueue()
	}
}

func (s *Store) cancelSourceFetchLocked(id string) {
	if s.cancelFetch != nil && len(s.refreshQueue) != 0 && s.refreshQueue[0].id == id {
		s.cancelFetch()
	}
}

func (s *Store) runRefreshQueue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.refreshQueue) > 0 {
		request := s.refreshQueue[0]
		i := s.index(request.id)
		if i < 0 {
			s.refreshQueue = s.refreshQueue[1:]
			continue
		}
		source := s.sources[i]
		if source.revision != request.revision {
			if next, ok := s.requestIfNeededLocked(source); ok {
				s.refreshQueue[0] = next
				delete(s.errors, request.id)
			} else {
				s.refreshQueue = s.refreshQueue[1:]
			}
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.cancelFetch = cancel
		s.mu.Unlock()
		var cache cachedRules
		var err error
		if request.loadCached {
			cache, err = s.readCache(source)
		} else {
			cache, err = s.download(ctx, source)
		}
		cancel()
		s.mu.Lock()
		s.cancelFetch = nil
		i = s.index(request.id)
		if i < 0 || s.sources[i].revision != request.revision {
			cache.stage.Discard()
			// Reconcile the request against the new source intent at the head.
			continue
		}
		var state *liveLists
		if err == nil && source.Enabled && s.fitsActiveLimitLocked(source, cache.Count) {
			state = s.prepareSnapshot(source, cache.rules)
			if state == nil {
				cache.stage.Discard()
				continue
			}
		}
		if request.loadCached {
			if err != nil {
				delete(s.cache, request.id)
				s.refreshQueue[0].loadCached = false
				continue
			}
			if s.restoreCachedLocked(source, cache) {
				s.live.Store(state)
				if cache.Version < cacheVersion {
					s.refreshQueue[0].loadCached = false
					continue
				}
			}
		} else {
			s.finishRefreshLocked(source, cache, state, err)
		}
		s.refreshQueue = s.refreshQueue[1:]
	}
}

func (s *Store) restoreCachedLocked(source Source, cache cachedRules) bool {
	s.cache[source.ID] = cache.cacheMetadata
	if !s.fitsActiveLimitLocked(source, cache.Count) {
		return false
	}
	s.active[source.ID] = cache.rules
	delete(s.errors, source.ID)
	return true
}

func (s *Store) finishRefreshLocked(source Source, cache cachedRules, state *liveLists, err error) {
	defer cache.stage.Discard()
	if err != nil {
		var disk *os.PathError
		if errors.As(err, &disk) {
			s.errors[source.ID] = sourceFailure{code: "storage_failed"}
			return
		}
		s.errors[source.ID] = sourceFailure{code: "download_failed", detail: describeDownloadError(err)}
		return
	}
	if !s.fitsActiveLimitLocked(source, cache.Count) {
		return
	}
	remaining := int64(maxCacheBytes)
	for id, meta := range s.cache {
		if id != source.ID {
			remaining -= meta.Bytes
		}
	}
	if cache.stage.Size > remaining {
		s.errors[source.ID] = sourceFailure{code: "storage_limit"}
		return
	}
	committed, err := cache.stage.Publish()
	if !committed {
		s.errors[source.ID] = sourceFailure{code: "storage_failed"}
		return
	}
	cache.Bytes = cache.stage.Size
	s.cache[source.ID] = cache.cacheMetadata
	if source.Enabled {
		s.active[source.ID] = cache.rules
	}
	delete(s.errors, source.ID)
	if err != nil {
		s.errors[source.ID] = sourceFailure{code: "storage_sync_failed"}
	}
	if state != nil {
		s.live.Store(state)
	}
}

func (s *Store) fitsActiveLimitLocked(source Source, count int) bool {
	if !source.Enabled {
		return true
	}
	available := s.ruleLimit()
	for other, rules := range s.active {
		if other != source.ID {
			available -= rules.Count()
		}
	}
	if count > available {
		s.errors[source.ID] = sourceFailure{
			code: "rule_limit",
			detail: &subscriptionIssue{
				Reason: "rule_limit", Capacity: &capacityShortfall{RequestedRules: count, AvailableRules: available},
			},
		}
		return false
	}
	return true
}

func (s *Store) subscriptionOptions(source Source, downloading bool) listBuildOptions {
	return listBuildOptions{
		ruleLimit: s.ruleLimit(), compact: !s.options.LegacyIndex,
		limitPatterns: downloading, allowList: source.Kind == Allow,
	}
}

func (s *Store) download(ctx context.Context, source Source) (cachedRules, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return cachedRules{}, err
	}
	resp, err := s.client.Do(request)
	if err != nil {
		return cachedRules{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cachedRules{}, &subscriptionIssue{Reason: "http_status", HTTPStatus: resp.StatusCode}
	}
	maxBytes := s.sourceByteLimit()
	if resp.ContentLength > maxBytes {
		return cachedRules{}, &subscriptionIssue{Reason: "size_limit"}
	}
	raw, err := os.CreateTemp(s.dir, ".subscription-input-*")
	if err != nil {
		return cachedRules{}, err
	}
	defer os.Remove(raw.Name())
	defer raw.Close()
	digest := sha256.New()
	count, err := io.Copy(io.MultiWriter(raw, digest), io.LimitReader(resp.Body, maxBytes+1))
	if count > maxBytes {
		return cachedRules{}, &subscriptionIssue{Reason: "size_limit"}
	}
	if err != nil {
		return cachedRules{}, err
	}
	if _, err := raw.Seek(0, io.SeekStart); err != nil {
		return cachedRules{}, err
	}
	rules, err := parseListReader(raw, s.subscriptionOptions(source, true))
	if err != nil {
		var issue *RuleError
		if errors.As(err, &issue) {
			switch issue.Reason {
			case "rule_limit":
				return cachedRules{}, &subscriptionIssue{Reason: "list_rule_limit"}
			case "pattern_limit":
				return cachedRules{}, &subscriptionIssue{Reason: "list_pattern_limit"}
			}
		}
		return cachedRules{}, &subscriptionIssue{Reason: "invalid_list"}
	}
	if err := ctx.Err(); err != nil {
		return cachedRules{}, err
	}
	cache := cachedRules{
		cacheMetadata: cacheMetadata{
			Version: cacheVersion, URL: source.URL, Kind: source.Kind,
			UpdatedAt: time.Now().UTC(), Count: rules.Count(), SHA256: hex.EncodeToString(digest.Sum(nil)),
		},
		rules: rules,
	}
	if _, err := raw.Seek(0, io.SeekStart); err != nil {
		return cachedRules{}, err
	}
	cache.stage, err = s.stageCache(source.ID, cache.cacheMetadata, raw)
	return cache, err
}

func describeDownloadError(err error) *subscriptionIssue {
	var issue *subscriptionIssue
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var netErr net.Error
	switch {
	case errors.As(err, &issue):
		return issue
	case errors.As(err, &dnsErr):
		return &subscriptionIssue{Reason: "dns"}
	case errors.As(err, &certErr):
		return &subscriptionIssue{Reason: "certificate"}
	case errors.As(err, &netErr) && netErr.Timeout():
		return &subscriptionIssue{Reason: "timeout"}
	case errors.Is(err, ErrInvalid):
		return &subscriptionIssue{Reason: "redirect"}
	default:
		return &subscriptionIssue{Reason: "connection"}
	}
}
