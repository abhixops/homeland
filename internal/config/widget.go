package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Widget is an opt-in, server-side JSON metrics source. Header values are
// referenced by environment variable name, never serialized in the app API.
type Widget struct {
	URL        string            `yaml:"url"`
	HeadersEnv map[string]string `yaml:"headers_env"`
	Fields     []WidgetField     `yaml:"fields"`
	// Optional qBittorrent WebUI login; the session stays server-side.
	QBittorrent *QBittorrentAuth `yaml:"qbittorrent_auth"`
}

type QBittorrentAuth struct {
	UsernameEnv string `yaml:"username_env"`
	PasswordEnv string `yaml:"password_env"`
}

type WidgetField struct {
	Label        string   `yaml:"label"`
	Path         string   `yaml:"path"`          // dot-separated object keys; empty is the JSON root
	Format       string   `yaml:"format"`        // number (default), count, bytes_per_second, boolean
	WherePresent string   `yaml:"where_present"` // count only: include items with this non-null field
	AmberAt      *float64 `yaml:"amber_at"`
	RedAt        *float64 `yaml:"red_at"`
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|` + "`" + `~-]+$`)

func (w *Widget) Validate() error {
	u, err := url.Parse(w.URL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("widget URL must be an absolute HTTP(S) URL without embedded credentials or fragment")
	}
	for h, e := range w.HeadersEnv {
		if !headerName.MatchString(h) || !envName.MatchString(e) || strings.EqualFold(h, "host") || strings.EqualFold(h, "content-length") {
			return fmt.Errorf("invalid widget header or environment reference")
		}
	}
	if w.QBittorrent != nil {
		if !envName.MatchString(w.QBittorrent.UsernameEnv) || !envName.MatchString(w.QBittorrent.PasswordEnv) || !strings.HasSuffix(u.Path, "/api/v2/transfer/info") {
			return fmt.Errorf("qbittorrent_auth requires username/password environment names and an /api/v2/transfer/info URL")
		}
	}
	if len(w.Fields) == 0 || len(w.Fields) > 3 {
		return fmt.Errorf("widget requires 1–3 fields")
	}
	for _, f := range w.Fields {
		if strings.TrimSpace(f.Label) == "" || len(f.Label) > 30 {
			return fmt.Errorf("widget field label must be 1–30 characters")
		}
		switch f.Format {
		case "", "number", "count", "bytes_per_second", "boolean":
		default:
			return fmt.Errorf("unknown widget field format")
		}
		if f.WherePresent != "" && f.Format != "count" {
			return fmt.Errorf("where_present requires count format")
		}
		if f.AmberAt != nil && f.RedAt != nil && *f.AmberAt > *f.RedAt {
			return fmt.Errorf("amber_at must not exceed red_at")
		}
	}
	return nil
}
