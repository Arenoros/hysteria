//go:build windows

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type winuiConfigEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type winuiSettings struct {
	Configs       []winuiConfigEntry `json:"configs"`
	ActiveConfig  string             `json:"active_config"`
	Autoconnect   bool               `json:"autoconnect"`
	AutostartTray bool               `json:"autostart_tray"`
	LogDir        string             `json:"log_dir"`
	LogMaxSizeMB  int                `json:"log_max_size_mb"`
	LogMaxBackups int                `json:"log_max_backups"`
	ServiceName   string             `json:"service_name,omitempty"`
	ServiceConfig string             `json:"service_config,omitempty"`
}

const (
	defaultServiceName   = "Hysteria"
	defaultLogMaxSizeMB  = 10
	defaultLogMaxBackups = 3
)

var settingsMu sync.Mutex

// defaultSettings returns a fresh settings struct with default paths populated.
func defaultSettings() *winuiSettings {
	return &winuiSettings{
		Configs:       []winuiConfigEntry{},
		LogDir:        userLogDir(),
		LogMaxSizeMB:  defaultLogMaxSizeMB,
		LogMaxBackups: defaultLogMaxBackups,
	}
}

// loadSettings reads settings from disk, returning defaults on missing file.
func loadSettings() (*winuiSettings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	path := userSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultSettings(), nil
		}
		return nil, fmt.Errorf("read settings: %w", err)
	}
	s := defaultSettings()
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("parse settings: %w", err)
	}
	if s.LogDir == "" {
		s.LogDir = userLogDir()
	}
	if s.LogMaxSizeMB <= 0 {
		s.LogMaxSizeMB = defaultLogMaxSizeMB
	}
	if s.LogMaxBackups <= 0 {
		s.LogMaxBackups = defaultLogMaxBackups
	}
	return s, nil
}

// saveSettings persists settings atomically (tmp + rename).
func saveSettings(s *winuiSettings) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	dir := userConfigDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	final := userSettingsPath()
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write settings tmp: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename settings: %w", err)
	}
	return nil
}

// activeConfigPath returns the absolute path of the currently selected config (or "").
func (s *winuiSettings) activeConfigPath() string {
	for _, c := range s.Configs {
		if c.Name == s.ActiveConfig {
			return c.Path
		}
	}
	return ""
}

// findConfig returns a pointer to the entry with the given name, or nil.
func (s *winuiSettings) findConfig(name string) *winuiConfigEntry {
	for i := range s.Configs {
		if s.Configs[i].Name == name {
			return &s.Configs[i]
		}
	}
	return nil
}

// addConfig appends a new entry, deriving the name from the file basename if not given.
// If a name collision occurs, a numeric suffix is appended.
func (s *winuiSettings) addConfig(name, path string) winuiConfigEntry {
	if name == "" {
		base := filepath.Base(path)
		ext := filepath.Ext(base)
		name = base[:len(base)-len(ext)]
	}
	original := name
	for i := 2; s.findConfig(name) != nil; i++ {
		name = fmt.Sprintf("%s (%d)", original, i)
	}
	entry := winuiConfigEntry{Name: name, Path: path}
	s.Configs = append(s.Configs, entry)
	return entry
}

// removeConfig deletes the named entry. Returns true if removed.
func (s *winuiSettings) removeConfig(name string) bool {
	for i := range s.Configs {
		if s.Configs[i].Name == name {
			s.Configs = append(s.Configs[:i], s.Configs[i+1:]...)
			if s.ActiveConfig == name {
				s.ActiveConfig = ""
			}
			return true
		}
	}
	return false
}
