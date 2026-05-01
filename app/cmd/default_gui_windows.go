//go:build windows && gui

package cmd

// When the binary is built with `-tags gui` (typically combined with `-H=windowsgui`
// linker flag for a console-less Windows GUI app), the default command becomes the
// tray UI instead of the client. CLI subcommands (service, share, version, etc.)
// still work when invoked explicitly.
func init() {
	rootCmd.Run = runTrayCmd
}
