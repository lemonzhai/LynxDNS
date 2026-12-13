package geodata

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

const (
	maxHistoryEntries = 50
	updateHistoryFile = "geo-update-history.json"
)

type UpdateHistoryEntry struct {
	Target    string    `json:"target"`
	URL       string    `json:"url"`
	Trigger   string    `json:"trigger,omitempty"`
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Duration  int64     `json:"duration_ms"`
}

func loadUpdateHistory(dataDir string) []UpdateHistoryEntry {
	if dataDir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dataDir, updateHistoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var history []UpdateHistoryEntry
	if err == nil {
		err = json.Unmarshal(data, &history)
	}
	if err != nil {
		xlog.Warn("could not load Geo update history: %v", err)
		return nil
	}
	return history[max(0, len(history)-maxHistoryEntries):]
}

func (m *Manager) AddHistory(entry UpdateHistoryEntry) {
	// History writes can run alongside DNS lookups and separate Geo/filter updates.
	m.historyMu.Lock()
	defer m.historyMu.Unlock()
	m.history = append(m.history, entry)
	m.history = m.history[max(0, len(m.history)-maxHistoryEntries):]
	if m.dataDir != "" {
		if err := m.saveUpdateHistory(); err != nil {
			xlog.Warn("could not save Geo update history: %v", err)
		}
	}
}

func (m *Manager) saveUpdateHistory() error {
	if err := m.EnsureDataDir(); err != nil {
		return err
	}
	data, err := json.Marshal(m.history)
	if err != nil {
		return err
	}
	return storage.WriteFile(filepath.Join(m.dataDir, updateHistoryFile), data)
}

func (m *Manager) GetHistory(limit int) []UpdateHistoryEntry {
	m.historyMu.RLock()
	defer m.historyMu.RUnlock()
	if limit <= 0 || limit > len(m.history) {
		limit = len(m.history)
	}
	result := make([]UpdateHistoryEntry, limit)
	copy(result, m.history[len(m.history)-limit:])
	return result
}
