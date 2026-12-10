// Package sitewatcher reads public SiteWatcher observations, independently of local health checks.
package sitewatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

type totals struct {
	Successful *int     `json:"successful"`
	Failed     *int     `json:"failed"`
	Unknown    *int     `json:"unknown"`
	Count      *int     `json:"sample_count"`
	Percent    *float64 `json:"success_percent"`
}
type domain struct {
	Domain    string    `json:"domain"`
	State     string    `json:"current_state"`
	WindowEnd time.Time `json:"window_end"`
	Totals    totals    `json:"totals"`
}
type snapshot struct {
	Domains []domain `json:"domains"`
}
type entry struct {
	data snapshot
	at   time.Time
}

// Client caches both successful and failed fetches for one minute.
type Client struct {
	http  *http.Client
	mu    sync.Mutex
	cache map[string]entry
}

// New constructs a public-HTTPS-only reader with no redirects or ambient proxy.
func New() *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = publicDial
	return &Client{http: &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, cache: make(map[string]entry)}
}

func publicIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, prefix := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(prefix).Contains(addr) {
			return false
		}
	}
	return true
}

func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no public address")
	}
	for _, addr := range addrs {
		if !publicIP(addr) {
			return nil, fmt.Errorf("non-public address")
		}
	}
	// Dial a validated address directly, preventing a second DNS lookup.
	return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(addrs[0].String(), port))
}

// Get returns plain display text. A failure is never a website outage.
func (c *Client) Get(page, name string) string {
	const missing = "External: no data"
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return missing
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicIP(ip) {
		return missing
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/data"
	u.RawPath = ""
	u.RawQuery = "days=1"
	c.mu.Lock()
	defer c.mu.Unlock()
	cached, ok := c.cache[u.String()]
	if !ok || time.Since(cached.at) >= time.Minute {
		cached = entry{at: time.Now()}
		resp, err := c.http.Get(u.String())
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
				if err == nil && len(data) <= 2<<20 {
					var parsed snapshot
					if json.Unmarshal(data, &parsed) == nil {
						cached.data = parsed
					}
				}
			}
			resp.Body.Close()
		}
		if len(c.cache) >= 64 {
			clear(c.cache)
		}
		c.cache[u.String()] = cached
	}
	for _, d := range cached.data.Domains {
		if d.Domain != name {
			continue
		}
		// window_end identifies response freshness; SiteWatcher handles probe freshness in current_state.
		age := time.Since(d.WindowEnd)
		if d.WindowEnd.IsZero() || age > 5*time.Minute || age < -time.Minute {
			return missing
		}
		switch d.State {
		case "available", "unavailable", "paused", "no_recent_data":
		default:
			return missing
		}
		t := d.Totals
		if t.Successful == nil || t.Failed == nil || t.Unknown == nil || t.Count == nil || *t.Successful < 0 || *t.Failed < 0 || *t.Unknown < 0 || *t.Count < 0 || *t.Successful+*t.Failed+*t.Unknown != *t.Count {
			return missing
		}
		if *t.Successful+*t.Failed == 0 {
			if t.Percent != nil {
				return missing
			}
			return fmt.Sprintf("External: %s · no known HTTP observations (%d saved, last day)", d.State, *t.Count)
		}
		if t.Percent == nil || *t.Percent < 0 || *t.Percent > 100 {
			return missing
		}
		return fmt.Sprintf("External: %s · %.1f%% successful HTTP observations (%d saved, last day)", d.State, *t.Percent, *t.Count)
	}
	return missing
}
