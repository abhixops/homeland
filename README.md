# Homeland 🏠

A lightweight, self-hosted homepage dashboard for homelab environments. Built with **Go**, **HTMX**, **Alpine.js**, and **Tailwind CSS**.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-green)

---

## ✨ Features

- **App Grid** — Responsive grid with icons, grouped into collapsible sections
- **Health Monitoring** — Real-time HTTP/TCP health checks with status dots, latency/error tooltips, and an optional uptime history bar (last 30 checks, kept across restarts)
- **Down Alerts** — Optional webhook when an app goes down or recovers (generic JSON or ntfy)
- **Docker Auto-Discovery** — Automatically detects running containers via Docker labels
- **System Metrics** — CPU, memory, disk, optional extra mounts, uptime, and container count widgets
- **Calendar Widget** — Minimal current month calendar with today highlighted
- **Embeds** — Optional iframe panels for external pages such as poster or status displays
- **Background** — Optional wallpaper with the same blur, saturate, brightness and opacity fields as Homepage
- **Instant Search** — Fuzzy search over apps and bookmarks: `/` to focus, arrow keys to move, Enter to open
- **Dark Mode** — Beautiful dark theme with toggle and persistence
- **Hot Reload** — Config changes apply without restart
- **Basic Auth** — Optional authentication toggle
- **REST API** — JSON endpoints for all data
- **Icon Fetching** — Automatic icons from [selfh.st](https://selfh.st/icons) CDN

---

## 🚀 Quick Start

### Docker Compose (Recommended)

```bash
git clone https://github.com/abhixops/homeland.git
cd homeland
docker compose up -d
```

Open [http://localhost:3000](http://localhost:3000)

### From Source

```bash
# Install dependencies
go mod download
npm install

# Build Tailwind CSS
npx tailwindcss -i web/static/css/app.css -o web/static/css/tailwind.css --minify

# Run
go run ./cmd/homeland/
```

---

## ⚙️ Configuration

Edit `configs/homepage.yaml`:

```yaml
settings:
  title: "My Homelab"
  port: 3000
  theme: dark
  health_check:
    interval: 30
    timeout: 5
    show_history: false   # uptime history bar under each app card
  auth:
    enabled: false
    username: admin
    password: changeme
  notify:
    webhook_url: ""   # e.g. https://ntfy.sh/my-homelab — empty disables alerts
    format: json      # json (Slack/Discord/Gotify-style) | ntfy
    failure_threshold: 3   # failed checks in a row before a down alert

groups:
  - name: Media
    apps:
      - name: Jellyfin
        url: http://localhost:8096
        icon: jellyfin
        description: Media server
        healthcheck:
          type: http
          endpoint: /health
```

Changes are auto-detected and applied without restart (everything except `port`).
The watcher follows the config directory, so an editor or deploy tool that
replaces the file is still seen, and a single-file Docker bind mount is watched
directly. If a filesystem event is missed, Homeland also checks the file time
every couple of seconds. An invalid file is logged and the last good config
stays in use.

**Background:** optional wallpaper under `settings.background`. Use a plain
URL or the object form. `blur`, `saturate` and `brightness` follow the
Tailwind backdrop-filter scales. `opacity` is 0–100 and means how much of
the image shows: the theme colour is overlaid at `1 - opacity/100`, matching
Homepage. Images may be `http`/`https` URLs or a local path such as
`/static/assets/wall.jpg`. Leave the key unset for the solid theme colour.

```yaml
settings:
  background: https://cdn.example/wall.jpg
```

```yaml
settings:
  background:
    image: https://cdn.example/wall.jpg
    blur: sm
    saturate: 100
    brightness: 100
    opacity: 75
```

**Embeds:** show an external page in a panel. Only `http` and `https` URLs
are accepted. `height` is a CSS length (default `24rem`). `placement` is
`main`, `sidebar` or `full`. `main` draws the panels under the app groups,
two columns on wide screens and one column on narrow screens. `full` spans
the page below the grid and sidebar. `sidebar` stacks them in the sidebar.
If `placement` is omitted, `full_width` still applies: the default is full
width, and `full_width: false` uses the sidebar. Optional `embeds_title`
adds a collapsible group-style heading above the main-column embeds, with
a count of those panels. Leave it unset for no heading. Each embed shows
a header with its name and an Open link. Set `header: false` on an embed,
or `embeds_header: false` as the default, to let the iframe fill the card.
The configured `height` is still the iframe height. They are drawn
with the page itself, so the periodic HTMX refreshes do not reload the
iframes. Reload the page after a config change to pick up embed edits.

```yaml
embeds_title: Posters    # optional heading above placement: main embeds
embeds_header: false     # optional; hide the per-embed name and Open link
embeds:
  - name: Now Playing
    url: https://playing.example.uk
    height: 27rem          # optional; default 24rem
    placement: main        # under the app groups, side by side on wide screens
    header: false          # iframe fills the card
  - name: Posters
    url: https://posters.example.uk/
    height: 27rem
    placement: main
    header: false
  - name: Status
    url: https://status.example.uk
    height: 16rem
    full_width: false      # sidebar; same as placement: sidebar
```

**Health checks:** by default a check requests the app's `url` plus `endpoint`
and any 200–399 response counts as up. These options adjust that:

```yaml
healthcheck:
  type: http                  # http | tcp (endpoint is then host:port)
  endpoint: /health
  url: http://jellyfin:8096   # check this address instead of the app's url
  accept_status: [401, 403]   # also count these as up
  ca_cert: configs/certs/jellyfin.pem   # trust this certificate (self-signed or private CA)
```

Use `url` when Homeland runs in Docker: there `localhost` means the Homeland
container itself, so check a container name or LAN address instead.

For an app with a self-signed certificate, save its certificate (not its private
key) next to your config and point `ca_cert` at it:

```bash
mkdir -p configs/certs
openssl s_client -connect 192.168.1.10:9443 </dev/null | openssl x509 > configs/certs/portainer.pem
```

The path is relative to the directory Homeland runs in (`/app` in Docker). The
certificate must not be expired and must list a name or IP address (SAN).

**Alerts:** with `notify.webhook_url` set, Homeland sends one POST when an app
that was up fails `failure_threshold` checks in a row (default 3, use 1 to alert
on the first failure), and one when it recovers. The dashboard shows a failure
right away. The `json` format includes the
summary under `text`, `content` and `message` plus structured fields
(`app`, `status`, `previous`, `error`, `url`, `time`). The `ntfy` format sends
plain text with ntfy's `Title`/`Tags`/`Priority` headers.

**Uptime history:** saved to `data/health-state.json` every 5 minutes and on
shutdown. Set `HOMELAND_DATA_DIR` to use another directory. With
`docker-compose.yml` it is stored in `./homeland-data` next to the compose file.

On Linux the container runs as user ID 1000, which must be able to write there.
If the log says "history will not survive a restart", run:

```bash
mkdir -p homeland-data && sudo chown 1000:1000 homeland-data
```

**Disk widget:** shows usage of `/` by default. Set `HOMELAND_DISK_PATH` to
watch a different mount (inside Docker, bind-mount the host path first).
The caption defaults to `Disk`. Set `settings.disk_label` to rename it.

**Extra disks:** `settings.disks` adds one meter per mount beside the root
disk. Each path must be absolute and must be a mount inside the container,
at the same path as on the host. A missing or unmounted path stays in the
bar as unavailable. A `disks` entry for the root path is skipped so the
root meter is not shown twice. An omitted `name` uses the last path segment.

```yaml
settings:
  disk_label: Root
  disks:
    - name: Media
      path: /mnt/media
    - name: Documents
      path: /mnt/documents
    - name: Archive
      path: /mnt/archive
```

In Docker, bind-mount those paths read-only, for example
`- /mnt/media:/mnt/media:ro`.

**Header and icons:** these settings are optional. Leaving them unset keeps
the current layout.

- `icon_size`: `sm`, `md`, `lg` or `xl` for app icons. `lg` is about 48px.
  Default `md`. Bookmark icons stay at the original 28px so the sidebar
  rows stay compact.
- `icon_background`: `false` removes the rounded tile behind app and
  bookmark icons.
- `logo_size`: `sm`, `md`, `lg` or `xl` for the header logo. Default `md`.
- `card_opacity`: `0`–`100`, how opaque app cards are. Bookmark rows stay
  transparent, with only the hover highlight. Lower values let a background
  image show through. About `15` matches a translucent card. Unset keeps
  the current card background.
- `hide_search`: `true` hides the search box and turns off the `/` shortcut.
- `hide_theme_toggle` and `hide_reload`: hide those header buttons.
- `metrics_position`: `below` (default) keeps the metrics strip under the
  header. `header` puts the meters on the title row, right-aligned. They
  still refresh every 10 seconds and wrap on a narrow screen.

```yaml
settings:
  icon_size: lg
  icon_background: false
  logo_size: lg
  card_opacity: 15
  hide_search: true
  hide_theme_toggle: true
  hide_reload: true
  metrics_position: header
```

---

## 🐳 Docker Auto-Discovery

Add labels to your containers:

```yaml
services:
  jellyfin:
    image: jellyfin/jellyfin
    labels:
      homepage.name: Jellyfin
      homepage.icon: jellyfin
      homepage.url: http://localhost:8096
      homepage.group: Media
      homepage.description: Media streaming
      # Optional; same meaning as the healthcheck options above
      homepage.healthcheck.type: http          # http | tcp | none
      homepage.healthcheck.endpoint: /health   # default /
      homepage.healthcheck.url: http://jellyfin:8096
      homepage.healthcheck.accept_status: "401,403"
      homepage.healthcheck.ca_cert: configs/certs/jellyfin.pem
```

Stopped containers stay on the dashboard and show as down. Removed containers
disappear.

---

## 📡 API Endpoints

| Method | Endpoint              | Description              |
|--------|-----------------------|--------------------------|
| GET    | `/api/apps`           | List all apps            |
| GET    | `/api/health`         | All health statuses      |
| GET    | `/api/health/:app`    | Single app health        |
| POST   | `/api/reload`         | Reload YAML config       |
| GET    | `/api/docker/discover`| Trigger Docker discovery |
| GET    | `/api/metrics`        | System metrics           |
| GET    | `/api/version`        | Build version            |
| GET    | `/healthz`            | Liveness probe (no auth) |

---

## 📁 Project Structure

```
cmd/homeland/        → Entry point
internal/
  config/            → YAML loader + hot-reload
  health/            → HTTP/TCP health checker
  docker/            → Docker auto-discovery
  icons/             → Icon fetching + caching
  metrics/           → System metrics (CPU/Mem/Uptime)
  auth/              → Basic auth middleware
  api/               → HTTP handlers + templates
web/
  templates/         → Go HTML templates (HTMX)
  static/            → CSS, JS, cached icons
configs/             → YAML config files
```

---

## 🗾 Screenshot

<div align="center">
  <img src="web/static/assets/demo.png" alt="Demo">
</div>

---

NOTE: User authentication is disabled by default, and the application ships with a default username and password. If you want to enable user authentication, please change the default credentials first.

---

## 📝 License

MIT
