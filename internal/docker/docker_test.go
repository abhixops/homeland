package docker

import (
	"reflect"
	"testing"

	"github.com/abhixops/homeland/internal/config"
	"github.com/docker/docker/api/types/container"
)

func TestMergeWithConfigOrderIsStable(t *testing.T) {
	yaml := []config.Group{{Name: "Media", Apps: []config.App{{Name: "Jellyfin"}}}}
	discovered := map[string][]config.App{
		"Zeta":  {{Name: "z"}},
		"Alpha": {{Name: "a"}},
		"Media": {{Name: "Jellyfin"}, {Name: "Radarr"}}, // Jellyfin duplicates YAML
		"Mid":   {{Name: "m"}},
	}

	for range 20 { // map order is random; repeat to catch instability
		got := MergeWithConfig(yaml, discovered)
		var names []string
		for _, g := range got {
			names = append(names, g.Name)
		}
		want := []string{"Media", "Alpha", "Mid", "Zeta"}
		if len(names) != len(want) {
			t.Fatalf("groups = %v, want %v", names, want)
		}
		for i := range want {
			if names[i] != want[i] {
				t.Fatalf("groups = %v, want %v", names, want)
			}
		}
		if n := len(got[0].Apps); n != 2 {
			t.Fatalf("Media has %d apps, want 2 (YAML Jellyfin + docker Radarr)", n)
		}
	}
}

func TestSignatureIgnoresOrder(t *testing.T) {
	a := map[string][]config.App{"G": {{Name: "x"}, {Name: "y"}}, "H": {{Name: "z"}}}
	b := map[string][]config.App{"H": {{Name: "z"}}, "G": {{Name: "y"}, {Name: "x"}}}
	if signature(a) != signature(b) {
		t.Fatal("signature should not depend on order")
	}
	b["H"][0].URL = "http://changed"
	if signature(a) == signature(b) {
		t.Fatal("signature should change when an app's URL changes")
	}
}

func TestBuildAppsStoppedContainers(t *testing.T) {
	summary := func(name, state string) container.Summary {
		return container.Summary{State: state, Labels: map[string]string{LabelName: name, LabelURL: "http://" + name}}
	}
	apps, groups := buildApps([]container.Summary{
		summary("web", "exited"), // old copy of the running one below
		summary("web", "running"),
		summary("db", "exited"),
		summary("db", "exited"),
		{State: "running"}, // no labels
	})
	if len(apps) != 2 || len(groups["Docker"]) != 2 {
		t.Fatalf("apps = %+v, want web and db once each", apps)
	}
	if apps[0].Name != "web" || apps[0].ContainerStopped() {
		t.Errorf("web = %+v, want the running copy", apps[0])
	}
	if apps[1].Name != "db" || !apps[1].ContainerStopped() {
		t.Errorf("db = %+v, want stopped", apps[1])
	}
}

func TestSignatureChangesWithStateAndCheck(t *testing.T) {
	sig := func(a config.App) string { return signature(map[string][]config.App{"G": {a}}) }
	base := sig(config.App{Name: "a", ContainerState: "running", HealthCheck: &config.HealthCheck{Endpoint: "/"}})
	if base == sig(config.App{Name: "a", ContainerState: "exited", HealthCheck: &config.HealthCheck{Endpoint: "/"}}) {
		t.Error("state change not detected")
	}
	if base == sig(config.App{Name: "a", ContainerState: "running", HealthCheck: &config.HealthCheck{Endpoint: "/x"}}) {
		t.Error("health check change not detected")
	}
}

func TestHealthCheckFromLabels(t *testing.T) {
	const url = "http://app"
	tests := map[string]struct {
		labels  map[string]string
		want    *config.HealthCheck
		wantErr bool
	}{
		"default":     {map[string]string{LabelURL: url}, &config.HealthCheck{Type: "http", Endpoint: "/"}, false},
		"nothing":     {map[string]string{}, nil, false},
		"none":        {map[string]string{LabelURL: url, LabelCheckType: "none"}, nil, false},
		"tcp":         {map[string]string{LabelCheckType: "tcp", LabelCheckEndpoint: "db:5432"}, &config.HealthCheck{Type: "tcp", Endpoint: "db:5432"}, false},
		"tcp no port": {map[string]string{LabelCheckType: "tcp"}, nil, true},
		"all options": {
			map[string]string{LabelCheckURL: "https://app:1", LabelCheckEndpoint: "/h", LabelCheckAccept: "401, 403", LabelCheckInsecure: "true"},
			&config.HealthCheck{Type: "http", URL: "https://app:1", Endpoint: "/h", AcceptStatus: []int{401, 403}, InsecureTLS: true}, false,
		},
		"bad values": {
			map[string]string{LabelURL: url, LabelCheckType: "icmp", LabelCheckAccept: "abc", LabelCheckInsecure: "maybe"},
			&config.HealthCheck{Type: "http", Endpoint: "/"}, true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := healthCheckFromLabels(tt.labels)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
