//go:build windows

package cmd

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.uber.org/zap"

	"github.com/apernet/hysteria/core/v2/client"
)

//go:embed assets/icon-connected.ico
var iconConnected []byte

//go:embed assets/icon-disconnected.ico
var iconDisconnected []byte

//go:embed assets/icon-error.ico
var iconError []byte

const trayConfigSlots = 16

type trayStatus int

const (
	statusStopped trayStatus = iota
	statusConnecting
	statusConnected
	statusError
)

func (s trayStatus) String() string {
	switch s {
	case statusStopped:
		return "Disconnected"
	case statusConnecting:
		return "Connecting..."
	case statusConnected:
		return "Connected"
	case statusError:
		return "Error"
	default:
		return "Unknown"
	}
}

func registerTrayCmd(root *cobra.Command) {
	root.AddCommand(&cobra.Command{
		Use:   "tray",
		Short: "Run the Hysteria tray UI (Windows)",
		Run:   runTrayCmd,
	})
}

func runTrayCmd(cmd *cobra.Command, args []string) {
	settings, err := loadSettings()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tray: failed to load settings:", err)
		settings = defaultSettings()
	}
	logFile := filepath.Join(settings.LogDir, "tray.log")
	if _, err := installFileLogger(logFile, logLevel, logFormat, settings.LogMaxSizeMB, settings.LogMaxBackups); err != nil {
		fmt.Fprintln(os.Stderr, "tray: install file logger:", err)
	}
	logger.Info("tray starting", zap.String("log", logFile))

	t := &trayApp{settings: settings}
	systray.Run(t.onReady, t.onExit)
}

// trayApp owns all systray state and menu items.
type trayApp struct {
	mu       sync.Mutex
	settings *winuiSettings
	status   trayStatus
	lastErr  error
	handle   *clientHandle
	info     *client.HandshakeInfo

	// Menu items
	miStatus       *systray.MenuItem
	miConfigs      *systray.MenuItem
	miConfigSlots  []*systray.MenuItem
	miAddConfig    *systray.MenuItem
	miRemoveConfig *systray.MenuItem
	miConnect      *systray.MenuItem
	miDisconnect   *systray.MenuItem
	miOpenLogs     *systray.MenuItem
	miOpenCfg      *systray.MenuItem

	miService          *systray.MenuItem
	miServiceInstall   *systray.MenuItem
	miServiceUninstall *systray.MenuItem
	miServiceStart     *systray.MenuItem
	miServiceStop      *systray.MenuItem
	miServiceStatus    *systray.MenuItem

	miAutostart *systray.MenuItem
	miQuit      *systray.MenuItem
}

func (t *trayApp) onReady() {
	systray.SetIcon(iconDisconnected)
	systray.SetTitle("Hysteria")
	systray.SetTooltip("Hysteria — disconnected")

	t.miStatus = systray.AddMenuItem("Status: disconnected", "")
	t.miStatus.Disable()
	systray.AddSeparator()

	t.miConfigs = systray.AddMenuItem("Configs", "Available client configurations")
	for i := 0; i < trayConfigSlots; i++ {
		mi := t.miConfigs.AddSubMenuItem("", "")
		mi.Hide()
		t.miConfigSlots = append(t.miConfigSlots, mi)
		go t.handleConfigSlotClicks(i, mi)
	}
	t.miConfigs.AddSubMenuItem("", "").Hide() // visual gap (hidden, ignored)
	t.miAddConfig = t.miConfigs.AddSubMenuItem("Add config…", "Add a YAML config file")
	t.miRemoveConfig = t.miConfigs.AddSubMenuItem("Remove active config", "Remove the currently selected config from the list")

	t.miConnect = systray.AddMenuItem("Connect", "Connect using the active config")
	t.miDisconnect = systray.AddMenuItem("Disconnect", "Stop the active connection")
	systray.AddSeparator()

	t.miOpenLogs = systray.AddMenuItem("Open logs folder", "Open the log directory in Explorer")
	t.miOpenCfg = systray.AddMenuItem("Open active config", "Show active config in Explorer")
	systray.AddSeparator()

	t.miService = systray.AddMenuItem("Service", "Manage the Hysteria Windows service")
	t.miServiceInstall = t.miService.AddSubMenuItem("Install service…", "Install hysteria.exe as a Windows service")
	t.miServiceUninstall = t.miService.AddSubMenuItem("Uninstall service", "Remove the installed service")
	t.miServiceStart = t.miService.AddSubMenuItem("Start service", "Start the installed service")
	t.miServiceStop = t.miService.AddSubMenuItem("Stop service", "Stop the installed service")
	t.miServiceStatus = t.miService.AddSubMenuItem("Status: ?", "")
	t.miServiceStatus.Disable()

	t.miAutostart = systray.AddMenuItem("Autostart at login", "Launch tray when Windows logs in")
	systray.AddSeparator()

	t.miQuit = systray.AddMenuItem("Quit", "Stop client and close tray")

	t.refreshConfigSlots()
	t.refreshAutostart()
	t.applyStatus()
	go t.serviceStatusLoop()

	go t.handleStaticClicks()

	if t.settings.Autoconnect && t.settings.activeConfigPath() != "" {
		go t.connect()
	}
}

func (t *trayApp) onExit() {
	t.mu.Lock()
	h := t.handle
	t.mu.Unlock()
	if h != nil {
		h.Stop()
	}
	logger.Info("tray exited")
}

// handleStaticClicks listens on every "fixed" menu item's ClickedCh and dispatches actions.
// Each menu item is a separate <-chan struct{}, so we just spawn one goroutine per item.
func (t *trayApp) handleStaticClicks() {
	go t.loopChan(t.miAddConfig.ClickedCh, t.actionAddConfig)
	go t.loopChan(t.miRemoveConfig.ClickedCh, t.actionRemoveConfig)
	go t.loopChan(t.miConnect.ClickedCh, t.actionConnect)
	go t.loopChan(t.miDisconnect.ClickedCh, t.actionDisconnect)
	go t.loopChan(t.miOpenLogs.ClickedCh, t.actionOpenLogs)
	go t.loopChan(t.miOpenCfg.ClickedCh, t.actionOpenConfig)
	go t.loopChan(t.miServiceInstall.ClickedCh, t.actionServiceInstall)
	go t.loopChan(t.miServiceUninstall.ClickedCh, t.actionServiceUninstall)
	go t.loopChan(t.miServiceStart.ClickedCh, t.actionServiceStart)
	go t.loopChan(t.miServiceStop.ClickedCh, t.actionServiceStop)
	go t.loopChan(t.miAutostart.ClickedCh, t.actionToggleAutostart)
	go t.loopChan(t.miQuit.ClickedCh, t.actionQuit)
}

func (t *trayApp) loopChan(ch chan struct{}, fn func()) {
	for range ch {
		fn()
	}
}

func (t *trayApp) handleConfigSlotClicks(idx int, mi *systray.MenuItem) {
	for range mi.ClickedCh {
		t.mu.Lock()
		if idx >= len(t.settings.Configs) {
			t.mu.Unlock()
			continue
		}
		name := t.settings.Configs[idx].Name
		t.settings.ActiveConfig = name
		_ = saveSettings(t.settings)
		t.refreshConfigSlots()
		wasConnected := t.status == statusConnected || t.status == statusConnecting
		t.mu.Unlock()
		logger.Info("active config changed", zap.String("name", name))
		if wasConnected {
			t.disconnect()
			t.connect()
		}
	}
}

// refreshConfigSlots updates titles, visibility and check marks on the config slot menu items.
// Caller must hold t.mu when invoking, OR call this from onReady before goroutines start.
func (t *trayApp) refreshConfigSlots() {
	for i, mi := range t.miConfigSlots {
		if i >= len(t.settings.Configs) {
			mi.Hide()
			mi.Uncheck()
			continue
		}
		c := t.settings.Configs[i]
		title := c.Name
		mi.SetTitle(title)
		mi.SetTooltip(c.Path)
		mi.Show()
		if c.Name == t.settings.ActiveConfig {
			mi.Check()
		} else {
			mi.Uncheck()
		}
	}
}

func (t *trayApp) refreshAutostart() {
	on, err := trayAutostartEnabled()
	if err != nil {
		logger.Warn("query autostart failed", zap.Error(err))
		return
	}
	if on {
		t.miAutostart.Check()
	} else {
		t.miAutostart.Uncheck()
	}
}

// applyStatus updates the icon, tooltip and status menu entry. Must be called with t.mu held.
func (t *trayApp) applyStatus() {
	switch t.status {
	case statusConnected:
		systray.SetIcon(iconConnected)
		t.miConnect.Disable()
		t.miDisconnect.Enable()
		var detail string
		if t.info != nil {
			if t.info.UDPEnabled {
				detail = "UDP"
			} else {
				detail = "TCP-only"
			}
			if t.info.Tx > 0 {
				detail = fmt.Sprintf("%s, %d Mbps", detail, t.info.Tx/1_000_000)
			}
		}
		title := "Status: connected"
		if detail != "" {
			title = fmt.Sprintf("Status: connected (%s)", detail)
		}
		t.miStatus.SetTitle(title)
		systray.SetTooltip("Hysteria — " + title)
	case statusConnecting:
		systray.SetIcon(iconDisconnected)
		t.miConnect.Disable()
		t.miDisconnect.Enable()
		t.miStatus.SetTitle("Status: connecting…")
		systray.SetTooltip("Hysteria — connecting")
	case statusError:
		systray.SetIcon(iconError)
		t.miConnect.Enable()
		t.miDisconnect.Disable()
		title := "Status: error"
		if t.lastErr != nil {
			title = "Status: error — " + truncate(t.lastErr.Error(), 60)
		}
		t.miStatus.SetTitle(title)
		systray.SetTooltip("Hysteria — error")
	default: // statusStopped
		systray.SetIcon(iconDisconnected)
		t.miConnect.Enable()
		t.miDisconnect.Disable()
		t.miStatus.SetTitle("Status: disconnected")
		systray.SetTooltip("Hysteria — disconnected")
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

// --- actions ---

func (t *trayApp) actionConnect() {
	go t.connect()
}

func (t *trayApp) actionDisconnect() {
	go t.disconnect()
}

func (t *trayApp) connect() {
	t.mu.Lock()
	if t.handle != nil {
		t.mu.Unlock()
		return
	}
	cfgPath := t.settings.activeConfigPath()
	if cfgPath == "" {
		t.lastErr = errors.New("no active config selected")
		t.status = statusError
		t.applyStatus()
		t.mu.Unlock()
		return
	}
	t.status = statusConnecting
	t.lastErr = nil
	t.applyStatus()
	t.mu.Unlock()

	v := viper.New()
	v.SetConfigFile(cfgPath)
	cfg, err := loadClientConfig(v)
	if err != nil {
		t.mu.Lock()
		t.lastErr = err
		t.status = statusError
		t.applyStatus()
		t.mu.Unlock()
		logger.Error("tray: load config failed", zap.Error(err))
		return
	}

	onConnect := func(info *client.HandshakeInfo, count int) {
		t.mu.Lock()
		t.info = info
		t.status = statusConnected
		t.lastErr = nil
		t.applyStatus()
		t.mu.Unlock()
		connectLog(info, count)
	}

	h, err := startClient(cfg, onConnect, false)
	if err != nil {
		t.mu.Lock()
		t.lastErr = err
		t.status = statusError
		t.applyStatus()
		t.mu.Unlock()
		logger.Error("tray: start client failed", zap.Error(err))
		return
	}

	t.mu.Lock()
	t.handle = h
	t.mu.Unlock()

	go func() {
		err := <-h.Err()
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.handle != h {
			// already replaced or stopped
			return
		}
		t.handle = nil
		t.info = nil
		if err != nil {
			t.lastErr = err
			t.status = statusError
			logger.Error("tray: client mode failed", zap.Error(err))
		} else {
			t.status = statusStopped
		}
		t.applyStatus()
	}()
}

func (t *trayApp) disconnect() {
	t.mu.Lock()
	h := t.handle
	t.handle = nil
	t.info = nil
	t.status = statusStopped
	t.lastErr = nil
	t.applyStatus()
	t.mu.Unlock()
	if h != nil {
		h.Stop()
	}
}

func (t *trayApp) actionAddConfig() {
	t.mu.Lock()
	if len(t.settings.Configs) >= trayConfigSlots {
		t.mu.Unlock()
		logger.Warn("tray: config slot limit reached", zap.Int("limit", trayConfigSlots))
		return
	}
	t.mu.Unlock()

	path, err := pickConfigFile("Select Hysteria config")
	if err != nil {
		if !errors.Is(err, errOpenFileCancelled) {
			logger.Warn("tray: file picker error", zap.Error(err))
		}
		return
	}

	t.mu.Lock()
	entry := t.settings.addConfig("", path)
	if t.settings.ActiveConfig == "" {
		t.settings.ActiveConfig = entry.Name
	}
	t.refreshConfigSlots()
	if err := saveSettings(t.settings); err != nil {
		logger.Warn("tray: save settings", zap.Error(err))
	}
	t.mu.Unlock()
	logger.Info("tray: config added", zap.String("name", entry.Name), zap.String("path", entry.Path))
}

func (t *trayApp) actionRemoveConfig() {
	t.mu.Lock()
	name := t.settings.ActiveConfig
	if name == "" {
		t.mu.Unlock()
		return
	}
	t.settings.removeConfig(name)
	t.refreshConfigSlots()
	if err := saveSettings(t.settings); err != nil {
		logger.Warn("tray: save settings", zap.Error(err))
	}
	wasConnected := t.handle != nil
	t.mu.Unlock()
	if wasConnected {
		t.disconnect()
	}
	logger.Info("tray: config removed", zap.String("name", name))
}

func (t *trayApp) actionOpenLogs() {
	dir := t.settings.LogDir
	if dir == "" {
		dir = userLogDir()
	}
	if err := openInExplorer(dir, false); err != nil {
		logger.Warn("tray: open logs", zap.Error(err))
	}
}

func (t *trayApp) actionOpenConfig() {
	t.mu.Lock()
	path := t.settings.activeConfigPath()
	t.mu.Unlock()
	if path == "" {
		return
	}
	if err := openInExplorer(path, true); err != nil {
		logger.Warn("tray: open config", zap.Error(err))
	}
}

func (t *trayApp) actionServiceInstall() {
	path, err := pickConfigFile("Select config for the service")
	if err != nil {
		if !errors.Is(err, errOpenFileCancelled) {
			logger.Warn("tray: file picker error", zap.Error(err))
		}
		return
	}
	cfgFile = path // newKardianosService reads serviceFlagName from package globals; configFilePathForService reads cfgFile.
	serviceFlagName = defaultServiceName
	serviceFlagDisplayName = "Hysteria Client"
	serviceFlagDescription = "Hysteria proxy client running as a Windows service."
	abs, err := configFilePathForService()
	if err != nil {
		logger.Warn("tray: service install: bad config", zap.Error(err))
		return
	}
	svc, err := newKardianosService(nil, abs)
	if err != nil {
		logger.Warn("tray: service install: build", zap.Error(err))
		return
	}
	if err := svc.Install(); err != nil {
		logger.Warn("tray: service install: failed", zap.Error(err))
		return
	}
	t.mu.Lock()
	t.settings.ServiceName = defaultServiceName
	t.settings.ServiceConfig = abs
	_ = saveSettings(t.settings)
	t.mu.Unlock()
	logger.Info("tray: service installed", zap.String("config", abs))
}

func (t *trayApp) actionServiceUninstall() {
	serviceFlagName = defaultServiceName
	svc, err := newKardianosService(nil, "")
	if err != nil {
		logger.Warn("tray: service uninstall: build", zap.Error(err))
		return
	}
	if err := svc.Uninstall(); err != nil {
		logger.Warn("tray: service uninstall: failed", zap.Error(err))
		return
	}
	t.mu.Lock()
	t.settings.ServiceName = ""
	t.settings.ServiceConfig = ""
	_ = saveSettings(t.settings)
	t.mu.Unlock()
	logger.Info("tray: service uninstalled")
}

func (t *trayApp) actionServiceStart() {
	serviceFlagName = defaultServiceName
	svc, err := newKardianosService(nil, "")
	if err != nil {
		logger.Warn("tray: service start: build", zap.Error(err))
		return
	}
	if err := svc.Start(); err != nil {
		logger.Warn("tray: service start: failed", zap.Error(err))
	}
}

func (t *trayApp) actionServiceStop() {
	serviceFlagName = defaultServiceName
	svc, err := newKardianosService(nil, "")
	if err != nil {
		logger.Warn("tray: service stop: build", zap.Error(err))
		return
	}
	if err := svc.Stop(); err != nil {
		logger.Warn("tray: service stop: failed", zap.Error(err))
	}
}

func (t *trayApp) actionToggleAutostart() {
	on, _ := trayAutostartEnabled()
	if err := setTrayAutostart(!on); err != nil {
		logger.Warn("tray: toggle autostart", zap.Error(err))
		return
	}
	t.refreshAutostart()
}

func (t *trayApp) actionQuit() {
	t.disconnect()
	systray.Quit()
}

// serviceStatusLoop periodically refreshes the "Status: ..." sub-item in the Service menu.
func (t *trayApp) serviceStatusLoop() {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		serviceFlagName = defaultServiceName // ensure name is set even if user never invoked CLI
		st, err := queryServiceStatus()
		if err != nil {
			st = "unknown"
		}
		t.miServiceStatus.SetTitle("Status: " + st)
		<-tick.C
	}
}

