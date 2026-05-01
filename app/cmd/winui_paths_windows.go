//go:build windows

package cmd

import (
	"os"
	"path/filepath"
)

const winuiAppDir = "hysteria"

// userConfigDir returns the per-user data directory under %APPDATA%.
// Falls back to the executable's directory if APPDATA is unset.
func userConfigDir() string {
	if v := os.Getenv("APPDATA"); v != "" {
		return filepath.Join(v, winuiAppDir)
	}
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), winuiAppDir)
	}
	return winuiAppDir
}

// systemConfigDir returns the machine-wide data directory under %PROGRAMDATA%.
// Used by the service which runs as LocalSystem and cannot reach a user's APPDATA.
func systemConfigDir() string {
	if v := os.Getenv("PROGRAMDATA"); v != "" {
		return filepath.Join(v, winuiAppDir)
	}
	return filepath.Join(`C:\ProgramData`, winuiAppDir)
}

func userLogDir() string  { return filepath.Join(userConfigDir(), "logs") }
func systemLogDir() string { return filepath.Join(systemConfigDir(), "logs") }

func userSettingsPath() string { return filepath.Join(userConfigDir(), "settings.json") }
