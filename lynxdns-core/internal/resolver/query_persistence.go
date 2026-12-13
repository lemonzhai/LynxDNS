package resolver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

const (
	maxQueryHistoryBytes     = 2 << 20 // Legacy checkpoint size.
	querySegmentBytes        = 1 << 20
	defaultQueryArchiveBytes = 64 << 20
	queryFlushBatch          = 256
)

type QueryArchiveStatus struct {
	Enabled     bool   `json:"enabled"`
	Unavailable bool   `json:"unavailable"`
	Segments    int    `json:"segments"`
	Bytes       int64  `json:"bytes"`
	LimitBytes  int64  `json:"limit_bytes"`
	Dropped     uint64 `json:"dropped"`
	WriteErrors uint64 `json:"write_errors"`
	ReadErrors  uint64 `json:"read_errors"`
}

type querySegment struct {
	path           string
	first, last    uint64
	oldest, newest time.Time
	size           int64
	redacted       bool
	missFilter     QueryHistoryFilter
	missPrivacy    string
	missLast       uint64
}

func (s *querySegment) include(entry QueryHistoryEntry) {
	if s.first == 0 || entry.Timestamp.Before(s.oldest) {
		s.oldest = entry.Timestamp
	}
	if s.first == 0 || entry.Timestamp.After(s.newest) {
		s.newest = entry.Timestamp
	}
	if s.first == 0 {
		s.first = entry.ID
	}
	s.last = entry.ID
}

type queryHistoryFile struct {
	// mu serializes archive I/O. DNS writers only take histMu and signal wake.
	mu                               sync.Mutex
	path                             string
	generation                       uint64
	segments                         []querySegment
	watermark                        uint64 // Highest sequence processed by the disk worker.
	lastPrune                        time.Time
	retention                        time.Duration
	wake                             chan struct{} // Initialized under histMu before serving.
	lastUnpersisted                  uint64        // Protected by histMu.
	dropped, writeErrors, readErrors uint64
	unavailable                      bool
}

func (r *Resolver) archiveConfig() queryLogCfg {
	cfg, _ := r.queryLogConfig.Load().(queryLogCfg)
	if cfg.sizeBytes == 0 {
		cfg.sizeBytes = defaultQueryArchiveBytes
	}
	return cfg
}

func (r *Resolver) QueryArchiveStatus() QueryArchiveStatus {
	f := &r.historyFile
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status(r.archiveConfig())
}

func (f *queryHistoryFile) status(cfg queryLogCfg) QueryArchiveStatus {
	status := QueryArchiveStatus{Enabled: f.path != "" && cfg.persist && cfg.privacy != "off", Unavailable: f.unavailable,
		Segments: len(f.segments), LimitBytes: cfg.sizeBytes, Dropped: f.dropped, WriteErrors: f.writeErrors, ReadErrors: f.readErrors}
	for _, s := range f.segments {
		status.Bytes += s.size
	}
	return status
}

// StartQueryHistory is called once before serving. The in-memory history is
// the bounded asynchronous queue. When the disk worker falls behind the ring,
// it accounts for overwritten rows and continues at the oldest available ID.
func (r *Resolver) StartQueryHistory(path string) func() {
	f := &r.historyFile
	f.mu.Lock()
	f.path = path
	cfg := r.archiveConfig()
	if !cfg.persist || cfg.privacy == "off" {
		if err := f.removeFiles(); err != nil {
			f.writeErrors++
			f.unavailable = true
			xlog.Warn("could not purge disabled query archive: %v", err)
		}
	} else if err := r.restoreArchive(cfg); err != nil {
		f.readErrors++
		f.unavailable = true
		clear(r.queryHistory[:])
		r.querySequence, r.queryFloor = f.watermark, f.watermark
		xlog.Warn("could not restore query archive: %v", err)
	}
	wake := make(chan struct{}, 1)
	r.histMu.Lock()
	f.wake = wake
	r.histMu.Unlock()
	f.mu.Unlock()

	stop, done := make(chan struct{}), make(chan struct{})
	var once sync.Once
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var lastWarning time.Time
		flush := func() {
			if err := r.saveQueryHistory(); err != nil && time.Since(lastWarning) >= time.Minute {
				lastWarning = time.Now()
				xlog.Warn("could not persist query history: %v", err)
			}
		}
		for {
			select {
			case <-stop:
				flush()
				return
			case <-ticker.C:
			case <-wake:
			}
			flush()
		}
	}()
	return func() { once.Do(func() { close(stop) }); <-done }
}

func segmentIdentity(name string) (id uint64, redacted, ok bool) {
	stem, ok := strings.CutSuffix(name, ".jsonl")
	if !ok {
		return 0, false, false
	}
	raw, privacy, ok := strings.Cut(stem, "-")
	if !ok || len(raw) != 20 || (privacy != "full" && privacy != "redacted") {
		return 0, false, false
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	return id, privacy == "redacted", err == nil && id > 0
}

func (f *queryHistoryFile) files() ([]os.DirEntry, error) {
	entries, err := os.ReadDir(f.path + ".segments")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func (f *queryHistoryFile) removeFiles() error {
	if f.path == "" {
		return nil
	}
	entries, err := f.files()
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if _, _, owned := segmentIdentity(entry.Name()); (owned || strings.HasPrefix(entry.Name(), ".lynxdns-")) && !entry.IsDir() {
			if err := os.Remove(filepath.Join(f.path+".segments", entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				failures = append(failures, err)
			}
		}
	}
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (r *Resolver) clearHistory(clearRing bool) error {
	f := &r.historyFile
	f.mu.Lock()
	defer f.mu.Unlock()
	r.histMu.Lock()
	if clearRing {
		clear(r.queryHistory[:])
		r.queryFloor = r.querySequence
		r.queryEvictedThrough = time.Time{}
	}
	f.watermark = r.querySequence
	r.histMu.Unlock()
	f.segments = nil
	f.generation++
	err := f.removeFiles()
	f.unavailable = err != nil
	if err != nil {
		f.writeErrors++
	}
	return err
}

func (r *Resolver) ClearQueryHistory() error { return r.clearHistory(true) }
func (r *Resolver) purgeQueryArchive() error { return r.clearHistory(false) }

// readSegment bounds memory even for a malformed file. Only startup may
// discard an unterminated tail left by an interrupted append.
func readSegment(path string, repair bool) ([]QueryHistoryEntry, int64, error) {
	data, err := segmentBytes(path, repair)
	if err != nil {
		return nil, 0, err
	}
	rows, err := decodeSegment(data)
	return rows, int64(len(data)), err
}

func (f *queryHistoryFile) segmentByPath(path string) *querySegment {
	i, found := slices.BinarySearchFunc(f.segments, path, func(s querySegment, path string) int { return strings.Compare(s.path, path) })
	if !found {
		return nil
	}
	return &f.segments[i]
}

// Hold the archive lock only to obtain one bounded byte snapshot. The much
// longer JSON decoding and matching phases run concurrently with the writer.
func (f *queryHistoryFile) pageSegment(path string, generation uint64, filter QueryHistoryFilter, privacy string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.segmentByPath(path)
	if generation != f.generation || s == nil || s.missLast == s.last && s.missFilter == filter && s.missPrivacy == privacy {
		return nil, nil
	}
	data, err := segmentBytes(path, false)
	if err != nil {
		f.readErrors++
	}
	return data, err
}

func (f *queryHistoryFile) rememberMiss(path string, last, generation uint64, filter QueryHistoryFilter, privacy string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.segmentByPath(path); s != nil && f.generation == generation && s.last == last {
		s.missLast, s.missFilter, s.missPrivacy = last, filter, privacy
	}
}

func segmentBytes(path string, repair bool) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, querySegmentBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(data) > querySegmentBytes {
		return nil, errors.New("oversized query segment")
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		if !repair {
			return nil, errors.New("incomplete query segment")
		}
		data = data[:bytes.LastIndexByte(data, '\n')+1]
		if err := os.Truncate(path, int64(len(data))); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func decodeSegment(data []byte) ([]QueryHistoryEntry, error) {
	var rows []QueryHistoryEntry
	var last uint64
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var entry QueryHistoryEntry
		if err := json.Unmarshal(line, &entry); err != nil || entry.ID <= last || entry.ID == ^uint64(0) {
			return nil, errors.New("invalid query archive record")
		}
		rows = append(rows, entry)
		last = entry.ID
	}
	return rows, nil
}

// Sealed files all contain one UTC day. Read their boundary records to
// rebuild the index; full decoding is reserved for reads and expiry within
// a day. The newest file is validated separately to recover a torn append.
func inspectSealedSegment(path string, redacted bool) (querySegment, error) {
	f, err := os.Open(path)
	if err != nil {
		return querySegment{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return querySegment{}, err
	}
	s := querySegment{path: path, redacted: redacted, size: info.Size()}
	if s.size == 0 {
		return s, nil
	}
	if s.size > querySegmentBytes {
		return s, errors.New("oversized query segment")
	}
	first, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return s, err
	}
	var head, tail QueryHistoryEntry
	if err := json.Unmarshal(first, &head); err != nil {
		return s, err
	}
	for size := min(int64(4096), s.size); ; size = min(2*size, s.size) {
		buf := make([]byte, size)
		if _, err := f.ReadAt(buf, s.size-size); err != nil {
			return s, err
		}
		if buf[len(buf)-1] != '\n' {
			return s, errors.New("incomplete sealed query segment")
		}
		line := bytes.LastIndexByte(buf[:len(buf)-1], '\n') + 1
		if line > 0 || size == s.size {
			if err := json.Unmarshal(buf[line:], &tail); err != nil {
				return s, err
			}
			break
		}
	}
	if head.ID == 0 || tail.ID < head.ID || tail.ID == ^uint64(0) || archiveDay(head.Timestamp) != archiveDay(tail.Timestamp) {
		return s, errors.New("invalid sealed query segment boundaries")
	}
	s.first, s.last = head.ID, tail.ID
	s.oldest = head.Timestamp.UTC().Truncate(24 * time.Hour)
	s.newest = s.oldest.Add(24*time.Hour - time.Nanosecond)
	return s, nil
}

func (r *Resolver) restoreArchive(cfg queryLogCfg) error {
	f := &r.historyFile
	files, err := f.files()
	if err != nil {
		return err
	}
	// Purge all prohibited files first, including scratch files left by
	// interrupted expiry compaction. A corrupt allowed file must not stop
	// cleanup of plaintext from another segment after an offline change.
	var retained []os.DirEntry
	var cleanupErrors []error
	for _, file := range files {
		_, redacted, owned := segmentIdentity(file.Name())
		path := filepath.Join(f.path+".segments", file.Name())
		if strings.HasPrefix(file.Name(), ".lynxdns-") || (owned && cfg.privacy == "redacted" && !redacted) {
			if err := os.Remove(path); err != nil {
				cleanupErrors = append(cleanupErrors, err)
			}
		} else if owned {
			retained = append(retained, file)
		}
	}
	if err := errors.Join(cleanupErrors...); err != nil {
		return err
	}
	for i, file := range retained {
		id, redacted, _ := segmentIdentity(file.Name())
		path := filepath.Join(f.path+".segments", file.Name())
		if !file.Type().IsRegular() {
			return fmt.Errorf("invalid query segment %s", file.Name())
		}
		segment := querySegment{path: path, redacted: redacted}
		if i == len(retained)-1 {
			rows, size, err := readSegment(path, true)
			if err != nil {
				return err
			}
			segment.size = size
			for _, row := range rows {
				segment.include(row)
			}
		} else {
			segment, err = inspectSealedSegment(path, redacted)
			if err != nil {
				return err
			}
		}
		if segment.first == 0 {
			if err := os.Remove(path); err != nil {
				return err
			}
			continue
		}
		if segment.first < id || segment.first <= f.watermark {
			return errors.New("overlapping query archive segments")
		}
		f.segments = append(f.segments, segment)
		f.watermark = segment.last
	}
	if err := f.migrateCheckpoint(cfg, r.queryCutoff()); err != nil {
		return err
	}
	if err := f.prune(r.queryCutoff(), cfg.sizeBytes, true); err != nil {
		return err
	}

	// Warm only a contiguous suffix. Missing disk IDs (e.g. during disk
	// pressure) remain valid cursor gaps and are read by the archive pager.
	r.queryFloor, r.querySequence = f.watermark, f.watermark
	remaining := QueryHistoryCapacity
	for i := len(f.segments) - 1; i >= 0 && remaining > 0; i-- {
		rows, _, err := readSegment(f.segments[i].path, false)
		if err != nil {
			return err
		}
		for _, row := range slices.Backward(rows) {
			if remaining == 0 || row.ID != r.queryFloor {
				r.queryEvictedThrough = row.Timestamp
				return nil
			}
			r.queryHistory[(row.ID-1)%QueryHistoryCapacity] = &row.QueryLog
			r.queryFloor--
			remaining--
		}
	}
	if remaining == 0 && r.queryFloor > 0 {
		r.queryEvictedThrough = r.queryHistory[r.queryFloor%QueryHistoryCapacity].Timestamp
	}
	return nil
}

func (f *queryHistoryFile) migrateCheckpoint(cfg queryLogCfg, cutoff time.Time) error {
	file, err := os.Open(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxQueryHistoryBytes+1))
	file.Close()
	if err != nil {
		return err
	}
	var legacy []QueryLog
	if len(data) > maxQueryHistoryBytes || json.Unmarshal(data, &legacy) != nil || len(legacy) > QueryHistoryCapacity {
		return errors.New("invalid legacy query history checkpoint")
	}
	rows := make([]QueryHistoryEntry, 0, len(legacy))
	for i, row := range slices.Backward(legacy) {
		id := uint64(len(legacy) - i)
		if id > f.watermark && !row.Timestamp.Before(cutoff) {
			rows = append(rows, QueryHistoryEntry{ID: id, QueryLog: redactQuery(row, cfg.privacy)})
		}
	}
	if err := f.appendRows(rows, cfg); err != nil {
		return err
	}
	f.watermark = max(f.watermark, uint64(len(legacy)))
	return os.Remove(f.path)
}

func archiveDay(t time.Time) int64 { return t.UTC().Unix() / 86400 }

func (f *queryHistoryFile) appendRows(rows []QueryHistoryEntry, cfg queryLogCfg) error {
	if len(rows) == 0 {
		return nil
	}
	dir := f.path + ".segments"
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target := min(int64(querySegmentBytes), cfg.sizeBytes/2)
	redacted := cfg.privacy == "redacted"
	privacy := "full"
	if redacted {
		privacy = "redacted"
	}
	var segment querySegment
	exists := len(f.segments) > 0
	if exists {
		segment = f.segments[len(f.segments)-1]
	}

	var batch bytes.Buffer
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		if err := f.appendSegment(segment, batch.Bytes(), !exists); err != nil {
			return err
		}
		batch.Reset()
		return nil
	}
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if int64(len(line)+1) > target {
			if err := flush(); err != nil {
				return err
			}
			if len(f.segments) > 0 {
				segment = f.segments[len(f.segments)-1]
				exists = true
			}
			f.dropped++
			f.watermark = row.ID
			continue
		}
		if segment.path == "" || segment.redacted != redacted || archiveDay(segment.newest) != archiveDay(row.Timestamp) ||
			segment.size+int64(batch.Len()+len(line)+1) > target {
			if err := flush(); err != nil {
				return err
			}
			segment = querySegment{path: filepath.Join(dir, fmt.Sprintf("%020d-%s.jsonl", row.ID, privacy)), redacted: redacted}
			exists = false
		}
		batch.Write(line)
		batch.WriteByte('\n')
		segment.include(row)
	}
	return flush()
}

func (f *queryHistoryFile) appendSegment(segment querySegment, data []byte, fresh bool) error {
	flags := os.O_WRONLY | os.O_APPEND
	if fresh {
		flags |= os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(segment.path, flags, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		var rollback error
		if fresh {
			rollback = os.Remove(segment.path)
		} else {
			rollback = os.Truncate(segment.path, segment.size)
		}
		if rollback != nil {
			f.unavailable = true
		}
		return errors.Join(err, rollback)
	}
	segment.size += int64(len(data))
	if fresh {
		f.segments = append(f.segments, segment)
	} else {
		f.segments[len(f.segments)-1] = segment
	}
	f.watermark = segment.last
	return nil
}

func (f *queryHistoryFile) prune(cutoff time.Time, budget int64, checkAge bool) error {
	for i := 0; i < len(f.segments); {
		s := f.segments[i]
		if checkAge && s.oldest.Before(cutoff) {
			var buf bytes.Buffer
			removed := false
			kept := querySegment{path: s.path, redacted: s.redacted}
			if !s.newest.Before(cutoff) {
				rows, _, err := readSegment(s.path, false)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if row.Timestamp.Before(cutoff) {
						removed = true
						continue
					}
					if err := json.NewEncoder(&buf).Encode(row); err != nil {
						return err
					}
					kept.include(row)
				}
			}
			if buf.Len() == 0 {
				if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				f.segments = slices.Delete(f.segments, i, i+1)
				continue
			}
			if removed {
				if err := storage.WriteFile(s.path, buf.Bytes()); err != nil {
					return err
				}
				kept.size = int64(buf.Len())
			} else {
				kept.size = s.size
			}
			f.segments[i] = kept
		}
		i++
	}
	var total int64
	for _, s := range f.segments {
		total += s.size
	}
	for total > budget && len(f.segments) > 0 {
		old := f.segments[0]
		if err := os.Remove(old.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		total -= old.size
		f.segments = slices.Delete(f.segments, 0, 1)
	}
	return nil
}

func (r *Resolver) saveQueryHistory() error {
	f := &r.historyFile
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg := r.archiveConfig()
	if !cfg.persist || cfg.privacy == "off" || f.path == "" {
		return nil
	}
	cutoff := r.queryCutoff()
	r.histMu.Lock()
	oldest := r.oldestQueryLocked()
	start := max(f.watermark, f.lastUnpersisted)
	if oldest > start {
		f.dropped += oldest - start
		start = oldest
	}
	end := r.querySequence
	rows := make([]QueryHistoryEntry, 0, end-start)
	for seq := start; seq < end; seq++ {
		row := r.queryHistory[seq%QueryHistoryCapacity]
		if !row.Timestamp.Before(cutoff) {
			rows = append(rows, QueryHistoryEntry{ID: seq + 1, QueryLog: redactQuery(*row, cfg.privacy)})
		}
	}
	r.histMu.Unlock()
	var err error
	if f.unavailable && len(rows) > 0 {
		err = errors.New("query archive unavailable; clear the archive after checking storage")
	} else if !f.unavailable {
		err = f.appendRows(rows, cfg)
	}
	if err != nil {
		for _, row := range rows {
			if row.ID > f.watermark {
				f.dropped++
			}
		}
	}
	f.watermark = end
	if err == nil && !f.unavailable {
		checkAge := time.Since(f.lastPrune) >= time.Minute || f.retention != cfg.retention
		err = f.prune(cutoff, cfg.sizeBytes, checkAge)
		if checkAge && err == nil {
			f.lastPrune = time.Now()
			f.retention = cfg.retention
		}
	}
	if err != nil {
		f.writeErrors++
	}
	return err
}
