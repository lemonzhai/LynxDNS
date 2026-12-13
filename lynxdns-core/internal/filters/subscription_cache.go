package filters

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/storage"
)

// Keep the V2 payload readable by older binaries. New files record the count
// before the payload so a disabled source can report it without compiling.
const cacheVersion = 2

const maxCacheHeader = 16 << 10

var errInvalidCache = errors.New("invalid cached rules")

type cacheMetadata struct {
	Version   int       `json:"version"`
	URL       string    `json:"url"`
	Kind      Kind      `json:"kind"`
	UpdatedAt time.Time `json:"updated_at"`
	Count     int       `json:"rule_count,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Bytes     int64     `json:"-"`
}

func (m cacheMetadata) matches(source Source) bool {
	return m.Version >= 0 && m.Version <= cacheVersion && m.URL == source.URL &&
		m.Kind == source.Kind && !m.UpdatedAt.IsZero() && m.Count >= 0 && m.Count <= MaxSubscriptionRules
}

type cachedRules struct {
	cacheMetadata
	Text  []byte          `json:"text,omitempty"`
	Block map[string]bool `json:"block,omitempty"` // Version 0 and 1 caches.
	Allow map[string]bool `json:"allow,omitempty"`
	rules *RuleSet
	stage *storage.StagedFile
}

func (s *Store) cachePath(id string) string { return filepath.Join(s.dir, id+".json.gz") }

func (s *Store) readCacheFile(id string, read func(io.Reader) error) (int64, error) {
	f, err := os.Open(s.cachePath(id))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	return info.Size(), read(z)
}

func (s *Store) readCacheMetadata(source Source) (cacheMetadata, error) {
	var meta cacheMetadata
	size, err := s.readCacheFile(source.ID, func(r io.Reader) error {
		dec := json.NewDecoder(io.LimitReader(r, maxCacheHeader))
		_, err := readCacheHeader(dec, source, &meta)
		return err
	})
	meta.Bytes = size
	return meta, err
}

func readCacheHeader(dec *json.Decoder, source Source, meta *cacheMetadata) (any, error) {
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errInvalidCache
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value any
		switch key {
		case "version":
			value = &meta.Version
		case "url":
			value = &meta.URL
		case "kind":
			value = &meta.Kind
		case "updated_at":
			value = &meta.UpdatedAt
		case "rule_count":
			value = &meta.Count
		case "sha256":
			value = &meta.SHA256
		case "text", "block", "allow":
			if meta.matches(source) {
				return key, nil
			}
			return nil, errInvalidCache
		default:
			value = new(json.RawMessage)
		}
		if err := dec.Decode(value); err != nil {
			return nil, err
		}
	}
	return nil, errInvalidCache
}

var errLegacyCache = errors.New("legacy filter cache layout")
var errCachedOverLimit = errors.New("cached rules exceed the configured capacity")

func (s *Store) readCache(source Source) (cachedRules, error) {
	var cache cachedRules
	size, err := s.readCacheFile(source.ID, func(r io.Reader) error {
		limit := &io.LimitedReader{R: r, N: maxCacheHeader}
		dec := json.NewDecoder(limit)
		key, err := readCacheHeader(dec, source, &cache.cacheMetadata)
		if err != nil || key != "text" || cache.Version < cacheVersion {
			return errLegacyCache
		}
		if cache.Count > s.ruleLimit() {
			return errCachedOverLimit
		}
		// The JSON decoder may already have read part of the base64 payload.
		maxBytes := s.sourceByteLimit()
		limit.N += 2*maxBytes + 1 - maxCacheHeader
		tail := bufio.NewReader(io.MultiReader(dec.Buffered(), limit))
		if !cacheToken(tail, ':') || !cacheToken(tail, '"') {
			return errInvalidCache
		}
		quoted := &cacheStringReader{input: tail}
		data := &io.LimitedReader{R: base64.NewDecoder(base64.StdEncoding, quoted), N: maxBytes + 1}
		digest := sha256.New()
		var input io.Reader = data
		if cache.SHA256 != "" {
			input = io.TeeReader(data, digest)
		}
		cache.rules, err = parseListReader(input, s.subscriptionOptions(source, false))
		if err != nil || data.N == 0 || !quoted.closed || !cacheToken(tail, '}') {
			return errInvalidCache
		}
		if !cacheEnd(tail) || limit.N == 0 {
			return errInvalidCache
		}
		// The digest protects the source text. The stored count is only a
		// hint: an upgraded parser may now understand additional rules.
		if cache.SHA256 != "" && cache.SHA256 != hex.EncodeToString(digest.Sum(nil)) {
			return errInvalidCache
		}
		return nil
	})
	if errors.Is(err, errLegacyCache) {
		return s.readLegacyCache(source)
	}
	if errors.Is(err, errCachedOverLimit) {
		cache.Bytes = size
		return cache, nil // The caller reports the capacity error without building an index.
	}
	if err != nil {
		return cachedRules{}, err
	}
	cache.Bytes, cache.Count = size, cache.rules.Count()
	return cache, nil
}

func cacheEnd(r *bufio.Reader) bool {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return err == io.EOF
		}
		switch b {
		case ' ', '\t', '\r', '\n':
		default:
			return false
		}
	}
}

func cacheToken(r *bufio.Reader, want byte) bool {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return false
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		}
		return b == want
	}
}

type cacheStringReader struct {
	input  *bufio.Reader
	closed bool
}

func (r *cacheStringReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, io.EOF
	}
	for i := range p {
		b, err := r.input.ReadByte()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return i, err
		}
		if b == '"' {
			r.closed = true
			return i, io.EOF
		}
		p[i] = b
	}
	return len(p), nil
}

func (s *Store) readLegacyCache(source Source) (cachedRules, error) {
	var cache cachedRules
	maximum := 2 * s.sourceByteLimit()
	size, err := s.readCacheFile(source.ID, func(r io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(r, maximum+1))
		if err != nil {
			return err
		}
		if int64(len(data)) > maximum || json.Unmarshal(data, &cache) != nil || !cache.matches(source) {
			return errInvalidCache
		}
		return nil
	})
	if err != nil {
		return cachedRules{}, err
	}
	if cache.Version < cacheVersion {
		cache.rules = restoreLegacyRules(cache.Block, cache.Allow)
	} else {
		// A V2 file with reordered JSON fields takes this compatibility
		// path. It must pass the same digest check as the streaming reader.
		if cache.SHA256 != "" {
			digest := sha256.Sum256(cache.Text)
			if cache.SHA256 != hex.EncodeToString(digest[:]) {
				return cachedRules{}, errInvalidCache
			}
		}
		cache.rules, err = parseListReader(bytes.NewReader(cache.Text), s.subscriptionOptions(source, false))
	}
	count := cache.rules.Count()
	if err != nil || count == 0 || count > MaxSubscriptionRules {
		return cachedRules{}, errInvalidCache
	}
	cache.Bytes, cache.Count = size, count
	cache.Text, cache.Block, cache.Allow = nil, nil, nil
	return cache, nil
}

func (s *Store) stageCache(id string, meta cacheMetadata, text io.Reader) (*storage.StagedFile, error) {
	return storage.StageFile(s.cachePath(id), func(w io.Writer) error {
		header, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		z := gzip.NewWriter(w)
		if _, err := z.Write(header[:len(header)-1]); err != nil {
			return err
		}
		if _, err := io.WriteString(z, `,"text":"`); err != nil {
			return err
		}
		encoded := base64.NewEncoder(base64.StdEncoding, z)
		if _, err := io.Copy(encoded, text); err != nil {
			return err
		}
		if err := encoded.Close(); err != nil {
			return err
		}
		if _, err := io.WriteString(z, "\"}\n"); err != nil {
			return err
		}
		return z.Close()
	})
}

// Old caches carry only their match maps. Keep them usable while the store
// fetches the original source to recover richer rule syntax.
func restoreLegacyRules(block, allow map[string]bool) *RuleSet {
	set := newRuleSet()
	for i, entries := range []map[string]bool{block, allow} {
		for name, suffix := range entries {
			rule := filterRule{allow: i == 1}
			ip, err := netip.ParseAddr(name)
			if err == nil {
				if ip.Zone() != "" {
					continue
				}
				name, suffix = ip.Unmap().String(), true
			} else if name = NormalizeDomain(name); name == "" {
				continue
			}
			rule.pattern = name
			if suffix {
				rule.pattern = "||" + name + "^"
			}
			if rule.allow {
				rule.pattern = "@@" + rule.pattern
			}
			rule.text = rule.pattern
			set.add(ruleEntry{rule: rule, key: name, subdomains: suffix, address: ip.IsValid()}, true)
		}
	}
	return set
}

func (s *Store) writeCache(id string, cache cachedRules) (int64, error) {
	stage, err := storage.StageFile(s.cachePath(id), func(w io.Writer) error {
		z := gzip.NewWriter(w)
		return errors.Join(json.NewEncoder(z).Encode(cache), z.Close())
	})
	if err != nil {
		return 0, err
	}
	defer stage.Discard()
	_, err = stage.Publish()
	return stage.Size, err
}
