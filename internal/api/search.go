package api

import (
	"cmp"
	"slices"
	"strings"

	"github.com/abhixops/homeland/internal/health"
)

// searchResult is an app or bookmark that matches a search.
type searchResult struct {
	Name        string
	URL         string
	Description string
	IconURL     string // empty when a bookmark has no icon; Label is shown instead
	Label       string
	Health      health.Result
	score       int
	IsBookmark  bool
}

// search returns the apps and bookmarks matching query, best match first.
// Equally good matches keep their dashboard order, with apps before bookmarks.
func (h *Handler) search(query string) []searchResult {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	cfg := h.ConfigMgr.Get()

	var results []searchResult
	for _, g := range h.getMergedGroups(cfg) {
		for i := range g.Apps {
			app := &g.Apps[i]
			if score := matchScore(app.Name, app.Description, query); score > 0 {
				results = append(results, searchResult{
					Name:        app.Name,
					URL:         app.URL,
					Description: app.Description,
					IconURL:     h.IconFetcher.GetIconURL(app.Icon),
					Health:      h.HealthChecker.GetStatus(app.Name),
					score:       score,
				})
			}
		}
	}
	for _, bg := range cfg.Bookmarks {
		for _, bm := range bg.Bookmarks {
			if score := matchScore(bm.Name, bm.Description, query); score > 0 {
				r := searchResult{
					Name:        bm.Name,
					URL:         bm.URL,
					Description: bm.Description,
					Label:       bookmarkLabel(bm),
					IsBookmark:  true,
					score:       score,
				}
				if bm.Icon != "" {
					r.IconURL = h.IconFetcher.GetIconURL(bm.Icon)
				}
				results = append(results, r)
			}
		}
	}

	slices.SortStableFunc(results, func(a, b searchResult) int { return cmp.Compare(b.score, a.score) })
	return results
}

// matchScore rates how well a lowercase query matches; 0 means no match.
// Enter opens the first result, so a clear name match must beat a loose one.
func matchScore(name, description, query string) int {
	name, description = strings.ToLower(name), strings.ToLower(description)
	switch {
	case strings.HasPrefix(name, query):
		return 5
	case strings.Contains(name, query):
		return 4
	case strings.Contains(description, query):
		return 3
	case fuzzyMatch(name, query):
		return 2
	case fuzzyMatch(description, query):
		return 1
	}
	return 0
}
