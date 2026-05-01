//go:build !windows

package cmd

import "github.com/spf13/cobra"

// registerServiceCmd is a no-op on platforms other than Windows.
func registerServiceCmd(*cobra.Command) {}
