//go:build !windows

package cmd

import "github.com/spf13/cobra"

// registerTrayCmd is a no-op on platforms other than Windows.
func registerTrayCmd(*cobra.Command) {}
