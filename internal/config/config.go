// Package config handles YAML configuration loading and hot-reload via fsnotify.
package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"
)

// Config is the top-level configuration structure parsed from homepage.yaml.
type Config struct {
	Groups    []Group         `yaml:"groups"`
	Bookmarks []BookmarkGroup `yaml:"bookmarks"`
	Settings  Settings        `yaml:"settings"`
}

// BookmarkGroup represents a named group of bookmark links.
type BookmarkGroup struct {
	Name      string     `yaml:"name"`
	Bookmarks []Bookmark `yaml:"bookmarks"`
}

// Bookmark represents a single bookmark link entry.
type Bookmark struct {
	Name        string `yaml:"name"`
	URL         string `yaml:"url"`
	Icon        string `yaml:"icon"`
	Description string `yaml:"description"`
	Abbr        string `yaml:"abbr"` // 2-letter abbreviation fallback when no icon
}

// Settings holds global application settings.
type Settings struct {
	Title       string    `yaml:"title"`
	Theme       string    `yaml:"theme"`
	Notify      NotifyCfg `yaml:"notify"`
	Auth        AuthCfg   `yaml:"auth"`
	HealthCheck HealthCfg `yaml:"health_check"`
	Port        int       `yaml:"port"`
}

// NotifyCfg holds optional webhook alerts for apps going down or recovering.
type NotifyCfg struct {
	// WebhookURL receives a POST on every up/down change. Empty disables alerts.
	WebhookURL string `yaml:"webhook_url"`
	// Format is "json" (default) or "ntfy" (plain-text body with ntfy headers).
	Format string `yaml:"format"`
	// FailureThreshold is how many checks in a row must fail before a down
	// alert is sent.
	FailureThreshold int `yaml:"failure_threshold"`
}

// HealthCfg holds default health check parameters.
type HealthCfg struct {
	Interval int `yaml:"interval"` // seconds
	Timeout  int `yaml:"timeout"`  // seconds
	// ShowHistory shows the uptime history bar under each app card.
	ShowHistory bool `yaml:"show_history"`
}

// AuthCfg holds basic authentication settings.
type AuthCfg struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Enabled  bool   `yaml:"enabled"`
}

// Group represents a named group of applications.
type Group struct {
	Name string `yaml:"name"`
	Icon string `yaml:"icon"`
	Apps []App  `yaml:"apps"`
}

// App represents a single application entry.
type App struct {
	Name        string       `yaml:"name"`
	URL         string       `yaml:"url"`
	Icon        string       `yaml:"icon"`
	Description string       `yaml:"description"`
	HealthCheck *HealthCheck `yaml:"healthcheck,omitempty"`
	// Source tracks where this app was discovered ("yaml" or "docker")
	Source string `yaml:"-"`
	// ContainerState is the Docker state ("running", "exited", ...) of a
	// discovered app, and empty for YAML apps.
	ContainerState string `yaml:"-"`
}

// ContainerStopped reports whether the app is a Docker container that is not running.
func (a *App) ContainerStopped() bool {
	return a.ContainerState != "" && a.ContainerState != "running"
}

// Validate reports settings that can never work.
func (hc *HealthCheck) Validate() error {
	for _, code := range hc.AcceptStatus {
		if code < 100 || code > 599 {
			return fmt.Errorf("accept_status: %d is not an HTTP status code", code)
		}
	}
	return nil
}

// HealthCheck defines how to check if an app is reachable.
type HealthCheck struct {
	Type     string `yaml:"type"`     // "http" or "tcp"
	Endpoint string `yaml:"endpoint"` // path for HTTP, host:port for TCP
	// URL replaces the app's URL for HTTP checks, for when the address you
	// click is not reachable from where Homeland runs.
	URL string `yaml:"url"`
	// CACert is a PEM file with the certificate to trust for HTTPS checks,
	// for apps with a self-signed certificate or a private CA.
	CACert string `yaml:"ca_cert"`
	// AcceptStatus lists HTTP codes that count as up, in addition to 200-399.
	AcceptStatus []int `yaml:"accept_status"`
}

// Manager provides thread-safe access to the loaded configuration
// and supports hot-reloading the config file on changes.
type Manager struct {
	config   *Config
	watcher  *fsnotify.Watcher
	filePath string
	// onChange callbacks are invoked after reload.
	onChange []func(*Config)
	mu       sync.RWMutex
	stopOnce sync.Once
}

// Load reads and parses the YAML config file at path, returning the
// parsed *Config or a wrapped error. This is the standalone entry point;
// it does not require a Manager.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	applyDefaults(&cfg)
	if err := validate(&cfg); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	markYAMLSource(&cfg)
	return &cfg, nil
}

// NewManager loads the config from the given YAML file and returns a Manager.
func NewManager(filePath string) (*Manager, error) {
	m := &Manager{filePath: filePath}
	if err := m.load(); err != nil {
		return nil, err
	}
	return m, nil
}

// Get returns the current configuration (read-locked).
func (m *Manager) Get() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// OnChange registers a callback that fires after a successful config reload.
func (m *Manager) OnChange(fn func(*Config)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = append(m.onChange, fn)
}

// Reload re-reads the config file from disk. If the file is valid the
// stored config is updated and OnChange callbacks run; otherwise the old
// config is kept and the error is returned.
func (m *Manager) Reload() error {
	cfg, err := Load(m.filePath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.config = cfg
	callbacks := slices.Clone(m.onChange)
	m.mu.Unlock()
	for _, fn := range callbacks {
		fn(cfg)
	}
	return nil
}

// Watch starts an fsnotify watcher on the config file. When the file is
// written or re-created the config is reloaded and onChange (plus any
// OnChange callbacks) is called with the new *Config. If the new file is invalid the old config is
// kept and onChange is not called. Includes a 500ms debounce to handle
// spurious events from Docker bind-mounts or atomic saves.
func (m *Manager) Watch(onChange func(*Config)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("config: create watcher: %w", err)
	}
	// Watch the directory, because editors often save by replacing the file and
	// a watch on the file itself is lost with the old copy. Also watch the file,
	// because writes to a single-file Docker bind mount are not reported on the
	// directory.
	configFile := filepath.Clean(m.filePath)
	for _, path := range []string{filepath.Dir(configFile), configFile} {
		if err := w.Add(path); err != nil {
			w.Close()
			return fmt.Errorf("config: watch %s: %w", path, err)
		}
	}
	m.watcher = w
	m.stopOnce = sync.Once{} // reset for a fresh watcher

	go func() {
		var debounce *time.Timer
		for {
			select {
			case event, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Clean(event.Name) != configFile {
					continue
				}
				if event.Op&(fsnotify.Write|fsnotify.Create) != 0 {
					// Debounce: reset timer on each event, only fire after 500ms of quiet
					if debounce != nil {
						debounce.Stop()
					}
					debounce = time.AfterFunc(500*time.Millisecond, func() {
						log.Printf("[config] detected change in %s, reloading...", m.filePath)
						cfg, err := Load(m.filePath)
						if err != nil {
							log.Printf("[config] reload error: %v", err)
							return
						}
						m.mu.Lock()
						m.config = cfg
						callbacks := slices.Clone(m.onChange)
						m.mu.Unlock()
						if onChange != nil {
							onChange(cfg)
						}
						for _, fn := range callbacks {
							fn(cfg)
						}
					})
				}
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				log.Printf("[config] watcher error: %v", err)
			}
		}
	}()
	return nil
}

// StopWatch closes the fsnotify watcher, causing the Watch goroutine
// to exit. It is safe to call multiple times.
func (m *Manager) StopWatch() {
	m.stopOnce.Do(func() {
		if m.watcher != nil {
			m.watcher.Close()
		}
	})
}

// load reads and parses the YAML config file (internal helper).
func (m *Manager) load() error {
	cfg, err := Load(m.filePath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.config = cfg
	m.mu.Unlock()
	return nil
}

// applyDefaults fills in zero-valued settings with sensible defaults.
func applyDefaults(cfg *Config) {
	if cfg.Settings.Port == 0 {
		cfg.Settings.Port = 3000
	}
	if cfg.Settings.Title == "" {
		cfg.Settings.Title = "Homeland"
	}
	if cfg.Settings.Theme == "" {
		cfg.Settings.Theme = "dark"
	}
	if cfg.Settings.HealthCheck.Interval == 0 {
		cfg.Settings.HealthCheck.Interval = 30
	}
	if cfg.Settings.HealthCheck.Timeout == 0 {
		cfg.Settings.HealthCheck.Timeout = 5
	}
	if cfg.Settings.Notify.FailureThreshold == 0 {
		cfg.Settings.Notify.FailureThreshold = 3
	}
}

// validate rejects settings the app cannot run with. It runs after
// applyDefaults, so zero values have already been filled in.
func validate(cfg *Config) error {
	hc := cfg.Settings.HealthCheck
	if hc.Interval < 0 {
		return fmt.Errorf("settings.health_check.interval must be positive, got %d", hc.Interval)
	}
	if hc.Timeout < 0 {
		return fmt.Errorf("settings.health_check.timeout must be positive, got %d", hc.Timeout)
	}
	if n := cfg.Settings.Notify.FailureThreshold; n < 0 {
		return fmt.Errorf("settings.notify.failure_threshold must be positive, got %d", n)
	}
	for _, g := range cfg.Groups {
		for i := range g.Apps {
			app := &g.Apps[i]
			if app.HealthCheck == nil {
				continue
			}
			if err := app.HealthCheck.Validate(); err != nil {
				return fmt.Errorf("app %q: healthcheck.%w", app.Name, err)
			}
		}
	}
	return nil
}

// markYAMLSource sets Source="yaml" on every app.
func markYAMLSource(cfg *Config) {
	for i := range cfg.Groups {
		for j := range cfg.Groups[i].Apps {
			cfg.Groups[i].Apps[j].Source = "yaml"
		}
	}
}
