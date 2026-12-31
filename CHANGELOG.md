# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).


## [Unreleased]
### Added
- Optional `embeds` section: iframe panels for external `http`/`https` pages,
  with a configurable height (default `24rem`) and full-width or sidebar
  placement. Embeds are not refreshed by the periodic HTMX updates.
- Embed `placement: main` draws panels under the app groups in a responsive
  two-column grid. Existing `full_width` configs keep their previous layout.
- Optional `embeds_title` adds a collapsible group-style heading above
  `placement: main` embeds, with a count of those panels.
- Optional `settings.background` shows a fixed cover image, with the same
  `blur`, `saturate`, `brightness` and `opacity` fields as Homepage.
- Embed `header: false` hides the name and Open link so the iframe fills
  the card. `embeds_header` sets the default for every embed.
- Optional `settings.disks` adds extra mounts to the top metrics bar.
  A missing or unmounted path shows as unavailable. `settings.disk_label`
  renames the built-in root meter and defaults to `Disk`.
- Optional header and icon settings: `icon_size`, `icon_background`,
  `logo_size`, `hide_search`, `hide_theme_toggle`, `hide_reload`,
  `metrics_position` and `card_opacity`. Unset values keep the current look.
- Config changes are also picked up by polling the file time, so atomic
  replaces and Docker bind mounts still reload. An invalid file keeps the
  last good config.

### Fixed
- `card_opacity` applies to app cards only. Bookmark rows stay transparent.
  `icon_size` no longer enlarges bookmark icons, which stay at 28px.

## [v2.2.5]
### Added
- Health check options: `url` (check a different address than the link),
  `accept_status` (extra codes that count as up) and `ca_cert`
  (trust a self-signed certificate or private CA).
- `homepage.healthcheck.*` Docker labels for the same options.
- Search includes bookmarks and ranks the best match first; arrow keys select a
  result and Enter opens it.
- Uptime history survives restarts. In Docker, mount `./homeland-data` to
  `/app/data` (see `docker-compose.yml`) to keep it when the container is
  recreated.

### Changed
- Down alerts are sent after 3 failed checks in a row instead of 1. Set
  `settings.notify.failure_threshold: 1` for the old behavior.
- Stopped containers with `homepage.*` labels show as down instead of
  disappearing.

### Fixed
- The calendar highlights today in the browser's timezone, matching the clock,
  instead of the server's.

## [v2.1.5] 26-12-2026
### Fixed
- One-character bookmark names no longer blank the whole page.
- Negative health-check `interval`/`timeout` values are rejected with an error
  instead of crashing the server.
- The container no longer turns "unhealthy" when auth is enabled or the port is
  changed; the Docker health check uses a new unauthenticated `GET /healthz`.
- Published Docker images report their release version instead of `dev`.
- Hot reload on Linux now notices editors that replace the config file on save.
- Search is available on small screens.

## [v2.1.4]
### Added
- Health tooltip on each app showing latency, last error, and recent uptime %.
- Optional uptime history bar on each app card (last 30 checks, kept in memory);
  enable with `settings.health_check.show_history: true`.
- Disk usage widget in the metrics bar (`HOMELAND_DISK_PATH` to pick the mount).
- Optional webhook alerts when an app goes down or recovers (`settings.notify`).
- Build version in the footer and at `GET /api/version`.

### Changed
- Redesigned UI: single sticky header with live metrics, greeting with date and
  clock, "X of Y services online" summary, compact app tiles, minimal group
  headers, tighter calendar and bookmarks, softer dark theme.
- Metrics bar no longer overlaps on narrow screens; items wrap and stay centered.

### Fixed
- Docker-discovered apps are now health-checked (they always showed "unknown").
- Docker-discovered groups keep a stable order instead of shuffling on refresh.
- Auth settings and health-check interval/timeout now apply on hot reload.
- `POST /api/reload` re-reads the config file instead of only restarting checks.
- Cross-site POST requests are rejected (CSRF protection).
- Icon names containing paths (e.g. `../`) are rejected.
- `.gitignore` patterns were prefixed with `+` and never matched; generated CSS,
  `.fiber.gz` files and the icon cache are no longer tracked.
- Docker image now embeds the version passed via `--build-arg VERSION`.
- Reload button now refreshes the page after reloading the config and shows
  an error when the config is invalid (it previously did nothing visible).

## [v2.0.0] 04-07-2026
### Added
- Added a **Bookmarks** section.

### Changed
- Moved the **Metrics** display from the right sidebar to below the navigation bar.

### Fixed
- Resolved [#2](https://github.com/abhixops/homeland/issues/2).