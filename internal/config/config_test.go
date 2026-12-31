package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validYAML = `
settings:
  title: "TestApp"
  port: 8080
  theme: light
  health_check:
    interval: 10
    timeout: 2
  auth:
    enabled: true
    username: admin
    password: secret

groups:
  - name: TestGroup
    icon: star
    apps:
      - name: App1
        url: http://localhost:1000
        icon: app1
        description: First app
`

const updatedYAML = `
settings:
  title: "UpdatedApp"
  port: 9090
  theme: dark

groups:
  - name: NewGroup
    icon: bolt
    apps:
      - name: App2
        url: http://localhost:2000
        icon: app2
        description: Second app
`

const invalidYAML = `
settings:
  title: [[[invalid
`

// helper: write content to a temp YAML file and return its path.
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "test.yaml")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

// ─── Load ────────────────────────────────────────────────────────

func TestLoad_Valid(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Settings.Title != "TestApp" {
		t.Errorf("title = %q; want TestApp", cfg.Settings.Title)
	}
	if cfg.Settings.Port != 8080 {
		t.Errorf("port = %d; want 8080", cfg.Settings.Port)
	}
	if len(cfg.Groups) != 1 {
		t.Fatalf("groups len = %d; want 1", len(cfg.Groups))
	}
	if cfg.Groups[0].Apps[0].Source != "yaml" {
		t.Errorf("source = %q; want yaml", cfg.Groups[0].Apps[0].Source)
	}
}

func TestLoad_Defaults(t *testing.T) {
	// Minimal YAML with no explicit settings — all defaults should apply.
	p := writeTempConfig(t, "groups: []\n")
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Settings.Port != 3000 {
		t.Errorf("default port = %d; want 3000", cfg.Settings.Port)
	}
	if cfg.Settings.Title != "Homeland" {
		t.Errorf("default title = %q; want Homeland", cfg.Settings.Title)
	}
	if cfg.Settings.Theme != "dark" {
		t.Errorf("default theme = %q; want dark", cfg.Settings.Theme)
	}
	if cfg.Settings.DiskLabel != "Disk" {
		t.Errorf("default disk_label = %q; want Disk", cfg.Settings.DiskLabel)
	}
	if cfg.Settings.IconSize != "md" || cfg.Settings.LogoSize != "md" || cfg.Settings.MetricsPosition != "below" {
		t.Errorf("appearance defaults = %q %q %q", cfg.Settings.IconSize, cfg.Settings.LogoSize, cfg.Settings.MetricsPosition)
	}
	if !cfg.Settings.ShowIconBackground() || cfg.Settings.CardOpacity != nil || cfg.Settings.HideSearch {
		t.Error("unset appearance settings changed the defaults")
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	_, err := Load("/tmp/nonexistent_config_test.yaml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoad_InvalidYAML(t *testing.T) {
	p := writeTempConfig(t, invalidYAML)
	_, err := Load(p)
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
}

// ─── NewManager + Get ────────────────────────────────────────────

func TestNewManager(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}
	cfg := mgr.Get()
	if cfg.Settings.Title != "TestApp" {
		t.Errorf("title = %q; want TestApp", cfg.Settings.Title)
	}
}

func TestNewManager_InvalidFile(t *testing.T) {
	_, err := NewManager("/tmp/nonexistent_config_test.yaml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

// ─── Reload ──────────────────────────────────────────────────────

func TestReload(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite the file with updated content.
	if err := os.WriteFile(p, []byte(updatedYAML), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	cfg := mgr.Get()
	if cfg.Settings.Title != "UpdatedApp" {
		t.Errorf("title after reload = %q; want UpdatedApp", cfg.Settings.Title)
	}
}

func TestReload_InvalidKeepsOld(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite with invalid YAML.
	if err := os.WriteFile(p, []byte(invalidYAML), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Reload(); err == nil {
		t.Fatal("expected error from Reload with invalid YAML")
	}
	// Old config should be preserved.
	cfg := mgr.Get()
	if cfg.Settings.Title != "TestApp" {
		t.Errorf("title should remain TestApp; got %q", cfg.Settings.Title)
	}
}

// ─── Watch + StopWatch ───────────────────────────────────────────

func TestWatch_CallsOnChange(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}

	changed := make(chan *Config, 1)
	if err := mgr.Watch(func(cfg *Config) {
		changed <- cfg
	}); err != nil {
		t.Fatalf("Watch error: %v", err)
	}
	defer mgr.StopWatch()

	// Give the watcher time to start.
	time.Sleep(100 * time.Millisecond)

	// Update the file.
	if err := os.WriteFile(p, []byte(updatedYAML), 0644); err != nil {
		t.Fatal(err)
	}

	select {
	case cfg := <-changed:
		if cfg.Settings.Title != "UpdatedApp" {
			t.Errorf("onChange title = %q; want UpdatedApp", cfg.Settings.Title)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for onChange callback")
	}
}

func TestWatch_InvalidYAMLKeepsOld(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}

	called := make(chan struct{}, 1)
	if err := mgr.Watch(func(cfg *Config) {
		called <- struct{}{}
	}); err != nil {
		t.Fatalf("Watch error: %v", err)
	}
	defer mgr.StopWatch()

	time.Sleep(100 * time.Millisecond)

	// Write invalid YAML — onChange must NOT fire.
	if err := os.WriteFile(p, []byte(invalidYAML), 0644); err != nil {
		t.Fatal(err)
	}

	select {
	case <-called:
		t.Fatal("onChange should not have been called for invalid YAML")
	case <-time.After(2 * time.Second):
		// good — callback was not invoked
	}

	// Config should still be the original.
	cfg := mgr.Get()
	if cfg.Settings.Title != "TestApp" {
		t.Errorf("title should remain TestApp; got %q", cfg.Settings.Title)
	}
}

func TestStopWatch(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}

	if err := mgr.Watch(func(cfg *Config) {}); err != nil {
		t.Fatalf("Watch error: %v", err)
	}

	// StopWatch should not panic even when called twice.
	mgr.StopWatch()
	mgr.StopWatch()
}

// Many editors save by writing a temp file and renaming it over the original.
// Every such save must be noticed, not just the first.
func TestWatch_SurvivesFileReplacement(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}
	changed := make(chan *Config, 10)
	if err := mgr.Watch(func(cfg *Config) { changed <- cfg }); err != nil {
		t.Fatalf("Watch error: %v", err)
	}
	defer mgr.StopWatch()

	for _, title := range []string{"First", "Second", "Third"} {
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, []byte("settings: {title: "+title+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, p); err != nil {
			t.Fatal(err)
		}
		select {
		case cfg := <-changed:
			if cfg.Settings.Title != title {
				t.Fatalf("title = %q; want %q", cfg.Settings.Title, title)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("replacement %q was not detected", title)
		}
	}
}

func TestWatch_IgnoresOtherFiles(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}
	changed := make(chan *Config, 1)
	if err := mgr.Watch(func(cfg *Config) { changed <- cfg }); err != nil {
		t.Fatalf("Watch error: %v", err)
	}
	defer mgr.StopWatch()

	if err := os.WriteFile(filepath.Join(filepath.Dir(p), "other.yaml"), []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		t.Fatal("reloaded for an unrelated file")
	case <-time.After(time.Second):
	}
}

// ─── Validation ──────────────────────────────────────────────────

func TestLoad_RejectsNegativeHealthCheckValues(t *testing.T) {
	for _, field := range []string{"interval", "timeout"} {
		t.Run(field, func(t *testing.T) {
			p := writeTempConfig(t, "settings: {health_check: {"+field+": -1}}\n")
			_, err := Load(p)
			if err == nil {
				t.Fatal("expected an error for a negative value")
			}
			if !strings.Contains(err.Error(), "health_check."+field) {
				t.Errorf("error %q does not name the setting", err)
			}
		})
	}
}

func TestLoad_HealthCheckOptions(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
groups:
  - name: G
    apps:
      - name: A
        url: https://a.example
        healthcheck: {type: http, endpoint: /h, url: "http://a:80", accept_status: [401], ca_cert: /c.pem}
`))
	if err != nil {
		t.Fatal(err)
	}
	hc := cfg.Groups[0].Apps[0].HealthCheck
	if hc.URL != "http://a:80" || len(hc.AcceptStatus) != 1 || hc.AcceptStatus[0] != 401 || hc.CACert != "/c.pem" {
		t.Errorf("unexpected health check: %+v", *hc)
	}
	if got := cfg.Settings.Notify.FailureThreshold; got != 3 {
		t.Errorf("default failure_threshold = %d; want 3", got)
	}
}

func TestLoad_RejectsBadAlertAndStatusValues(t *testing.T) {
	for want, yaml := range map[string]string{
		"failure_threshold": "settings: {notify: {failure_threshold: -1}}\n",
		"accept_status":     "groups: [{name: G, apps: [{name: A, healthcheck: {type: http, accept_status: [4010]}}]}]\n",
	} {
		_, err := Load(writeTempConfig(t, yaml))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v; want one naming %s", err, want)
		}
	}
}

func TestLoad_Embeds(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 24rem
  - name: Posters
    url: http://posters.example.uk/
  - name: Compact
    url: https://status.example.uk
    height: 384
    full_width: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Embeds) != 3 {
		t.Fatalf("embeds len = %d; want 3", len(cfg.Embeds))
	}
	if cfg.Embeds[0].Height != "24rem" || !cfg.Embeds[0].IsFullWidth() {
		t.Errorf("first embed = %+v; want height 24rem and full width", cfg.Embeds[0])
	}
	if cfg.Embeds[1].Height != "24rem" {
		t.Errorf("default height = %q; want 24rem", cfg.Embeds[1].Height)
	}
	if cfg.Embeds[2].Height != "384px" || cfg.Embeds[2].IsFullWidth() {
		t.Errorf("sidebar embed = %+v; want 384px and not full width", cfg.Embeds[2])
	}
	if cfg.Embeds[0].ResolvedPlacement() != "full" || cfg.Embeds[2].ResolvedPlacement() != "sidebar" {
		t.Errorf("legacy placement = %q, %q; want full, sidebar", cfg.Embeds[0].ResolvedPlacement(), cfg.Embeds[2].ResolvedPlacement())
	}
	if !cfg.Embeds[0].ShowHeader() {
		t.Error("embed header should be shown by default")
	}
}

func TestLoad_EmbedHeader(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
embeds_header: false
embeds:
  - name: Now Playing
    url: https://playing.example.uk
  - name: Status
    url: https://status.example.uk
    header: true
  - name: Posters
    url: https://posters.example.uk/
    header: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Embeds[0].ShowHeader() {
		t.Error("embeds_header: false should hide the default header")
	}
	if !cfg.Embeds[1].ShowHeader() {
		t.Error("per-embed header: true should override embeds_header: false")
	}
	if cfg.Embeds[2].ShowHeader() {
		t.Error("per-embed header: false should hide the header")
	}
}

func TestLoad_Background(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
settings:
  background: https://cdn.example/wall.jpg
`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Settings.Background.Enabled() || cfg.Settings.Background.Image != "https://cdn.example/wall.jpg" {
		t.Fatalf("string background = %+v", cfg.Settings.Background)
	}
	if cfg.Settings.Background.OverlayAlpha() != 0 || cfg.Settings.Background.BackdropFilter() != "" {
		t.Errorf("string background applied filters: overlay %v filter %q", cfg.Settings.Background.OverlayAlpha(), cfg.Settings.Background.BackdropFilter())
	}

	cfg, err = Load(writeTempConfig(t, `
settings:
  background:
    image: https://res.cloudinary.com/hillviewhq/image/upload/v1702225457/nord-wallpapers/wallpaperflare.com_wallpaper_1.jpg
    blur: sm
    saturate: 100
    brightness: 100
    opacity: 75
`))
	if err != nil {
		t.Fatal(err)
	}
	bg := cfg.Settings.Background
	if bg.Image == "" || bg.Blur == nil || *bg.Blur != "sm" || bg.Opacity == nil || *bg.Opacity != 75 {
		t.Fatalf("object background = %+v", bg)
	}
	if got := bg.OverlayAlpha(); got != 0.25 {
		t.Errorf("overlay alpha = %v; want 0.25", got)
	}
	if got := bg.BackdropFilter(); got != "blur(4px) saturate(100%) brightness(100%)" {
		t.Errorf("filter = %q", got)
	}

	cfg, err = Load(writeTempConfig(t, "settings: {background: /static/assets/wall.jpg}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Settings.Background.Image != "/static/assets/wall.jpg" {
		t.Errorf("local path = %q", cfg.Settings.Background.Image)
	}

	cfg, err = Load(writeTempConfig(t, "groups: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Settings.Background.Enabled() {
		t.Fatal("background enabled without being set")
	}
}

func TestLoad_RejectsBadBackground(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"javascript", "settings: {background: \"javascript:alert(1)\"}\n", "http or https"},
		{"data", "settings: {background: \"data:image/png;base64,abc\"}\n", "http or https"},
		{"missing image", "settings: {background: {blur: sm}}\n", "image is required"},
		{"opacity", "settings: {background: {image: \"https://cdn.example/a.jpg\", opacity: 140}}\n", "opacity"},
		{"blur", "settings: {background: {image: \"https://cdn.example/a.jpg\", blur: huge}}\n", "blur"},
		{"saturate", "settings: {background: {image: \"https://cdn.example/a.jpg\", saturate: 80}}\n", "saturate"},
		{"parent path", "settings: {background: /images/../secret.png}\n", "local path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tt.yaml))
			if err == nil {
				t.Fatal("expected a config error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestLoad_EmbedsTitle(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "embeds_title: \"  Posters  \"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EmbedsTitle != "Posters" {
		t.Errorf("embeds_title = %q; want Posters", cfg.EmbedsTitle)
	}
	cfg, err = Load(writeTempConfig(t, "groups: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EmbedsTitle != "" {
		t.Errorf("unset embeds_title = %q; want empty", cfg.EmbedsTitle)
	}
}

func TestLoad_EmbedPlacement(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    placement: main
  - name: Posters
    url: https://posters.example.uk/
    placement: MAIN
    full_width: false
  - name: Compact
    url: https://status.example.uk
    placement: sidebar
  - name: Banner
    url: https://banner.example.uk
    placement: full
    full_width: false
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"main", "main", "sidebar", "full"}
	for i, placement := range want {
		if got := cfg.Embeds[i].ResolvedPlacement(); got != placement {
			t.Errorf("embed %d placement = %q; want %q", i, got, placement)
		}
	}
}

func TestLoad_RejectsBadEmbeds(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"javascript", "embeds: [{name: X, url: \"javascript:alert(1)\"}]\n", "http or https"},
		{"data", "embeds: [{name: X, url: \"data:text/html,hi\"}]\n", "http or https"},
		{"file", "embeds: [{name: X, url: \"file:///etc/passwd\"}]\n", "http or https"},
		{"ftp", "embeds: [{name: X, url: \"ftp://files.example\"}]\n", "http or https"},
		{"relative", "embeds: [{name: X, url: \"/local\"}]\n", "http or https"},
		{"no host", "embeds: [{name: X, url: \"https://\"}]\n", "host"},
		{"missing url", "embeds: [{name: X}]\n", "url is required"},
		{"missing name", "embeds: [{url: \"https://ok.example\"}]\n", "name is required"},
		{"bad height", "embeds: [{name: X, url: \"https://ok.example\", height: \"tall\"}]\n", "height"},
		{"zero height", "embeds: [{name: X, url: \"https://ok.example\", height: \"0\"}]\n", "height"},
		{"css expression", "embeds: [{name: X, url: \"https://ok.example\", height: \"24rem;background:red\"}]\n", "height"},
		{"bad placement", "embeds: [{name: X, url: \"https://ok.example\", placement: footer}]\n", "placement"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tt.yaml))
			if err == nil {
				t.Fatal("expected a config error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestLoad_Disks(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
settings:
  disk_label: Root
  disks:
    - name: Media
      path: /mnt/media
    - path: /mnt/documents
    - name: Archive
      path: /mnt/archive/
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Settings.DiskLabel != "Root" {
		t.Errorf("disk_label = %q; want Root", cfg.Settings.DiskLabel)
	}
	if len(cfg.Settings.Disks) != 3 {
		t.Fatalf("disks len = %d; want 3", len(cfg.Settings.Disks))
	}
	if cfg.Settings.Disks[1].Name != "documents" {
		t.Errorf("default name = %q; want documents", cfg.Settings.Disks[1].Name)
	}
	if cfg.Settings.Disks[2].Path != "/mnt/archive" {
		t.Errorf("cleaned path = %q; want /mnt/archive", cfg.Settings.Disks[2].Path)
	}
}

func TestLoad_RejectsBadDisks(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"relative", "settings:\n  disks:\n    - name: Media\n      path: mnt/media\n", "absolute"},
		{"missing path", "settings:\n  disks:\n    - name: Media\n", "path is required"},
		{"duplicate", "settings:\n  disks:\n    - name: A\n      path: /mnt/a\n    - name: B\n      path: /mnt/a\n", "already used"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tt.yaml))
			if err == nil {
				t.Fatal("expected a config error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestLoad_Appearance(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `
settings:
  icon_size: LG
  logo_size: xl
  icon_background: false
  card_opacity: 15
  hide_search: true
  hide_theme_toggle: true
  hide_reload: true
  metrics_position: header
`))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Settings
	if s.IconSize != "lg" || s.LogoSize != "xl" || s.MetricsPosition != "header" {
		t.Errorf("appearance = %s %s %s", s.IconSize, s.LogoSize, s.MetricsPosition)
	}
	if s.ShowIconBackground() {
		t.Error("icon_background false should hide the tile")
	}
	if s.CardOpacity == nil || *s.CardOpacity != 15 {
		t.Errorf("card_opacity = %v; want 15", s.CardOpacity)
	}
	if !s.HideSearch || !s.HideThemeToggle || !s.HideReload {
		t.Error("hide flags were not loaded")
	}
}

func TestLoad_RejectsBadAppearance(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"icon size", "settings:\n  icon_size: huge\n", "icon_size"},
		{"logo size", "settings:\n  logo_size: tiny\n", "logo_size"},
		{"metrics position", "settings:\n  metrics_position: side\n", "metrics_position"},
		{"opacity high", "settings:\n  card_opacity: 140\n", "card_opacity"},
		{"opacity low", "settings:\n  card_opacity: -1\n", "card_opacity"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tt.yaml))
			if err == nil {
				t.Fatal("expected a config error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestWatch_PollDetectsChange(t *testing.T) {
	p := writeTempConfig(t, validYAML)
	mgr, err := NewManager(p)
	if err != nil {
		t.Fatal(err)
	}
	mgr.pollEvery = 50 * time.Millisecond
	changed := make(chan *Config, 4)
	if err := mgr.Watch(func(cfg *Config) { changed <- cfg }); err != nil {
		t.Fatal(err)
	}
	defer mgr.StopWatch()

	if err := os.WriteFile(p, []byte(updatedYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case cfg := <-changed:
		if cfg.Settings.Title != "UpdatedApp" {
			t.Errorf("title = %q; want UpdatedApp", cfg.Settings.Title)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for reload")
	}
}
