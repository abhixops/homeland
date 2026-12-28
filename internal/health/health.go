// Package health provides concurrent service health checking for HTTP and TCP endpoints.
package health

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/abhixops/homeland/internal/config"
)

// Status represents the health state of a service.
type Status string

const (
	StatusUp      Status = "up"
	StatusDown    Status = "down"
	StatusUnknown Status = "unknown"
)

// HistorySize is the number of recent check outcomes kept per app.
const HistorySize = 30

// inactiveRetention is how long the record of an unlisted app is kept.
const inactiveRetention = 7 * 24 * time.Hour

// Result holds the health check result for a single app.
type Result struct {
	CheckedAt time.Time `json:"checked_at"`
	AppName   string    `json:"app_name"`
	Status    Status    `json:"status"`
	Error     string    `json:"error,omitempty"`
	// History holds the most recent check outcomes, oldest first (true = up).
	History []bool `json:"history,omitempty"`
	// Latency is the response time in milliseconds.
	Latency int64 `json:"latency_ms"`
}

// UptimePercent returns the share of recorded checks that were up, or -1
// when no checks have been recorded yet.
func (r Result) UptimePercent() float64 {
	if len(r.History) == 0 {
		return -1
	}
	up := 0
	for _, ok := range r.History {
		if ok {
			up++
		}
	}
	return float64(up) * 100 / float64(len(r.History))
}

// record is everything remembered about one app.
type record struct {
	// Confirmed is the state alerts are based on. It becomes up on the first
	// successful check, and down only after enough failures in a row. It stays
	// empty for an app that has never been up, which therefore never alerts.
	Confirmed Status `json:"confirmed,omitempty"`
	Result    Result `json:"result"`
	// Failures counts failed checks since the last successful one.
	Failures int `json:"failures,omitempty"`
	// active is false for apps not currently listed. Their record is kept for
	// a while so history survives a container being recreated or Docker being
	// slow to start.
	active bool
}

// TransitionFunc is called when an app is confirmed down (after the failure
// threshold is reached) and when it recovers from that.
type TransitionFunc func(app config.App, previous, current Result)

// Checker runs periodic health checks against configured endpoints.
type Checker struct {
	httpClient       *http.Client
	insecureClient   *http.Client // skips certificate verification
	cancel           context.CancelFunc
	onTransition     TransitionFunc
	records          map[string]*record
	interval         time.Duration
	timeout          time.Duration
	failureThreshold int
	mu               sync.RWMutex // guards records
	runMu            sync.Mutex   // guards everything above except records
	saveMu           sync.Mutex   // serializes SaveState
}

// NewChecker creates a health checker with the given interval and timeout (in seconds).
func NewChecker(intervalSec, timeoutSec int) *Checker {
	c := &Checker{records: make(map[string]*record)}
	c.Configure(intervalSec, timeoutSec)
	return c
}

// Configure updates the check interval and timeout (in seconds). The new
// values take effect on the next call to Start.
func (c *Checker) Configure(intervalSec, timeoutSec int) {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	c.interval = time.Duration(intervalSec) * time.Second
	c.timeout = time.Duration(timeoutSec) * time.Second
	c.httpClient = newHTTPClient(c.timeout, http.DefaultTransport)
	c.insecureClient = newHTTPClient(c.timeout, insecureTransport)
}

// SetFailureThreshold sets how many checks in a row must fail before the
// transition callback reports an app as down. It takes effect on the next
// call to Start.
func (c *Checker) SetFailureThreshold(n int) {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	c.failureThreshold = n
}

// insecureTransport is shared so reconfiguring does not leak idle connections.
var insecureTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // opt-in per app
	return t
}()

func newHTTPClient(timeout time.Duration, transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// Don't follow redirects — we just need to know if the service responds
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// OnTransition registers a callback fired when an app changes between up and down.
func (c *Checker) OnTransition(fn TransitionFunc) {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	c.onTransition = fn
}

// Start (re)starts health check goroutines for the given apps, cancelling any
// checks already running. Apps without a health check are skipped unless their
// container is stopped, and apps no longer in the list stop being reported.
func (c *Checker) Start(apps []config.App) {
	c.runMu.Lock()
	defer c.runMu.Unlock()

	if c.cancel != nil {
		c.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel

	keep := make(map[string]bool, len(apps))
	checked := make([]config.App, 0, len(apps))
	for _, app := range apps {
		if app.HealthCheck != nil || app.ContainerStopped() {
			keep[app.Name] = true
			checked = append(checked, app)
		}
	}

	c.mu.Lock()
	for name, rec := range c.records {
		rec.active = keep[name]
		if !rec.active && time.Since(rec.Result.CheckedAt) > inactiveRetention {
			delete(c.records, name)
		}
	}
	c.mu.Unlock()

	r := runner{
		client:           c.httpClient,
		insecureClient:   c.insecureClient,
		interval:         c.interval,
		timeout:          c.timeout,
		onTransition:     c.onTransition,
		failureThreshold: c.failureThreshold,
	}
	for _, app := range checked {
		go c.runCheck(ctx, r, app)
	}

	log.Printf("[health] started health checks for %d apps", len(keep))
}

// Stop cancels all running health check goroutines.
func (c *Checker) Stop() {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

// GetStatus returns the last known health status for an app.
func (c *Checker) GetStatus(appName string) Result {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if rec, ok := c.records[appName]; ok && rec.active {
		return rec.Result.clone()
	}
	return Result{AppName: appName, Status: StatusUnknown}
}

// GetAll returns the health status for all checked apps.
func (c *Checker) GetAll() []Result {
	c.mu.RLock()
	defer c.mu.RUnlock()
	results := make([]Result, 0, len(c.records))
	for _, rec := range c.records {
		if rec.active {
			results = append(results, rec.Result.clone())
		}
	}
	return results
}

func (r Result) clone() Result {
	r.History = append([]bool(nil), r.History...)
	return r
}

// runner holds the settings captured when a round of checks is started, so
// a later Configure call never races with checks already in flight.
type runner struct {
	client           *http.Client
	insecureClient   *http.Client
	onTransition     TransitionFunc
	interval         time.Duration
	timeout          time.Duration
	failureThreshold int
}

// runCheck periodically checks a single app's health.
func (c *Checker) runCheck(ctx context.Context, r runner, app config.App) {
	// Run immediately on start
	c.check(ctx, r, app)

	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.check(ctx, r, app)
		}
	}
}

// check performs a single health check and records the result.
func (c *Checker) check(ctx context.Context, r runner, app config.App) {
	start := time.Now()
	var status Status
	var errMsg string

	switch {
	case app.ContainerStopped():
		status, errMsg = StatusDown, "container "+app.ContainerState
	case app.HealthCheck.Type == "http":
		status, errMsg = r.checkHTTP(ctx, app)
	case app.HealthCheck.Type == "tcp":
		status, errMsg = r.checkTCP(ctx, app)
	default:
		status = StatusUnknown
		errMsg = fmt.Sprintf("unknown check type: %s", app.HealthCheck.Type)
	}

	current := Result{
		AppName:   app.Name,
		Status:    status,
		Latency:   time.Since(start).Milliseconds(),
		CheckedAt: time.Now(),
		Error:     errMsg,
	}

	c.mu.Lock()
	// A cancelled round must not record a bogus "down" result. Start cancels
	// before it takes the lock, so nothing stale can get past this check.
	if ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	rec := c.records[app.Name]
	if rec == nil {
		rec = &record{active: true}
		c.records[app.Name] = rec
	}
	previous := rec.Result
	current.History = slices.Clone(previous.History)
	if status != StatusUnknown {
		current.History = append(current.History, status == StatusUp)
		if len(current.History) > HistorySize {
			current.History = current.History[len(current.History)-HistorySize:]
		}
	}
	rec.Result = current
	previous.Status = rec.Confirmed
	flipped := rec.confirm(status, r.failureThreshold)
	c.mu.Unlock()

	if flipped && r.onTransition != nil {
		r.onTransition(app, previous.clone(), current.clone())
	}
}

// confirm updates the alerting state with a new check outcome and reports
// whether the app is now confirmed down or has recovered.
func (rec *record) confirm(status Status, failureThreshold int) bool {
	switch status {
	case StatusUp:
		recovered := rec.Confirmed == StatusDown
		rec.Confirmed, rec.Failures = StatusUp, 0
		return recovered
	case StatusDown:
		rec.Failures++
		if rec.Confirmed == StatusUp && rec.Failures >= failureThreshold {
			rec.Confirmed = StatusDown
			return true
		}
	}
	return false
}

// checkURL joins the base URL (the health check's own, or else the app's)
// and the endpoint, without doubling the slash between them.
func checkURL(app config.App) string {
	base, endpoint := app.HealthCheck.URL, app.HealthCheck.Endpoint
	if base == "" {
		base = app.URL
	}
	if strings.HasPrefix(endpoint, "/") {
		base = strings.TrimRight(base, "/")
	}
	return base + endpoint
}

// checkHTTP performs an HTTP GET to the app's health check URL.
func (r runner) checkHTTP(ctx context.Context, app config.App) (Status, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL(app), http.NoBody)
	if err != nil {
		return StatusDown, err.Error()
	}
	client := r.client
	if app.HealthCheck.InsecureTLS {
		client = r.insecureClient
	}
	resp, err := client.Do(req)
	if err != nil {
		// Drop the `Get "<url>":` prefix — the URL is already shown on the card.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return StatusDown, err.Error()
	}
	defer resp.Body.Close()

	if (resp.StatusCode >= 200 && resp.StatusCode < 400) || slices.Contains(app.HealthCheck.AcceptStatus, resp.StatusCode) {
		return StatusUp, ""
	}
	return StatusDown, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

// checkTCP attempts a TCP dial to the health check endpoint.
func (r runner) checkTCP(ctx context.Context, app config.App) (Status, string) {
	dialer := net.Dialer{Timeout: r.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", app.HealthCheck.Endpoint)
	if err != nil {
		return StatusDown, err.Error()
	}
	conn.Close()
	return StatusUp, ""
}
