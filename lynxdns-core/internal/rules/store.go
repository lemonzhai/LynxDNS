package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lynxdns/lynxdns-core/internal/storage"
	"os"
)

type ruleStore struct {
	Version int     `json:"version"`
	NextID  int     `json:"next_id"`
	Rules   []*Rule `json:"rules"`
}

// OpenStore loads a versioned rule snapshot; a missing file is an empty store.
func (e *Engine) OpenStore(path string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		e.filePath = path
		return nil
	}
	if err != nil {
		return err
	}
	var store ruleStore
	if err := json.Unmarshal(data, &store); err != nil {
		return err
	}
	if store.Version != 1 || store.NextID < 1 {
		return fmt.Errorf("unsupported or invalid rules store")
	}
	seen := make(map[string]bool)
	for _, r := range store.Rules {
		if r == nil || r.ID == "" || seen[r.ID] {
			return fmt.Errorf("invalid rule identity")
		}
		seen[r.ID] = true
		var n int
		if _, err := fmt.Sscanf(r.ID, "rule_%d", &n); err != nil || n >= store.NextID {
			return fmt.Errorf("invalid rule sequence")
		}
		if err := r.compile(); err != nil {
			if !errors.Is(err, errEmptyMatch) {
				return err
			}
			// Older versions allowed empty prefixed rules that matched every domain.
			r.Enabled = boolPtr(false)
		}
	}
	e.rules = store.Rules
	e.nextID = store.NextID
	e.filePath = path
	return nil
}

func (e *Engine) persistLocked() error {
	if e.filePath == "" {
		return nil
	}
	data, err := json.MarshalIndent(ruleStore{1, e.nextID, e.rules}, "", "  ")
	if err != nil {
		return err
	}
	return storage.WriteFile(e.filePath, data)
}
