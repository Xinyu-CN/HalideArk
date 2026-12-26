// Package agent implements the HalideArk standalone direct-storage ingest and compute worker.
package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// JournalEntry tracks one source file's verified hash, uploaded replicas, and commit state.
type JournalEntry struct {
	Size       int64             `json:"size"`
	ModTimeNS  int64             `json:"mod_time_ns"`
	Blake3     string            `json:"blake3"`
	Uploaded   map[string]string `json:"uploaded,omitempty"` // endpointID -> resolved storage_rel_path
	Committed  bool              `json:"committed"`
}

// Journal is a persistent atomic checkpoint ledger enabling interrupted folder uploads to resume cleanly.
type Journal struct {
	mu      sync.Mutex
	path    string
	entries map[string]JournalEntry
}

// OpenJournal loads an existing journal file or initializes a new empty ledger.
func OpenJournal(filePath string) (*Journal, error) {
	j := &Journal{
		path:    filePath,
		entries: make(map[string]JournalEntry),
	}
	if filePath == "" {
		return j, nil
	}
	raw, err := os.ReadFile(filePath)
	if os.IsNotExist(err) {
		return j, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &j.entries); err != nil {
			return nil, err
		}
	}
	return j, nil
}

// Lookup returns a cached entry only if file size and mtime match identically.
func (j *Journal) Lookup(absPath string, size, modTimeNS int64) (JournalEntry, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	e, ok := j.entries[absPath]
	if !ok || e.Size != size || e.ModTimeNS != modTimeNS {
		return JournalEntry{}, false
	}
	copyMap := make(map[string]string, len(e.Uploaded))
	for k, v := range e.Uploaded {
		copyMap[k] = v
	}
	e.Uploaded = copyMap
	return e, true
}

// Update stores an entry and atomically flushes the journal to disk when a path is configured.
func (j *Journal) Update(absPath string, entry JournalEntry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	copyMap := make(map[string]string, len(entry.Uploaded))
	for k, v := range entry.Uploaded {
		copyMap[k] = v
	}
	entry.Uploaded = copyMap
	j.entries[absPath] = entry
	if j.path == "" {
		return nil
	}
	return j.flushLocked()
}

func (j *Journal) flushLocked() error {
	if err := os.MkdirAll(filepath.Dir(j.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(j.entries, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(j.path), ".ha-journal-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, j.path)
}
