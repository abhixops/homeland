// Package widgets collects configured JSON metrics without exposing endpoint
// URLs, authentication or upstream response bodies to the browser.
package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abhixops/homeland/internal/config"
)

type Value struct {
	Label, Text, Level string
}

type Collector struct {
	mu       sync.RWMutex
	values   map[*config.Widget][]Value
	sessions map[*config.Widget]*session
}

func New() *Collector {
	return &Collector{values: make(map[*config.Widget][]Value), sessions: make(map[*config.Widget]*session)}
}

// Values returns a copy or an explicit unavailable placeholder; stale config
// pointers never inherit data from a different endpoint or credentials.
func (c *Collector) Values(w *config.Widget) []Value {
	if c != nil {
		c.mu.RLock()
		v, ok := c.values[w]
		c.mu.RUnlock()
		if ok {
			return append([]Value(nil), v...)
		}
	}
	return unavailable(w)
}

func unavailable(w *config.Widget) []Value {
	if w == nil {
		return nil
	}
	v := make([]Value, 0, len(w.Fields))
	for _, f := range w.Fields {
		v = append(v, Value{Label: f.Label, Text: "—", Level: "unavailable"})
	}
	return v
}

// Run refreshes at most every 30 seconds independently of browser requests.
// Four concurrent requests at most, five seconds per source.
func (c *Collector) Run(ctx context.Context, current func() *config.Config) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		c.refresh(ctx, current())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Collector) refresh(ctx context.Context, cfg *config.Config) {
	all := append([]*config.Widget(nil), cfg.Settings.HeaderWidgets...)
	for _, g := range cfg.Groups {
		for _, a := range g.Apps {
			if a.Widget != nil {
				all = append(all, a.Widget)
			}
		}
	}
	next := make(map[*config.Widget][]Value)
	nextSessions := make(map[*config.Widget]*session)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, w := range all {
		if ctx.Err() != nil {
			break
		}
		if _, seen := nextSessions[w]; seen {
			continue
		}
		sess := c.sessions[w]
		if sess == nil {
			sess = newSession()
		}
		nextSessions[w] = sess
		sem <- struct{}{}
		wg.Add(1)
		go func(w *config.Widget, sess *session) {
			defer wg.Done()
			defer func() { <-sem }()
			v := sess.fetch(ctx, w)
			mu.Lock()
			next[w] = v
			mu.Unlock()
		}(w, sess)
	}
	wg.Wait()
	c.mu.Lock()
	c.values = next
	c.sessions = nextSessions
	c.mu.Unlock()
}

// Each configured source owns its HTTP client and cookie jar. Failed
// qBittorrent logins back off, instead of attempting a login every poll.
type session struct {
	client     *http.Client
	loginRetry time.Time
}

func newSession() *session {
	jar, _ := cookiejar.New(nil)
	return &session{client: &http.Client{Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}
func (s *session) fetch(ctx context.Context, w *config.Widget) []Value {
	if w == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request := func(method, endpoint string, body io.Reader) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return nil, err
		}
		for h, e := range w.HeadersEnv {
			v, ok := os.LookupEnv(e)
			if !ok || v == "" {
				return nil, fmt.Errorf("widget credential missing")
			}
			req.Header.Set(h, v)
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if w.QBittorrent != nil {
			u, _ := url.Parse(w.URL)
			req.Header.Set("Origin", u.Scheme+"://"+u.Host)
			req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
		}
		return s.client.Do(req)
	}
	res, err := request(http.MethodGet, w.URL, nil)
	if err != nil {
		return unavailable(w)
	}
	if w.QBittorrent != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
		res.Body.Close()
		if time.Now().Before(s.loginRetry) {
			return unavailable(w)
		}
		s.loginRetry = time.Now().Add(5 * time.Minute)
		u, err := url.Parse(w.URL)
		if err != nil {
			return unavailable(w)
		}
		u.Path = strings.TrimSuffix(u.Path, "/api/v2/transfer/info") + "/api/v2/auth/login"
		u.RawPath = ""
		u.RawQuery = ""
		user, ok := os.LookupEnv(w.QBittorrent.UsernameEnv)
		pass, ok2 := os.LookupEnv(w.QBittorrent.PasswordEnv)
		if !ok || !ok2 || user == "" || pass == "" {
			return unavailable(w)
		}
		form := url.Values{"username": {user}, "password": {pass}}.Encode()
		login, err := request(http.MethodPost, u.String(), strings.NewReader(form))
		if err != nil {
			return unavailable(w)
		}
		body, err := io.ReadAll(io.LimitReader(login.Body, 128))
		login.Body.Close()
		if err != nil || login.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "Ok." {
			return unavailable(w)
		}
		res, err = request(http.MethodGet, w.URL, nil)
		if err != nil {
			return unavailable(w)
		}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return unavailable(w)
	}
	s.loginRetry = time.Time{}
	const maxBody = 2 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(b) > maxBody {
		return unavailable(w)
	}
	var data any
	if json.Unmarshal(b, &data) != nil {
		return unavailable(w)
	}
	out := unavailable(w)
	for i, f := range w.Fields {
		val, ok := lookup(data, f.Path)
		if !ok {
			continue
		}
		text, n, ok := format(val, f)
		if !ok {
			continue
		}
		level := "normal"
		if f.RedAt != nil && n >= *f.RedAt {
			level = "critical"
		} else if f.AmberAt != nil && n >= *f.AmberAt {
			level = "warning"
		}
		out[i] = Value{Label: f.Label, Text: text, Level: level}
	}
	return out
}

func lookup(data any, path string) (any, bool) {
	if path == "" {
		return data, data != nil
	}
	for _, key := range strings.Split(path, ".") {
		obj, ok := data.(map[string]any)
		if !ok {
			return nil, false
		}
		data, ok = obj[key]
		if !ok || data == nil {
			return nil, false
		}
	}
	return data, true
}

func format(data any, f config.WidgetField) (string, float64, bool) {
	var n float64
	switch f.Format {
	case "count":
		arr, ok := data.([]any)
		if !ok {
			return "", 0, false
		}
		for _, v := range arr {
			if _, ok := lookup(v, f.WherePresent); f.WherePresent == "" || ok {
				n++
			}
		}
	case "boolean":
		b, ok := data.(bool)
		if !ok {
			return "", 0, false
		}
		if b {
			return "Yes", 1, true
		}
		return "No", 0, true
	default:
		var ok bool
		n, ok = data.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return "", 0, false
		}
	}
	if f.Format == "bytes_per_second" {
		if n < 0 {
			return "", 0, false
		}
		for i, unit := range []string{"B/s", "KiB/s", "MiB/s", "GiB/s"} {
			size := n / math.Pow(1024, float64(i))
			if size < 1024 || i == 3 {
				return fmt.Sprintf("%.1f %s", size, unit), n, true
			}
		}
	}
	return strconv.FormatFloat(n, 'f', -1, 64), n, true
}
