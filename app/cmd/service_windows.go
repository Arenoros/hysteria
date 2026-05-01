//go:build windows

package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// Service flags (shared by all `service` subcommands except `run` which inherits -c from root).
var (
	serviceFlagName        string
	serviceFlagDisplayName string
	serviceFlagDescription string
)

func registerServiceCmd(root *cobra.Command) {
	root.AddCommand(buildServiceCmd())
}

func buildServiceCmd() *cobra.Command {
	svc := &cobra.Command{
		Use:   "service",
		Short: "Manage Hysteria as a Windows service",
	}
	svc.PersistentFlags().StringVar(&serviceFlagName, "name", defaultServiceName, "service name")
	svc.PersistentFlags().StringVar(&serviceFlagDisplayName, "display-name", "Hysteria Client", "service display name")
	svc.PersistentFlags().StringVar(&serviceFlagDescription, "description", "Hysteria proxy client running as a Windows service.", "service description")

	svc.AddCommand(&cobra.Command{
		Use:   "install",
		Short: "Install the Windows service (requires admin)",
		Run:   runServiceInstall,
	})
	svc.AddCommand(&cobra.Command{
		Use:   "uninstall",
		Short: "Uninstall the Windows service (requires admin)",
		Run:   runServiceUninstall,
	})
	svc.AddCommand(&cobra.Command{
		Use:   "start",
		Short: "Start the installed service",
		Run:   runServiceStart,
	})
	svc.AddCommand(&cobra.Command{
		Use:   "stop",
		Short: "Stop the installed service",
		Run:   runServiceStop,
	})
	svc.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show the installed service status",
		Run:   runServiceStatus,
	})
	svc.AddCommand(&cobra.Command{
		Use:    "run",
		Short:  "SCM entry point (do not invoke manually)",
		Hidden: true,
		Run:    runServiceRun,
	})
	return svc
}

// configFilePathForService converts the -c flag (which may be relative) into an absolute path,
// suitable for embedding into the service command line. Empty input is rejected.
func configFilePathForService() (string, error) {
	if cfgFile == "" {
		return "", fmt.Errorf("-c/--config is required for service install")
	}
	abs, err := filepath.Abs(cfgFile)
	if err != nil {
		return "", fmt.Errorf("resolve config path: %w", err)
	}
	if _, err := os.Stat(abs); err != nil {
		return "", fmt.Errorf("config file not accessible: %w", err)
	}
	return abs, nil
}

// newKardianosService builds a kardianos service.Service from the given subprogram (or nil for management ops).
func newKardianosService(prog service.Interface, configPath string) (service.Service, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate executable: %w", err)
	}
	args := []string{"service", "run"}
	if configPath != "" {
		args = append(args, "-c", configPath)
	}
	cfg := &service.Config{
		Name:        serviceFlagName,
		DisplayName: serviceFlagDisplayName,
		Description: serviceFlagDescription,
		Executable:  exe,
		Arguments:   args,
		Option: service.KeyValue{
			"StartType": "automatic",
		},
	}
	return service.New(prog, cfg)
}

func runServiceInstall(cmd *cobra.Command, args []string) {
	cfgPath, err := configFilePathForService()
	if err != nil {
		fmt.Fprintln(os.Stderr, "service install:", err)
		os.Exit(2)
	}
	svc, err := newKardianosService(nil, cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "service install:", err)
		os.Exit(1)
	}
	if err := svc.Install(); err != nil {
		fmt.Fprintln(os.Stderr, "service install:", err)
		os.Exit(1)
	}
	// Persist the install reference into user settings so the tray can show service state.
	if s, err := loadSettings(); err == nil {
		s.ServiceName = serviceFlagName
		s.ServiceConfig = cfgPath
		_ = saveSettings(s)
	}
	fmt.Printf("Service %q installed. Start it with: hysteria service start\n", serviceFlagName)
}

func runServiceUninstall(cmd *cobra.Command, args []string) {
	svc, err := newKardianosService(nil, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "service uninstall:", err)
		os.Exit(1)
	}
	if err := svc.Uninstall(); err != nil {
		fmt.Fprintln(os.Stderr, "service uninstall:", err)
		os.Exit(1)
	}
	if s, err := loadSettings(); err == nil && s.ServiceName == serviceFlagName {
		s.ServiceName = ""
		s.ServiceConfig = ""
		_ = saveSettings(s)
	}
	fmt.Printf("Service %q uninstalled.\n", serviceFlagName)
}

func runServiceStart(cmd *cobra.Command, args []string) {
	svc, err := newKardianosService(nil, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "service start:", err)
		os.Exit(1)
	}
	if err := svc.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "service start:", err)
		os.Exit(1)
	}
	fmt.Printf("Service %q started.\n", serviceFlagName)
}

func runServiceStop(cmd *cobra.Command, args []string) {
	svc, err := newKardianosService(nil, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "service stop:", err)
		os.Exit(1)
	}
	if err := svc.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "service stop:", err)
		os.Exit(1)
	}
	fmt.Printf("Service %q stopped.\n", serviceFlagName)
}

func runServiceStatus(cmd *cobra.Command, args []string) {
	st, err := queryServiceStatus()
	if err != nil {
		fmt.Fprintln(os.Stderr, "service status:", err)
		os.Exit(1)
	}
	fmt.Printf("Service %q status: %s\n", serviceFlagName, st)
}

// queryServiceStatus returns a human-readable status string, or "not installed" if missing.
func queryServiceStatus() (string, error) {
	svc, err := newKardianosService(nil, "")
	if err != nil {
		return "", err
	}
	st, err := svc.Status()
	if err != nil {
		if err == service.ErrNotInstalled {
			return "not installed", nil
		}
		return "", err
	}
	switch st {
	case service.StatusRunning:
		return "running", nil
	case service.StatusStopped:
		return "stopped", nil
	default:
		return "unknown", nil
	}
}

// hysteriaServiceProgram bridges kardianos/service.Interface to startClient.
type hysteriaServiceProgram struct {
	mu     sync.Mutex
	handle *clientHandle
	exit   chan struct{}
}

func (p *hysteriaServiceProgram) Start(_ service.Service) error {
	// Must return promptly — SCM monitors this. Run the actual workload in a goroutine.
	p.exit = make(chan struct{})
	go p.run()
	return nil
}

func (p *hysteriaServiceProgram) run() {
	defer close(p.exit)

	// Re-load config (the service's working directory is %SystemRoot%\System32 — -c must be absolute).
	v := viper.New()
	v.SetConfigFile(cfgFile)
	cfg, err := loadClientConfig(v)
	if err != nil {
		logger.Error("service: failed to load config", zap.Error(err))
		return
	}
	h, err := startClient(cfg, connectLog, false)
	if err != nil {
		logger.Error("service: failed to start client", zap.Error(err))
		return
	}
	p.mu.Lock()
	p.handle = h
	p.mu.Unlock()

	if err := <-h.Err(); err != nil {
		logger.Error("service: client mode failure", zap.Error(err))
	}
	h.Stop()
}

func (p *hysteriaServiceProgram) Stop(_ service.Service) error {
	p.mu.Lock()
	h := p.handle
	p.mu.Unlock()
	if h != nil {
		h.Stop()
	}
	if p.exit != nil {
		<-p.exit
	}
	return nil
}

func runServiceRun(cmd *cobra.Command, args []string) {
	// Replace the default stderr logger with a file-backed one — when launched by SCM stderr is /dev/null.
	logFile := filepath.Join(systemLogDir(), "service.log")
	if _, err := installFileLogger(logFile, logLevel, logFormat, defaultLogMaxSizeMB, defaultLogMaxBackups); err != nil {
		fmt.Fprintln(os.Stderr, "service run: install file logger:", err)
		os.Exit(1)
	}
	logger.Info("service run starting", zap.String("config", cfgFile), zap.String("log", logFile))

	prog := &hysteriaServiceProgram{}
	svc, err := newKardianosService(prog, "")
	if err != nil {
		logger.Fatal("service run: failed to construct service", zap.Error(err))
	}
	if err := svc.Run(); err != nil {
		logger.Fatal("service run: terminated with error", zap.Error(err))
	}
	logger.Info("service run exited cleanly")
}
