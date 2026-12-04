package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// cursors is data/personas/cursors.json: how far each pilot's mbox has been
// read, and the kill poll position. A pilot with no cursor starts at "now",
// so old rows are never replayed.
type cursors struct {
	Mbox  map[string]time.Time `json:"mbox"`
	Kills time.Time            `json:"kills"`
}

func loadCursors(path string) (*cursors, error) {
	c := &cursors{Mbox: map[string]time.Time{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cursors: %w", err)
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("decode cursors %s: %w", path, err)
	}
	if c.Mbox == nil {
		c.Mbox = map[string]time.Time{}
	}
	return c, nil
}

func (c *cursors) save(path string) error { return writeJSONAtomic(path, c) }
