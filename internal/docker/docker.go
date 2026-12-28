// Package docker provides auto-discovery of services via Docker container labels.
package docker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abhixops/homeland/internal/config"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
)

// Label constants for Docker service discovery.
const (
	LabelName  = "homepage.name"
	LabelIcon  = "homepage.icon"
	LabelURL   = "homepage.url"
	LabelGroup = "homepage.group"
	LabelDesc  = "homepage.description"

	LabelCheckType     = "homepage.healthcheck.type" // http (default), tcp or none
	LabelCheckEndpoint = "homepage.healthcheck.endpoint"
	LabelCheckURL      = "homepage.healthcheck.url"
	LabelCheckAccept   = "homepage.healthcheck.accept_status" // e.g. "401,403"
	LabelCheckInsecure = "homepage.healthcheck.insecure_tls"
)

// Discovery manages Docker container discovery and merging with YAML config.
type Discovery struct {
	client     *client.Client
	cancel     context.CancelFunc
	onChange   func()
	groups     map[string][]config.App // group name → apps
	signature  string                  // fingerprint of the last discovered set
	apps       []config.App
	mu         sync.RWMutex
	refreshInt time.Duration
	available  bool
}

// OnChange registers a callback fired after a discovery run finds a
// different set of apps than the previous run.
func (d *Discovery) OnChange(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onChange = fn
}

// NewDiscovery creates a new Docker discovery instance.
// It attempts to connect to Docker immediately, but if the daemon is not yet
// available (common after system restarts), it will retry automatically on
// each discovery tick rather than permanently failing.
func NewDiscovery(refreshInterval time.Duration) *Discovery {
	d := &Discovery{
		groups:     make(map[string][]config.App),
		refreshInt: refreshInterval,
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		log.Printf("[docker] Docker client unavailable: %v", err)
		// No client at all — cannot retry without a client handle.
		d.available = false
		return d
	}

	// Store the client regardless of Ping outcome so we can retry later.
	d.client = cli

	// Attempt initial connection (non-blocking on failure).
	if !d.tryConnect() {
		log.Println("[docker] Docker daemon not reachable at startup, will retry in background")
	}

	return d
}

// tryConnect attempts to ping the Docker daemon. Returns true on success.
// Safe to call repeatedly; it is a no-op if already connected.
func (d *Discovery) tryConnect() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.available {
		return true
	}
	if d.client == nil {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, err := d.client.Ping(ctx); err != nil {
		log.Printf("[docker] Docker daemon not reachable: %v", err)
		return false
	}

	d.available = true
	log.Println("[docker] connected to Docker daemon")
	return true
}

// IsAvailable returns true if Docker is reachable.
func (d *Discovery) IsAvailable() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.available
}

// Start begins periodic container discovery in a background goroutine.
// If Docker is not yet available, the ticker loop will retry the connection
// on each cycle until it succeeds.
func (d *Discovery) Start() {
	// If we don't even have a client handle, there's nothing to retry.
	if d.client == nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel

	// Discover immediately (if connected)
	if d.IsAvailable() {
		d.Discover()
	}

	go func() {
		ticker := time.NewTicker(d.refreshInt)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// If not yet connected, attempt reconnection before discovering.
				if !d.IsAvailable() {
					d.tryConnect()
				}
				if d.IsAvailable() {
					d.Discover()
				}
			}
		}
	}()
}

// Stop cancels the discovery goroutine.
func (d *Discovery) Stop() {
	if d.cancel != nil {
		d.cancel()
	}
}

// Discover queries Docker for containers with homepage labels. Stopped
// containers are included so they show as down instead of disappearing.
func (d *Discovery) Discover() {
	if !d.IsAvailable() {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	containers, err := d.client.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", LabelName)),
	})
	if err != nil {
		log.Printf("[docker] failed to list containers: %v", err)
		return
	}

	apps, groups := buildApps(containers)
	sig := signature(groups)

	d.mu.Lock()
	changed := sig != d.signature
	d.apps = apps
	d.groups = groups
	d.signature = sig
	onChange := d.onChange
	d.mu.Unlock()

	if changed {
		log.Printf("[docker] discovered %d apps in %d groups", len(apps), len(groups))
		if onChange != nil {
			onChange()
		}
	}
}

// buildApps turns labelled containers into apps, as a flat list and by group.
func buildApps(containers []container.Summary) ([]config.App, map[string][]config.App) {
	// A stopped container is ignored when another one has the same name, e.g.
	// the old copy left behind while a container is being recreated.
	running := make(map[string]bool)
	for i := range containers {
		if containers[i].State == "running" {
			running[containers[i].Labels[LabelName]] = true
		}
	}
	stoppedSeen := make(map[string]bool)

	groups := make(map[string][]config.App)
	var apps []config.App
	for i := range containers {
		labels := containers[i].Labels
		name, ok := labels[LabelName]
		if !ok {
			continue // Skip containers without homepage labels
		}

		app := config.App{
			Name:           name,
			URL:            labels[LabelURL],
			Icon:           labels[LabelIcon],
			Description:    labels[LabelDesc],
			Source:         "docker",
			ContainerState: string(containers[i].State),
		}
		if app.ContainerStopped() {
			if running[name] || stoppedSeen[name] {
				continue
			}
			stoppedSeen[name] = true
		}

		hc, err := healthCheckFromLabels(labels)
		if err != nil {
			log.Printf("[docker] %s: ignoring invalid health check label: %v", name, err)
		}
		app.HealthCheck = hc

		groupName := labels[LabelGroup]
		if groupName == "" {
			groupName = "Docker"
		}
		groups[groupName] = append(groups[groupName], app)
		apps = append(apps, app)
	}
	return apps, groups
}

// healthCheckFromLabels builds the health check for a container. Without any
// health check labels it is an HTTP request to the root of the app's URL. It
// returns nil when there is nothing to check. Invalid labels are reported in
// the error and skipped; the returned check is still usable.
func healthCheckFromLabels(labels map[string]string) (*config.HealthCheck, error) {
	var errs []error
	hc := &config.HealthCheck{
		Type:     strings.ToLower(strings.TrimSpace(labels[LabelCheckType])),
		Endpoint: labels[LabelCheckEndpoint],
		URL:      labels[LabelCheckURL],
	}

	switch hc.Type {
	case "none":
		return nil, nil
	case "tcp":
		if hc.Endpoint == "" {
			return nil, fmt.Errorf("%s must be host:port for a tcp check", LabelCheckEndpoint)
		}
		return hc, nil
	case "", "http":
	default:
		errs = append(errs, fmt.Errorf("%s: unknown type %q, using http", LabelCheckType, hc.Type))
	}
	hc.Type = "http"
	if labels[LabelURL] == "" && hc.URL == "" {
		return nil, errors.Join(errs...)
	}
	if hc.Endpoint == "" {
		hc.Endpoint = "/"
	}

	if v := labels[LabelCheckInsecure]; v != "" {
		insecure, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", LabelCheckInsecure, err))
		}
		hc.InsecureTLS = insecure
	}
	if v := labels[LabelCheckAccept]; v != "" {
		for _, field := range strings.Split(v, ",") {
			code, err := strconv.Atoi(strings.TrimSpace(field))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", LabelCheckAccept, err))
				continue
			}
			hc.AcceptStatus = append(hc.AcceptStatus, code)
		}
		if err := hc.Validate(); err != nil {
			errs = append(errs, err)
			hc.AcceptStatus = nil
		}
	}
	return hc, errors.Join(errs...)
}

// signature returns a stable fingerprint of the discovered apps, used to
// detect when the set changes between runs.
func signature(groups map[string][]config.App) string {
	var parts []string
	for group, apps := range groups {
		for _, a := range apps {
			parts = append(parts, strings.Join([]string{group, a.Name, a.URL, a.Icon, a.Description, a.ContainerState, checkSignature(a.HealthCheck)}, "\x00"))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

func checkSignature(hc *config.HealthCheck) string {
	if hc == nil {
		return ""
	}
	return fmt.Sprintf("%+v", *hc)
}

// GetApps returns all discovered Docker apps.
func (d *Discovery) GetApps() []config.App {
	d.mu.RLock()
	defer d.mu.RUnlock()
	result := make([]config.App, len(d.apps))
	copy(result, d.apps)
	return result
}

// GetGroups returns discovered apps organized by group.
func (d *Discovery) GetGroups() map[string][]config.App {
	d.mu.RLock()
	defer d.mu.RUnlock()
	result := make(map[string][]config.App)
	for k, v := range d.groups {
		apps := make([]config.App, len(v))
		copy(apps, v)
		result[k] = apps
	}
	return result
}

// ContainerCount returns the number of running containers.
// If Docker was previously unreachable, it attempts a reconnection first.
func (d *Discovery) ContainerCount() int {
	if !d.IsAvailable() {
		// Attempt lazy reconnection so metrics recover without waiting
		// for the next discovery tick.
		if !d.tryConnect() {
			return 0
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	containers, err := d.client.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		log.Printf("[docker] failed to count containers: %v", err)
		return 0
	}
	return len(containers)
}

// MergeWithConfig combines YAML-defined groups with Docker-discovered groups.
// YAML apps take precedence: if an app with the same name exists in both, the YAML version wins.
func MergeWithConfig(yamlGroups []config.Group, dockerGroups map[string][]config.App) []config.Group {
	// Build a set of YAML app names for deduplication
	yamlApps := make(map[string]bool)
	for _, g := range yamlGroups {
		for _, a := range g.Apps {
			yamlApps[a.Name] = true
		}
	}

	// Index YAML groups by name for merging
	groupIndex := make(map[string]int)
	result := make([]config.Group, len(yamlGroups))
	copy(result, yamlGroups)
	for i, g := range result {
		groupIndex[g.Name] = i
	}

	// Merge Docker apps into existing or new groups. Map iteration order is
	// random, so walk group names in sorted order to keep the grid stable.
	names := make([]string, 0, len(dockerGroups))
	for name := range dockerGroups {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, groupName := range names {
		apps := dockerGroups[groupName]
		var newApps []config.App
		for _, app := range apps {
			if !yamlApps[app.Name] {
				newApps = append(newApps, app)
			}
		}
		if len(newApps) == 0 {
			continue
		}

		if idx, exists := groupIndex[groupName]; exists {
			result[idx].Apps = append(result[idx].Apps, newApps...)
		} else {
			result = append(result, config.Group{
				Name: groupName,
				Icon: "docker",
				Apps: newApps,
			})
		}
	}

	return result
}
