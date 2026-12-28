package health

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// LoadState restores the records written by SaveState. Call it before Start.
// Restored apps are not reported until Start lists them. A missing file is not
// an error: there is simply nothing to restore yet.
func (c *Checker) LoadState(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read health state: %w", err)
	}
	var records map[string]*record
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("parse health state %s: %w", path, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for name, rec := range records {
		if rec == nil {
			continue
		}
		if n := len(rec.Result.History); n > HistorySize {
			rec.Result.History = rec.Result.History[n-HistorySize:]
		}
		c.records[name] = rec
	}
	return nil
}

// SaveState writes all records to path, creating its directory if needed. The
// file is replaced in one step, so a crash cannot leave it half-written.
func (c *Checker) SaveState(path string) error {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	c.mu.RLock()
	data, err := json.Marshal(c.records)
	c.mu.RUnlock()
	if err != nil {
		return fmt.Errorf("encode health state: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write health state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace health state: %w", err)
	}
	return nil
}
