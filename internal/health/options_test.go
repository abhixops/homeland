package health

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/abhixops/homeland/internal/config"
)

func checkOnce(t *testing.T, app config.App) Result {
	t.Helper()
	c := NewChecker(60, 1)
	defer c.Stop()
	c.Start([]config.App{app})
	waitFor(t, func() bool { return c.GetStatus(app.Name).Status != StatusUnknown })
	return c.GetStatus(app.Name)
}

func TestCheckURLOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	app := config.App{Name: "a", URL: "http://127.0.0.1:1",
		HealthCheck: &config.HealthCheck{Type: "http", Endpoint: "/health", URL: srv.URL + "/"}}
	if got := checkOnce(t, app); got.Status != StatusUp {
		t.Fatalf("got %+v, want up", got)
	}
}

func TestAcceptStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	app := httpApp("a", srv.URL)
	if got := checkOnce(t, app); got.Status != StatusDown {
		t.Fatalf("401 by default: got %q, want down", got.Status)
	}
	app.HealthCheck.AcceptStatus = []int{401}
	if got := checkOnce(t, app); got.Status != StatusUp {
		t.Fatalf("401 accepted: got %+v, want up", got)
	}
}

func TestInsecureTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	app := httpApp("a", srv.URL)
	if got := checkOnce(t, app); got.Status != StatusDown {
		t.Fatalf("self-signed by default: got %q, want down", got.Status)
	}
	app.HealthCheck.InsecureTLS = true
	if got := checkOnce(t, app); got.Status != StatusUp {
		t.Fatalf("insecure_tls: got %+v, want up", got)
	}
}

func TestStoppedContainerIsDown(t *testing.T) {
	for _, hc := range []*config.HealthCheck{nil, {Type: "http", Endpoint: "/"}} {
		got := checkOnce(t, config.App{Name: "a", ContainerState: "exited", HealthCheck: hc})
		if got.Status != StatusDown || got.Error != "container exited" {
			t.Fatalf("got %+v, want down / container exited", got)
		}
	}
}

func TestConfirmNeedsConsecutiveFailures(t *testing.T) {
	steps := []struct {
		status Status
		flips  bool
	}{
		{StatusDown, false}, {StatusDown, false}, {StatusDown, false}, // never been up: no alert
		{StatusUp, false},                      // so no recovery either
		{StatusDown, false}, {StatusUp, false}, // blip
		{StatusDown, false}, {StatusUnknown, false}, {StatusDown, false}, {StatusDown, true}, // third failure
		{StatusDown, false},
		{StatusUp, true}, {StatusUp, false},
	}
	rec := &record{}
	for i, s := range steps {
		if got := rec.confirm(s.status, 3); got != s.flips {
			t.Fatalf("step %d (%s): flipped = %v, want %v", i, s.status, got, s.flips)
		}
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "state.json")
	old := NewChecker(60, 1)
	if err := old.LoadState(path); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	old.records["a"] = &record{active: true, Confirmed: StatusDown, Failures: 4,
		Result: Result{AppName: "a", Status: StatusDown, CheckedAt: time.Now(), History: []bool{true, false}}}
	if err := old.SaveState(path); err != nil {
		t.Fatal(err)
	}

	c := NewChecker(60, 1)
	defer c.Stop()
	if err := c.LoadState(path); err != nil {
		t.Fatal(err)
	}
	recovered := make(chan Result, 1)
	c.OnTransition(func(_ config.App, _, cur Result) { recovered <- cur })
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	// Docker apps can be listed late; their history must wait for them.
	c.Start(nil)
	if got := c.GetStatus("a").Status; got != StatusUnknown {
		t.Fatalf("unlisted app reported as %q", got)
	}
	c.Start([]config.App{httpApp("a", srv.URL)})
	select {
	case got := <-recovered:
		if len(got.History) != 3 {
			t.Fatalf("history = %v, want 3 entries", got.History)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no recovery alert for an app that was down before the restart")
	}
}

func TestLoadStateRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewChecker(60, 1).LoadState(path); err == nil {
		t.Fatal("expected an error")
	}
}

func TestOldInactiveRecordsAreDropped(t *testing.T) {
	c := NewChecker(60, 1)
	defer c.Stop()
	c.records["recent"] = &record{Result: Result{CheckedAt: time.Now()}}
	c.records["old"] = &record{Result: Result{CheckedAt: time.Now().Add(-inactiveRetention - time.Hour)}}
	c.Start(nil)
	if c.records["recent"] == nil || c.records["old"] != nil {
		t.Fatalf("records = %v, want only recent", c.records)
	}
}
