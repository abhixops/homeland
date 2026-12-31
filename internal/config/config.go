// Package config handles YAML configuration loading and hot-reload via fsnotify.
package config

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"
)

// defaultEmbedHeight is used when an embed omits height. 24rem matches
// gethomepage's h-96 iframe widget.
const defaultEmbedHeight = "24rem"

// embedHeightPattern accepts a positive CSS length such as 24rem, 384px or 50vh.
var embedHeightPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(px|rem|em|vh|%)$`)

// Config is the top-level configuration structure parsed from homepage.yaml.
type Config struct {
	Groups    []Group         `yaml:"groups"`
	Bookmarks []BookmarkGroup `yaml:"bookmarks"`
	Embeds    []Embed         `yaml:"embeds"`
	// EmbedsTitle is the optional heading above placement: main embeds.
	// Empty leaves those panels without a group-style header.
	EmbedsTitle string `yaml:"embeds_title"`
	// EmbedsHeader is the default for each embed's header bar.
	// Omitted means headers are shown. A per-embed header value wins.
	EmbedsHeader *bool    `yaml:"embeds_header"`
	Settings     Settings `yaml:"settings"`
}

// Embed is an external page shown in an iframe on the dashboard.
type Embed struct {
	Name   string `yaml:"name"`
	URL    string `yaml:"url"`
	Height string `yaml:"height"` // CSS length; empty becomes defaultEmbedHeight
	// Placement is "main", "sidebar" or "full". Empty keeps the older
	// full_width behavior: full width unless full_width is false.
	Placement string `yaml:"placement"`
	// FullWidth places the panel across the page below the app grid.
	// Omitted or true uses that layout; false puts the panel in the sidebar.
	// Ignored when placement is set.
	FullWidth *bool `yaml:"full_width"`
	// Header shows the name and Open link above the iframe. Omitted uses
	// embeds_header, or true when that is also omitted.
	Header *bool `yaml:"header"`
	// showHeader is the resolved header visibility after defaults.
	showHeader bool `yaml:"-"`
}

// ShowHeader reports whether the embed panel draws its name and Open link.
func (e Embed) ShowHeader() bool {
	return e.showHeader
}

const (
	embedPlacementMain    = "main"
	embedPlacementSidebar = "sidebar"
	embedPlacementFull    = "full"
)

// ResolvedPlacement returns where the embed is drawn: main, sidebar or full.
func (e Embed) ResolvedPlacement() string {
	switch e.Placement {
	case embedPlacementMain, embedPlacementSidebar, embedPlacementFull:
		return e.Placement
	}
	if e.FullWidth != nil && !*e.FullWidth {
		return embedPlacementSidebar
	}
	return embedPlacementFull
}

// IsFullWidth reports whether the embed spans the page below the grid.
func (e Embed) IsFullWidth() bool {
	return e.ResolvedPlacement() == embedPlacementFull
}

// BookmarkGroup represents a named group of bookmark links.
type BookmarkGroup struct {
	Name      string     `yaml:"name"`
	Collapsed bool       `yaml:"collapsed"`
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
	Background *Background `yaml:"background"`
	// IconBackground draws the rounded tile behind app and bookmark icons.
	// Omitted keeps the current tile. False removes the tile and its ring.
	IconBackground *bool `yaml:"icon_background"`
	// CardOpacity sets how opaque app cards and bookmark tiles are, from 0
	// to 100. Omitted keeps the current card background.
	CardOpacity *int `yaml:"card_opacity"`
	// Disks are extra mounts shown beside the root disk meter.
	Disks []DiskCfg `yaml:"disks"`
	Title string    `yaml:"title"`
	Theme string    `yaml:"theme"`
	// DiskLabel is the caption of the built-in root disk meter.
	// Empty becomes "Disk" so existing configs keep the old label.
	DiskLabel string `yaml:"disk_label"`
	// IconSize is sm, md, lg or xl. Empty becomes md, the current size.
	IconSize string `yaml:"icon_size"`
	// LogoSize is sm, md, lg or xl. Empty becomes md, the current header logo.
	LogoSize string `yaml:"logo_size"`
	// MetricsPosition is below (the current strip) or header (same row as the title).
	MetricsPosition string    `yaml:"metrics_position"`
	Notify          NotifyCfg `yaml:"notify"`
	Auth            AuthCfg   `yaml:"auth"`
	HealthCheck     HealthCfg `yaml:"health_check"`
	Port            int       `yaml:"port"`
	// HideSearch removes the search box and turns off the / shortcut.
	HideSearch bool `yaml:"hide_search"`
	// HideThemeToggle removes the dark-mode button.
	HideThemeToggle bool `yaml:"hide_theme_toggle"`
	// HideReload removes the reload-config button. File watching still reloads.
	HideReload     bool      `yaml:"hide_reload"`
	HideCalendar   bool      `yaml:"hide_calendar"`
	CPUTemperature bool      `yaml:"cpu_temperature"`
	HeaderWidgets  []*Widget `yaml:"header_widgets" json:"-"`
}

// ShowIconBackground reports whether icons keep their rounded tile.
func (s Settings) ShowIconBackground() bool {
	return s.IconBackground == nil || *s.IconBackground
}

// DiskCfg is one extra filesystem in the top metrics bar.
type DiskCfg struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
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
	IssuesOnly  bool `yaml:"issues_only"`
}

// AuthCfg holds basic authentication settings.
type AuthCfg struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Enabled  bool   `yaml:"enabled"`
}

// Group represents a named group of applications.
type Group struct {
	Name      string `yaml:"name"`
	Collapsed bool   `yaml:"collapsed"`
	Icon      string `yaml:"icon"`
	Apps      []App  `yaml:"apps"`
}

// App represents a single application entry.
type App struct {
	Name        string       `yaml:"name"`
	URL         string       `yaml:"url"`
	Icon        string       `yaml:"icon"`
	Description string       `yaml:"description"`
	HealthCheck *HealthCheck `yaml:"healthcheck,omitempty"`
	Widget      *Widget      `yaml:"widget,omitempty" json:"-"`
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
	stopPoll chan struct{}
	filePath string
	// onChange callbacks are invoked after reload.
	onChange  []func(*Config)
	pollEvery time.Duration
	mu        sync.RWMutex
	stopOnce  sync.Once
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

// Watch reloads the config when the file changes. It watches the directory,
// because editors and deploy tools often replace the file, and also the file
// itself, because a single-file Docker bind mount does not always notify the
// directory. A mtime poll covers missed events. Changes are debounced.
// If the new file is invalid the old config is kept and the error is logged.
func (m *Manager) Watch(onChange func(*Config)) error {
	configFile := filepath.Clean(m.filePath)
	m.stopOnce = sync.Once{}
	m.stopPoll = make(chan struct{})

	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("[config] file watch unavailable, polling %s: %v", configFile, err)
	} else {
		// Directory watch survives atomic replace. File watch covers bind mounts.
		for _, path := range []string{filepath.Dir(configFile), configFile} {
			if err := w.Add(path); err != nil {
				w.Close()
				log.Printf("[config] cannot watch %s, polling instead: %v", path, err)
				w = nil
				break
			}
		}
	}
	m.watcher = w

	var stampMu sync.Mutex
	stamp := fileStamp(configFile)
	reload := func() {
		stampMu.Lock()
		stamp = fileStamp(configFile)
		stampMu.Unlock()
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
	}

	if w != nil {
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
					if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) == 0 {
						continue
					}
					// The file watch is lost when the inode is replaced. Put it back.
					_ = w.Add(configFile)
					if debounce != nil {
						debounce.Stop()
					}
					debounce = time.AfterFunc(500*time.Millisecond, reload)
				case err, ok := <-w.Errors:
					if !ok {
						return
					}
					log.Printf("[config] watcher error: %v", err)
				}
			}
		}()
	}

	every := m.pollEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	go m.pollConfig(every, func() string {
		stampMu.Lock()
		defer stampMu.Unlock()
		return stamp
	}, func(next string) {
		stampMu.Lock()
		stamp = next
		stampMu.Unlock()
	}, reload)
	return nil
}

// pollConfig reloads when the config file's mtime or size changes and the
// filesystem watcher missed the event.
func (m *Manager) pollConfig(every time.Duration, current func() string, set func(string), reload func()) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopPoll:
			return
		case <-ticker.C:
			next := fileStamp(m.filePath)
			if next == "" || next == current() {
				continue
			}
			set(next)
			reload()
		}
	}
}

func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
}

// StopWatch closes the fsnotify watcher and the mtime poller.
// It is safe to call multiple times.
func (m *Manager) StopWatch() {
	m.stopOnce.Do(func() {
		if m.watcher != nil {
			m.watcher.Close()
		}
		if m.stopPoll != nil {
			close(m.stopPoll)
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
	cfg.Settings.DiskLabel = strings.TrimSpace(cfg.Settings.DiskLabel)
	if cfg.Settings.DiskLabel == "" {
		cfg.Settings.DiskLabel = "Disk"
	}
	cfg.Settings.IconSize = strings.ToLower(strings.TrimSpace(cfg.Settings.IconSize))
	if cfg.Settings.IconSize == "" {
		cfg.Settings.IconSize = "md"
	}
	cfg.Settings.LogoSize = strings.ToLower(strings.TrimSpace(cfg.Settings.LogoSize))
	if cfg.Settings.LogoSize == "" {
		cfg.Settings.LogoSize = "md"
	}
	cfg.Settings.MetricsPosition = strings.ToLower(strings.TrimSpace(cfg.Settings.MetricsPosition))
	if cfg.Settings.MetricsPosition == "" {
		cfg.Settings.MetricsPosition = "below"
	}
	for i := range cfg.Settings.Disks {
		d := &cfg.Settings.Disks[i]
		d.Name = strings.TrimSpace(d.Name)
		d.Path = strings.TrimSpace(d.Path)
		if d.Path != "" {
			d.Path = filepath.Clean(d.Path)
		}
		if d.Name == "" && d.Path != "" {
			d.Name = filepath.Base(d.Path)
		}
	}
	cfg.EmbedsTitle = strings.TrimSpace(cfg.EmbedsTitle)
	for i := range cfg.Embeds {
		e := &cfg.Embeds[i]
		e.Name = strings.TrimSpace(e.Name)
		e.URL = strings.TrimSpace(e.URL)
		e.Height = strings.TrimSpace(e.Height)
		e.Placement = strings.ToLower(strings.TrimSpace(e.Placement))
		if e.Height == "" {
			e.Height = defaultEmbedHeight
		} else if n, err := strconv.Atoi(e.Height); err == nil && n > 0 {
			e.Height = strconv.Itoa(n) + "px"
		}
		e.showHeader = true
		if cfg.EmbedsHeader != nil {
			e.showHeader = *cfg.EmbedsHeader
		}
		if e.Header != nil {
			e.showHeader = *e.Header
		}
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
			if app.Widget != nil {
				if err := app.Widget.Validate(); err != nil {
					return fmt.Errorf("app %q: %w", app.Name, err)
				}
			}
			if app.HealthCheck == nil {
				continue
			}
			if err := app.HealthCheck.Validate(); err != nil {
				return fmt.Errorf("app %q: healthcheck.%w", app.Name, err)
			}
		}
	}
	for i, w := range cfg.Settings.HeaderWidgets {
		if w == nil {
			return fmt.Errorf("header_widgets[%d] must not be null", i)
		}
		if err := w.Validate(); err != nil {
			return fmt.Errorf("header_widgets[%d]: %w", i, err)
		}
	}
	for i, e := range cfg.Embeds {
		if e.Name == "" {
			return fmt.Errorf("embeds[%d]: name is required", i)
		}
		if err := validateEmbedURL(e.URL); err != nil {
			return fmt.Errorf("embeds[%d] %q: %w", i, e.Name, err)
		}
		if err := validateEmbedHeight(e.Height); err != nil {
			return fmt.Errorf("embeds[%d] %q: height: %w", i, e.Name, err)
		}
		if err := validateEmbedPlacement(e.Placement); err != nil {
			return fmt.Errorf("embeds[%d] %q: %w", i, e.Name, err)
		}
	}
	if err := validateBackground(cfg.Settings.Background); err != nil {
		return err
	}
	if err := validateDisks(cfg.Settings.Disks); err != nil {
		return err
	}
	if err := validateChoice("settings.icon_size", cfg.Settings.IconSize, "sm", "md", "lg", "xl"); err != nil {
		return err
	}
	if err := validateChoice("settings.logo_size", cfg.Settings.LogoSize, "sm", "md", "lg", "xl"); err != nil {
		return err
	}
	if err := validateChoice("settings.metrics_position", cfg.Settings.MetricsPosition, "below", "header"); err != nil {
		return err
	}
	if cfg.Settings.CardOpacity != nil {
		if n := *cfg.Settings.CardOpacity; n < 0 || n > 100 {
			return fmt.Errorf("settings.card_opacity must be between 0 and 100, got %d", n)
		}
	}
	return nil
}

func validateChoice(name, value string, allowed ...string) error {
	for _, option := range allowed {
		if value == option {
			return nil
		}
	}
	return fmt.Errorf("%s must be one of %s, got %q", name, strings.Join(allowed, ", "), value)
}

// validateDisks requires each extra disk to have an absolute path.
// Names are filled in by applyDefaults when omitted.
func validateDisks(disks []DiskCfg) error {
	seen := make(map[string]int, len(disks))
	for i, d := range disks {
		if d.Path == "" {
			return fmt.Errorf("settings.disks[%d]: path is required", i)
		}
		if !filepath.IsAbs(d.Path) {
			return fmt.Errorf("settings.disks[%d]: path %q must be absolute", i, d.Path)
		}
		if d.Name == "" {
			return fmt.Errorf("settings.disks[%d]: name is required", i)
		}
		if prev, ok := seen[d.Path]; ok {
			return fmt.Errorf("settings.disks[%d]: path %q is already used by settings.disks[%d]", i, d.Path, prev)
		}
		seen[d.Path] = i
	}
	return nil
}

// validateEmbedURL allows only absolute http and https URLs.
func validateEmbedURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url %q is invalid: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("url %q must use http or https", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("url %q must include a host", raw)
	}
	return nil
}

// validateEmbedPlacement accepts an empty value or main, sidebar or full.
func validateEmbedPlacement(placement string) error {
	switch placement {
	case "", embedPlacementMain, embedPlacementSidebar, embedPlacementFull:
		return nil
	}
	return fmt.Errorf("placement %q must be main, sidebar or full", placement)
}

// validateEmbedHeight accepts a CSS length produced by applyDefaults.
func validateEmbedHeight(height string) error {
	m := embedHeightPattern.FindStringSubmatch(height)
	if m == nil {
		return fmt.Errorf("%q is not a CSS length such as 24rem or 384px", height)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || n <= 0 {
		return fmt.Errorf("%q must be positive", height)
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
