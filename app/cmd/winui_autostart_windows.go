//go:build windows

package cmd

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	autostartKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartValue   = "HysteriaTray"
)

// setTrayAutostart enables/disables autostart of `hysteria tray` on user login (HKCU\...\Run).
func setTrayAutostart(enabled bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open registry key: %w", err)
	}
	defer k.Close()
	if !enabled {
		err := k.DeleteValue(autostartValue)
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("delete registry value: %w", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	cmdLine := fmt.Sprintf(`"%s" tray`, exe)
	if err := k.SetStringValue(autostartValue, cmdLine); err != nil {
		return fmt.Errorf("write registry value: %w", err)
	}
	return nil
}

// trayAutostartEnabled checks whether the autostart entry currently exists.
func trayAutostartEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartKeyPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("open registry key: %w", err)
	}
	defer k.Close()
	_, _, err = k.GetStringValue(autostartValue)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("query registry value: %w", err)
	}
	return true, nil
}
