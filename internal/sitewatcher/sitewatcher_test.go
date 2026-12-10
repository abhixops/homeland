package sitewatcher

import (
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExternalStateAndObservationSemantics(t *testing.T) {
	for _, tc := range []struct{ state, totals, want string }{
		{"available", `{"successful":8,"failed":2,"unknown":0,"sample_count":10,"success_percent":80}`, "External: available · 80.0% successful HTTP observations (10 saved, last day)"},
		{"unavailable", `{"successful":8,"failed":2,"unknown":0,"sample_count":10,"success_percent":80}`, "External: unavailable · 80.0% successful HTTP observations (10 saved, last day)"},
		{"paused", `{"successful":0,"failed":0,"unknown":2,"sample_count":2,"success_percent":null}`, "External: paused · no known HTTP observations (2 saved, last day)"},
		{"no_recent_data", `{"successful":0,"failed":0,"unknown":0,"sample_count":0,"success_percent":null}`, "External: no_recent_data · no known HTTP observations (0 saved, last day)"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			c := New()
			calls := 0
			c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://status.example/demo/data?days=1" {
					t.Fatal(r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"domains":[{"domain":"example.com","current_state":"` + tc.state + `","latest_availability":"unavailable","window_end":"` + time.Now().UTC().Format(time.RFC3339) + `","totals":` + tc.totals + `}]}`))}, nil
			})
			for i := 0; i < 2; i++ {
				if got := c.Get("https://status.example/demo/", "example.com"); got != tc.want {
					t.Fatalf("got %q", got)
				}
			}
			if calls != 1 {
				t.Fatal("cache not reused")
			}
		})
	}
}

func TestUnknownOnInvalidUnavailableOrStaleData(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `invalid`, `{"domains":[]}`, `{"domains":[{"domain":"example.com","current_state":"available"}]}`, `{"domains":[{"domain":"example.com","current_state":"available","window_end":"2000-01-01T00:00:00Z"}]}`} {
		c := New()
		c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if got := c.Get("https://status.example/demo", "example.com"); got != "External: no data" {
			t.Fatal(got)
		}
	}
	c := New()
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})
	if got := c.Get("https://status.example/demo", "example.com"); got != "External: no data" {
		t.Fatal(got)
	}
}

func TestPublicURLOnly(t *testing.T) {
	c := New()
	for _, u := range []string{"http://example.com", "https://user:password@example.com", "https://example.com?token=secret", "https://example.com/#fragment", "https://127.0.0.1", "https://[::1]"} {
		if got := c.Get(u, "example.com"); got != "External: no data" {
			t.Fatal(u, got)
		}
	}
}

func TestFetchErrorAndRedirectAreNotOutages(t *testing.T) {
	for _, code := range []int{0, 301, 401, 500} {
		c := New()
		c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			if code == 0 {
				return nil, fmt.Errorf("timeout")
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		})
		if got := c.Get("https://status.example/demo", "example.com"); got != "External: no data" {
			t.Fatal(got)
		}
	}
}

func TestPublicAddressPolicy(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "::1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "fc00::1", "::ffff:192.168.1.1"} {
		if publicIP(netip.MustParseAddr(address)) {
			t.Fatal(address)
		}
	}
	if !publicIP(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public address rejected")
	}
}
