package api

import (
	"os"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestSearchRanksAppsAndBookmarks(t *testing.T) {
	_, cfgPath, h := newTestAppWithHandler(t)
	if err := os.WriteFile(cfgPath, []byte(`
groups:
  - name: Dev
    apps:
      - {name: Portainer, url: "http://p", description: "digital things"}
      - {name: Forgejo, url: "http://f", description: "git hosting"}
      - {name: Gitea, url: "http://g"}
bookmarks:
  - name: Links
    bookmarks:
      - {name: GitHub, url: "https://github.com", abbr: GH}
      - {name: My GitLab, url: "https://gitlab.com"}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.ConfigMgr.Reload(); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, r := range h.search(" Git ") {
		got = append(got, r.Name)
	}
	if want := "Gitea,GitHub,My GitLab,Portainer,Forgejo"; strings.Join(got, ",") != want {
		t.Errorf("results = %v, want %s", got, want)
	}
	if r := h.search("github"); len(r) != 1 || !r[0].IsBookmark || r[0].Label != "GH" {
		t.Errorf("github = %+v, want one bookmark labelled GH", r)
	}
	if r := h.search("  "); r != nil {
		t.Errorf("blank query returned %v", r)
	}
}

func TestSearchPartialMarkup(t *testing.T) {
	app, _ := newTestApp(t)
	_, body := get(t, app, fiber.MethodGet, "/partial/search?q=Jelly")
	for _, want := range []string{`data-query="Jelly"`, `role="option"`, `id="search-option-0"`, "Jellyfin"} {
		if !strings.Contains(body, want) {
			t.Errorf("results missing %q", want)
		}
	}
	if _, body := get(t, app, fiber.MethodGet, "/partial/search?q=zzz"); !strings.Contains(body, "No apps or bookmarks found") {
		t.Errorf("no-match body = %.200q", body)
	}
}
