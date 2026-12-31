package config

import (
	"path/filepath"
	"testing"
)

func TestExampleDashboardConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "configs", "dashboard.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Settings.HideCalendar || !cfg.Settings.CPUTemperature || len(cfg.Groups) != 3 || cfg.Groups[1].Name != "Downloads" || cfg.Groups[1].Apps[0].Widget == nil {
		t.Fatal("example missing options")
	}
}
func TestWidgetValidation(t *testing.T) {
	tests := []Widget{
		{URL: "file:///etc/passwd", Fields: []WidgetField{{Label: "Bad"}}},
		{URL: "https://user:pass@example.test", Fields: []WidgetField{{Label: "Bad"}}},
		{URL: "https://example.test", HeadersEnv: map[string]string{"X-Key": "literal secret"}, Fields: []WidgetField{{Label: "Bad"}}},
		{URL: "https://example.test", Fields: []WidgetField{{Label: "Bad", Format: "unknown"}}},
		{URL: "https://example.test", Fields: []WidgetField{{Label: "Bad", WherePresent: "x"}}},
		{URL: "https://example.test", QBittorrent: &QBittorrentAuth{UsernameEnv: "USER_VAR", PasswordEnv: "PASS_VAR"}, Fields: []WidgetField{{Label: "Bad"}}},
	}
	for i, w := range tests {
		if w.Validate() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
