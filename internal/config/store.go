package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Store guards read-modify-write of mma_config.json.
type Store struct {
	mu   sync.Mutex
	path string
}

// NewStore returns a config store backed by path.
func NewStore(path string) *Store { return &Store{path: path} }

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }

// Load reads the config map (empty map on any read/parse error).
func (s *Store) Load() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() map[string]any {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if strings.EqualFold(filepath.Ext(s.path), ".json") {
		if err := json.Unmarshal(b, &d); err != nil || d == nil {
			return map[string]any{}
		}
		return d
	}
	if err := yaml.Unmarshal(b, &d); err != nil || d == nil {
		if err := json.Unmarshal(b, &d); err != nil || d == nil {
			return map[string]any{}
		}
	}
	return d
}

// Save writes the config map atomically.
func (s *Store) Save(d map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(d)
}

func (s *Store) saveLocked(d map[string]any) error {
	var (
		b    []byte
		mode = os.FileMode(0o600)
		err  error
	)
	if strings.EqualFold(filepath.Ext(s.path), ".json") {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err = enc.Encode(d); err != nil {
			return err
		}
		b = []byte(buf.String())
		mode = 0o644
	} else {
		if b, err = yaml.Marshal(d); err != nil {
			return err
		}
	}
	return atomicWriteFile(s.path, b, mode)
}

// Update applies fn to the config map under the lock and saves the result.
func (s *Store) Update(fn func(d map[string]any) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.loadLocked()
	if err := fn(d); err != nil {
		return err
	}
	return s.saveLocked(d)
}

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".mma-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("atomic rename %s: %w", path, err)
	}
	return nil
}
