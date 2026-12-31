package widgets

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/abhixops/homeland/internal/config"
)

func TestJSONFieldsAndAuth(t *testing.T) {
	t.Setenv("TEST_WIDGET_TOKEN", "test-secret")
	one := 1.0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-secret" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"sessions":[{"NowPlayingItem":{"Name":"never rendered"}},{"NowPlayingItem":null},{}],"speed":1048576,"secret":"not a metric"}`)
	}))
	defer server.Close()
	w := &config.Widget{URL: server.URL, HeadersEnv: map[string]string{"X-Api-Key": "TEST_WIDGET_TOKEN"}, Fields: []config.WidgetField{
		{Label: "Streams", Path: "sessions", Format: "count", WherePresent: "NowPlayingItem", AmberAt: &one},
		{Label: "Down", Path: "speed", Format: "bytes_per_second"},
		{Label: "Missing", Path: "missing"},
	}}
	v := newSession().fetch(context.Background(), w)
	if v[0].Text != "1" || v[0].Level != "warning" || v[1].Text != "1.0 MiB/s" || v[2].Level != "unavailable" {
		t.Fatalf("values: %+v", v)
	}
}

func TestRedirectAndMissingCredentials(t *testing.T) {
	var hit atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer server.Close()
	t.Setenv("WIDGET_AUTH", "secret")
	w := &config.Widget{URL: server.URL, HeadersEnv: map[string]string{"Authorization": "WIDGET_AUTH"}, Fields: []config.WidgetField{{Label: "Count", Format: "count"}}}
	if got := newSession().fetch(context.Background(), w); got[0].Level != "unavailable" || hit.Load() != 0 {
		t.Fatalf("redirect followed: %+v", got)
	}
	w.HeadersEnv["Authorization"] = "WIDGET_NOT_SET"
	if got := newSession().fetch(context.Background(), w); got[0].Level != "unavailable" {
		t.Fatal(got)
	}
}

func TestQBittorrentCookieReuse(t *testing.T) {
	t.Setenv("QBT_TEST_USER", "user")
	t.Setenv("QBT_TEST_PASS", "pass")
	var login atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			login.Add(1)
			if r.Method != "POST" || r.FormValue("username") != "user" || r.FormValue("password") != "pass" {
				w.WriteHeader(403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-session", Path: "/"})
			fmt.Fprint(w, "Ok.")
		case "/api/v2/transfer/info":
			if c, err := r.Cookie("SID"); err != nil || c.Value != "test-session" {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, `{"dl_info_speed":512}`)
		}
	}))
	defer server.Close()
	w := &config.Widget{URL: server.URL + "/api/v2/transfer/info", QBittorrent: &config.QBittorrentAuth{UsernameEnv: "QBT_TEST_USER", PasswordEnv: "QBT_TEST_PASS"}, Fields: []config.WidgetField{{Label: "DL", Path: "dl_info_speed", Format: "bytes_per_second"}}}
	s := newSession()
	for i := 0; i < 2; i++ {
		if got := s.fetch(context.Background(), w); got[0].Text != "512.0 B/s" {
			t.Fatal(got)
		}
	}
	if login.Load() != 1 {
		t.Fatalf("login count %d", login.Load())
	}
}

func TestRefreshRemovesOldSourceAndCopiesValues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"count":3}`) }))
	defer srv.Close()
	source := &config.Widget{URL: srv.URL, Fields: []config.WidgetField{{Label: "Items", Path: "count"}}}
	cfg := &config.Config{Settings: config.Settings{HeaderWidgets: []*config.Widget{source}}}
	c := New()
	c.refresh(context.Background(), cfg)
	v := c.Values(source)
	v[0].Text = "modified"
	if c.Values(source)[0].Text != "3" {
		t.Fatal("cache was modified")
	}
	c.refresh(context.Background(), &config.Config{})
	if c.Values(source)[0].Level != "unavailable" {
		t.Fatal("old source survives reload")
	}
}
