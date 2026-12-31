package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abhixops/homeland/internal/config"
	"github.com/abhixops/homeland/internal/health"
	"github.com/abhixops/homeland/internal/icons"
	"github.com/abhixops/homeland/internal/metrics"
	"github.com/abhixops/homeland/internal/widgets"
	"github.com/gofiber/fiber/v2"
)

const testConfig = `
settings:
  title: "Test Lab"
groups:
  - name: Media
    apps:
      - name: Jellyfin
        url: http://127.0.0.1:1
        description: Media server
`

// newTestApp builds the full router with real templates. Icons are left
// empty so no request goes to the icon CDN.
func newTestApp(t *testing.T) (*fiber.App, string) {
	t.Helper()
	app, cfgPath, _ := newTestAppWithHandler(t)
	return app, cfgPath
}

func newTestAppWithHandler(t *testing.T) (*fiber.App, string, *Handler) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "homepage.yaml")
	if err := os.WriteFile(cfgPath, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := config.NewManager(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(mgr, health.NewChecker(30, 1), icons.NewFetcher(t.TempDir()), nil,
		metrics.NewCollector(10, nil), filepath.Join("..", "..", "web", "templates"))
	h.Version = "v1.2.3"
	h.AssetVersion = "abc123def456"
	app := fiber.New()
	h.RegisterRoutes(app)
	return app, cfgPath, h
}

func get(t *testing.T, app *fiber.App, method, path string) (int, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestIndexRenders(t *testing.T) {
	app, _ := newTestApp(t)
	status, body := get(t, app, fiber.MethodGet, "/")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{"Test Lab", "Jellyfin", "v1.2.3", "Status unknown", "Disk",
		"/static/css/tailwind.css?v=abc123def456", "/static/js/app.js?v=abc123def456"} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}
}

func TestPartialsRender(t *testing.T) {
	app, _ := newTestApp(t)
	for _, path := range []string{"/partial/grid", "/partial/health", "/partial/metrics", "/partial/calendar", "/partial/search?q=jelly"} {
		status, body := get(t, app, fiber.MethodGet, path)
		if status != 200 || strings.Contains(body, "template render error") {
			t.Errorf("%s: status %d, body %.80q", path, status, body)
		}
	}
}

func TestAPIApps(t *testing.T) {
	app, _ := newTestApp(t)
	_, body := get(t, app, fiber.MethodGet, "/api/apps")
	var got struct {
		Groups []config.Group `json:"groups"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Groups) != 1 || got.Groups[0].Apps[0].Name != "Jellyfin" {
		t.Fatalf("unexpected groups: %+v", got.Groups)
	}
}

func TestAPIVersion(t *testing.T) {
	app, _ := newTestApp(t)
	if _, body := get(t, app, fiber.MethodGet, "/api/version"); !strings.Contains(body, `"v1.2.3"`) {
		t.Fatalf("body = %s", body)
	}
}

func TestAPIReloadReadsFileAndRejectsInvalid(t *testing.T) {
	app, cfgPath := newTestApp(t)

	updated := strings.Replace(testConfig, "Test Lab", "Renamed Lab", 1)
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _ := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d", status)
	}
	if _, body := get(t, app, fiber.MethodGet, "/"); !strings.Contains(body, "Renamed Lab") {
		t.Fatal("reload did not pick up the new title")
	}

	if err := os.WriteFile(cfgPath, []byte("groups: [unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _ := get(t, app, fiber.MethodPost, "/api/reload"); status != 400 {
		t.Fatalf("invalid config reload status = %d, want 400", status)
	}
}

func TestHistoryBarToggle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	app, cfgPath, h := newTestAppWithHandler(t)
	writeConfig := func(showHistory bool) {
		t.Helper()
		cfg := fmt.Sprintf(`
settings:
  health_check:
    show_history: %t
groups:
  - name: Web
    apps:
      - name: Site
        url: %s
        healthcheck: {type: http, endpoint: /}
`, showHistory, srv.URL)
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if status, _ := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
			t.Fatalf("reload status = %d", status)
		}
	}

	// Run a real check so the app has history to draw.
	writeConfig(false)
	h.HealthChecker.Start(h.ConfigMgr.Get().Groups[0].Apps)
	defer h.HealthChecker.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for len(h.HealthChecker.GetStatus("Site").History) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("health check never ran")
		}
		time.Sleep(10 * time.Millisecond)
	}

	const bar = "bg-emerald-500/70"
	if _, body := get(t, app, fiber.MethodGet, "/partial/grid"); strings.Contains(body, bar) {
		t.Fatal("history bar shown with show_history: false")
	}
	writeConfig(true)
	if _, body := get(t, app, fiber.MethodGet, "/partial/grid"); !strings.Contains(body, bar) {
		t.Fatal("history bar missing with show_history: true")
	}
}

func TestHealthTitle(t *testing.T) {
	tests := []struct {
		want string
		in   health.Result
	}{
		{"Online · 42 ms · 50% up over last 2 checks", health.Result{Status: health.StatusUp, Latency: 42, History: []bool{true, false}}},
		{"Offline · HTTP 502", health.Result{Status: health.StatusDown, Error: "HTTP 502"}},
		{"Status unknown", health.Result{}},
	}
	for _, tt := range tests {
		if got := healthTitle(tt.in); got != tt.want {
			t.Errorf("healthTitle() = %q, want %q", got, tt.want)
		}
	}
}

func TestShortBookmarkNamesRender(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + `
bookmarks:
  - name: Social
    bookmarks:
      - {name: X, url: "https://x.com"}
      - {name: "日本語", url: "https://example.com"}
      - {url: "https://unnamed.example"}
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}
	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{"Test Lab", "https://x.com", ">日本</span>", "https://unnamed.example"} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}
}

func TestBookmarkLabel(t *testing.T) {
	tests := []struct {
		want string
		in   config.Bookmark
	}{
		{"GH", config.Bookmark{Name: "GitHub", Abbr: "GH"}},
		{"Gi", config.Bookmark{Name: "GitHub"}},
		{"X", config.Bookmark{Name: "X"}},
		{"日本", config.Bookmark{Name: "日本語"}},
		{"", config.Bookmark{}},
	}
	for _, tt := range tests {
		if got := bookmarkLabel(tt.in); got != tt.want {
			t.Errorf("bookmarkLabel(%+v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestHealthz(t *testing.T) {
	app, _ := newTestApp(t)
	if status, body := get(t, app, fiber.MethodGet, "/healthz"); status != 200 || body != "ok" {
		t.Fatalf("got %d %q, want 200 \"ok\"", status, body)
	}
}

// The search box used to be wrapped in "hidden sm:block", so phones had none.
func TestSearchIsNotHiddenOnSmallScreens(t *testing.T) {
	app, _ := newTestApp(t)
	_, body := get(t, app, fiber.MethodGet, "/")
	before, _, ok := strings.Cut(body, `id="search-input"`)
	if !ok {
		t.Fatal("search input missing")
	}
	wrapper := before[strings.LastIndex(before, "<div"):]
	if strings.Contains(wrapper, "hidden") {
		t.Fatalf("search box is hidden: %s", wrapper)
	}
}

func TestIndexRendersEmbeds(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + `
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 24rem
  - name: Compact
    url: https://status.example.uk
    height: 16rem
    full_width: false
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}

	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{
		`id="embeds"`,
		`id="sidebar-embeds"`,
		`src="https://playing.example.uk"`,
		`src="https://status.example.uk"`,
		`title="Now Playing"`,
		`title="Compact"`,
		`loading="lazy"`,
		`sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox"`,
		`referrerpolicy="strict-origin-when-cross-origin"`,
		`style="height: 24rem"`,
		`style="height: 16rem"`,
		`class="panel overflow-hidden p-0"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}

	embeds := body[strings.Index(body, `id="embeds"`):]
	if strings.Contains(embeds, "hx-get") || strings.Contains(embeds, "hx-trigger") {
		t.Fatal("full-width embeds must not be HTMX refresh targets")
	}
	sidebar := body[strings.Index(body, `id="sidebar-embeds"`):strings.Index(body, `id="embeds"`)]
	if strings.Contains(sidebar, "hx-get") || strings.Contains(sidebar, "every 60s") {
		t.Fatal("sidebar embeds must not be HTMX refresh targets")
	}

	for _, path := range []string{"/partial/grid", "/partial/bookmarks", "/partial/calendar", "/partial/metrics"} {
		_, partial := get(t, app, fiber.MethodGet, path)
		if strings.Contains(partial, "<iframe") {
			t.Errorf("%s re-rendered an embed iframe", path)
		}
	}
}

func TestIndexRendersMainEmbedsUnderAppGrid(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + `
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 24rem
    placement: main
  - name: Posters
    url: https://posters.example.uk/
    height: 24rem
    placement: main
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}

	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{
		`id="main-embeds"`,
		`class="grid grid-cols-1 gap-5 md:grid-cols-2"`,
		`src="https://playing.example.uk"`,
		`src="https://posters.example.uk/"`,
		`title="Now Playing"`,
		`title="Posters"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}
	if strings.Contains(body, `id="embeds"`) || strings.Contains(body, `id="sidebar-embeds"`) {
		t.Fatal("main embeds were also rendered as full-width or sidebar panels")
	}

	gridStart := strings.Index(body, `id="app-grid-container"`)
	mainStart := strings.Index(body, `id="main-embeds"`)
	asideStart := strings.Index(body, `<aside`)
	if gridStart < 0 || mainStart < 0 || asideStart < 0 || !(gridStart < mainStart && mainStart < asideStart) {
		t.Fatalf("main embeds are not between the app grid and the sidebar")
	}
	grid := body[gridStart:mainStart]
	if strings.Contains(grid, "<iframe") {
		t.Fatal("main embeds were placed inside the HTMX app grid")
	}
	main := body[mainStart:asideStart]
	if strings.Contains(main, "hx-get") || strings.Contains(main, "hx-trigger") {
		t.Fatal("main embeds must not be HTMX refresh targets")
	}
	if strings.Contains(body, `id="main-embeds-section"`) {
		t.Fatal("main embeds heading rendered without embeds_title")
	}
	if !strings.Contains(body, "Open") || !strings.Contains(body, `class="panel-title`) {
		t.Fatal("default embed header is missing the name or Open link")
	}
}

func TestIndexHidesEmbedHeader(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + `
embeds_title: Posters
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 27rem
    placement: main
    header: false
  - name: Posters
    url: https://posters.example.uk/
    height: 27rem
    placement: main
    header: false
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}

	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{
		`id="main-embeds"`,
		`title="Now Playing"`,
		`title="Posters"`,
		`style="height: 27rem"`,
		`class="panel overflow-hidden p-0"`,
		`src="https://playing.example.uk"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}
	mainStart := strings.Index(body, `id="main-embeds"`)
	asideStart := strings.Index(body, `<aside`)
	if mainStart < 0 || asideStart < 0 {
		t.Fatal("main embeds missing")
	}
	main := body[mainStart:asideStart]
	if strings.Contains(main, "Open") || strings.Contains(main, `class="panel-title`) {
		t.Fatal("headerless embeds still rendered the header bar")
	}
	if strings.Contains(main, "hx-get") || strings.Contains(main, "hx-trigger") {
		t.Fatal("headerless embeds must not be HTMX refresh targets")
	}
	if _, partial := get(t, app, fiber.MethodGet, "/partial/grid"); strings.Contains(partial, "<iframe") {
		t.Fatal("/partial/grid re-rendered an embed iframe")
	}
}

func TestIndexRendersMainEmbedsTitle(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + `
embeds_title: Posters
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 24rem
    placement: main
  - name: Posters
    url: https://posters.example.uk/
    height: 24rem
    placement: main
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}

	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{
		`id="main-embeds-section"`,
		`x-data="{ collapsed: false }"`,
		`@click="collapsed = !collapsed"`,
		`class="eyebrow group-hover:text-surface-600 dark:group-hover:text-surface-300 transition-colors">Posters</h3>`,
		`class="text-[11px] font-medium tabular-nums text-surface-500 dark:text-surface-600">2</span>`,
		`x-show="!collapsed"`,
		`id="main-embeds"`,
		`src="https://playing.example.uk"`,
		`src="https://posters.example.uk/"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q", want)
		}
	}

	sectionStart := strings.Index(body, `id="main-embeds-section"`)
	asideStart := strings.Index(body, `<aside`)
	if sectionStart < 0 || asideStart < 0 || sectionStart > asideStart {
		t.Fatal("embeds heading is not in the main column")
	}
	section := body[sectionStart:asideStart]
	if strings.Contains(section, "hx-get") || strings.Contains(section, "hx-trigger") {
		t.Fatal("titled main embeds must not be HTMX refresh targets")
	}
	if strings.Contains(section, "x-if") {
		t.Fatal("collapse must hide embeds without removing the iframes")
	}
	if _, partial := get(t, app, fiber.MethodGet, "/partial/grid"); strings.Contains(partial, "<iframe") {
		t.Fatal("/partial/grid re-rendered an embed iframe")
	}
}

func TestIndexRendersBackground(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := `
settings:
  title: "Test Lab"
  background:
    image: https://cdn.example/wall.jpg
    blur: sm
    saturate: 100
    brightness: 100
    opacity: 75
groups:
  - name: Media
    apps:
      - name: Jellyfin
        url: http://127.0.0.1:1
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatalf("reload status = %d: %s", status, body)
	}
	_, body := get(t, app, fiber.MethodGet, "/")
	for _, want := range []string{
		`has-background`,
		`id="page-background"`,
		`id="page-content"`,
		`https://cdn.example/wall.jpg`,
		`0.25`,
		`blur(4px)`,
		`saturate(100%)`,
		`brightness(100%)`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index page missing %q in %.400q", want, body)
		}
	}
}

func TestIndexOmitsBackgroundWhenUnset(t *testing.T) {
	app, _ := newTestApp(t)
	_, body := get(t, app, fiber.MethodGet, "/")
	if strings.Contains(body, `id="page-background"`) || strings.Contains(body, "has-background") {
		t.Fatal("index rendered a background without settings.background")
	}
}

func TestIndexOmitsEmbedsWhenUnset(t *testing.T) {
	app, _ := newTestApp(t)
	_, body := get(t, app, fiber.MethodGet, "/")
	if strings.Contains(body, "<iframe") || strings.Contains(body, `id="embeds"`) || strings.Contains(body, `id="main-embeds"`) {
		t.Fatal("index rendered embeds without any configured")
	}
}

func TestReloadRejectsInvalidEmbedURL(t *testing.T) {
	app, cfgPath := newTestApp(t)
	cfg := testConfig + "\nembeds:\n  - name: Bad\n    url: javascript:alert(1)\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	status, body := get(t, app, fiber.MethodPost, "/api/reload")
	if status != 400 || !strings.Contains(body, "http or https") {
		t.Fatalf("reload status = %d body = %s; want 400 naming http or https", status, body)
	}
	_, page := get(t, app, fiber.MethodGet, "/")
	if strings.Contains(page, "javascript:") {
		t.Fatal("invalid embed URL was rendered after a rejected reload")
	}
}

func TestCalendarUsesBrowserDate(t *testing.T) {
	app, _ := newTestApp(t)
	if _, body := get(t, app, fiber.MethodGet, "/partial/calendar?date=2031-02-14"); !strings.Contains(body, "February 2031") {
		t.Errorf("calendar ignored the browser date: %.300q", body)
	}
	for _, path := range []string{"/partial/calendar", "/partial/calendar?date=2031-02-99"} {
		status, body := get(t, app, fiber.MethodGet, path)
		if status != 200 || !strings.Contains(body, time.Now().Format("January 2006")) {
			t.Errorf("%s: status %d, want the server's current month", path, status)
		}
	}
}

func TestMetricsPartialExtraDisks(t *testing.T) {
	_, _, h := newTestAppWithHandler(t)
	h.MetricsCollect.SetDisks("Root", []metrics.ExtraDisk{
		{Name: "Media", Path: "/dev/shm"},
		{Name: "Documents", Path: "/no/such/homeland-disk"},
	})
	app := fiber.New()
	h.RegisterRoutes(app)

	status, body := get(t, app, fiber.MethodGet, "/partial/metrics")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{"CPU", "Memory", "Root", "Media", "Documents", "unavailable"} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics partial missing %q", want)
		}
	}
	if strings.Contains(body, ">Disk<") {
		t.Error("root meter still labelled Disk")
	}
}

func TestIndexAppearanceSettings(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "homepage.yaml")
	yaml := `
settings:
  title: "Test Lab"
  icon_size: lg
  logo_size: lg
  icon_background: false
  card_opacity: 15
  hide_search: true
  hide_theme_toggle: true
  hide_reload: true
  metrics_position: header
groups:
  - name: Media
    apps:
      - name: Jellyfin
        url: http://127.0.0.1:1
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := config.NewManager(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(mgr, health.NewChecker(30, 1), icons.NewFetcher(t.TempDir()), nil,
		metrics.NewCollector(10, nil), filepath.Join("..", "..", "web", "templates"))
	app := fiber.New()
	h.RegisterRoutes(app)

	status, body := get(t, app, fiber.MethodGet, "/")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{"icon-lg", "header-logo-lg", "icons-plain", "has-card-opacity", "--card-alpha: 0.15", "metrics-header", `id="metrics-widget"`} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q", want)
		}
	}
	for _, absent := range []string{`id="search-input"`, "Toggle dark mode", "Reload configuration", "border-t border-surface-200/70"} {
		if strings.Contains(body, absent) {
			t.Errorf("index still contains %q", absent)
		}
	}
}

func TestBookmarkRowsStayCompact(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(css)
	if strings.Contains(text, "bookmark-tile") {
		t.Error("card opacity should not style bookmark rows")
	}
	if strings.Contains(text, ".icon-lg .bookmark-icon") || strings.Contains(text, ".icon-xl .bookmark-icon") {
		t.Error("icon_size should not enlarge bookmark icons")
	}
	if !strings.Contains(text, ".bookmark-icon {") || !strings.Contains(text, "h-7 w-7") {
		t.Error("bookmark icons should stay at the original 28px size")
	}
	if !strings.Contains(text, ".icons-plain .bookmark-icon") {
		t.Error("icon_background false should still clear the bookmark icon tile")
	}

	cfgPath := filepath.Join(t.TempDir(), "homepage.yaml")
	yaml := `
settings:
  title: "Test Lab"
  icon_size: lg
  icon_background: false
  card_opacity: 15
bookmarks:
  - name: Links
    bookmarks:
      - name: Docs
        url: https://example.com
        description: Reference
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := config.NewManager(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(mgr, health.NewChecker(30, 1), icons.NewFetcher(t.TempDir()), nil,
		metrics.NewCollector(10, nil), filepath.Join("..", "..", "web", "templates"))
	app := fiber.New()
	h.RegisterRoutes(app)
	status, body := get(t, app, fiber.MethodGet, "/partial/bookmarks")
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if strings.Contains(body, "bookmark-tile") {
		t.Error("bookmark rows should not be card tiles")
	}
	if !strings.Contains(body, "bookmark-icon") || !strings.Contains(body, "hover:bg-surface-200/60") {
		t.Error("bookmark row markup changed")
	}
}

func TestOptionalDashboardLayoutAndNoWidgetSecrets(t *testing.T) {
	app, cfgPath, _ := newTestAppWithHandler(t)
	cfg := `
settings:
  hide_calendar: true
  cpu_temperature: true
  health_check:
    issues_only: true
  header_widgets:
    - url: http://metrics.invalid/vms
      fields:
        - label: VMs
          path: running
groups:
  - name: Downloads
    collapsed: true
    apps:
      - name: Sonarr
        url: http://example.invalid
        widget:
          url: http://private-widget.invalid/secret
          headers_env: {X-Api-Key: PRIVATE_WIDGET_KEY}
          fields:
            - label: Queue
              path: totalRecords
bookmarks:
  - name: Tools
    collapsed: true
    bookmarks:
      - name: Docs
        url: https://example.invalid
embeds:
  - name: Poster
    url: https://posters.example.invalid
    placement: main
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if status, _ := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatal(status)
	}
	for _, path := range []string{"/", "/partial/grid", "/api/apps", "/partial/metrics"} {
		status, body := get(t, app, fiber.MethodGet, path)
		if status != 200 {
			t.Fatalf("%s: %d", path, status)
		}
		if strings.Contains(body, "private-widget.invalid") || strings.Contains(body, "PRIVATE_WIDGET_KEY") {
			t.Fatal("widget configuration exposed")
		}
		if path == "/" {
			if strings.Contains(body, `id="calendar-widget"`) {
				t.Fatal("calendar still rendered")
			}
			for _, s := range []string{"Queue", "card-metrics", "VMs", "CPU temp", "posters.example.invalid", "collapsed: true"} {
				if !strings.Contains(body, s) {
					t.Errorf("missing %q", s)
				}
			}
		}
	}
}

func TestLiveWidgetRendersOnlySelectedValues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"totalRecords":12,"private":"SENSITIVE_UPSTREAM_BODY"}`)
	}))
	defer srv.Close()
	app, cfgPath, h := newTestAppWithHandler(t)
	cfg := fmt.Sprintf(`
groups:
  - name: Downloads
    apps:
      - name: Sonarr
        url: http://example.invalid
        widget:
          url: %s
          fields:
            - {label: Queue, path: totalRecords, amber_at: 10}
`, srv.URL)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if status, _ := get(t, app, fiber.MethodPost, "/api/reload"); status != 200 {
		t.Fatal(status)
	}
	h.Widgets = widgets.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Widgets.Run(ctx, h.ConfigMgr.Get)
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, body := get(t, app, fiber.MethodGet, "/partial/grid")
		if strings.Contains(body, "SENSITIVE_UPSTREAM_BODY") || strings.Contains(body, srv.URL) {
			t.Fatal("upstream configuration/body exposed")
		}
		if strings.Contains(body, `metric-warning">12</span>`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("live widget not rendered: %.2000s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
