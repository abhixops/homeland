# Homeland 🏠

A lightweight, self-hosted homepage dashboard for homelab environments. Built with **Go**, **HTMX**, **Alpine.js**, and **Tailwind CSS**.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-green)

---

## ✨ Features

- **App Grid** — Responsive grid with icons, grouped into collapsible sections
- **Health Monitoring** — Real-time HTTP/TCP health checks with status dots, latency/error tooltips, and an optional uptime history bar (last 30 checks)
- **Down Alerts** — Optional webhook when an app goes down or recovers (generic JSON or ntfy)
- **Docker Auto-Discovery** — Automatically detects running containers via Docker labels
- **System Metrics** — CPU, memory, disk, uptime, and container count widgets
- **Calendar Widget** — Minimal current month calendar with today highlighted
- **Instant Search** — Fuzzy search with `/` keyboard shortcut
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

**Alerts:** with `notify.webhook_url` set, Homeland sends one POST when an app
goes from up to down and one when it recovers. The `json` format includes the
summary under `text`, `content` and `message` plus structured fields
(`app`, `status`, `previous`, `error`, `url`, `time`). The `ntfy` format sends
plain text with ntfy's `Title`/`Tags`/`Priority` headers.

**Disk widget:** shows usage of `/` by default. Set `HOMELAND_DISK_PATH` to
watch a different mount (inside Docker, bind-mount the host path first).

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
```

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

### Optional external website observations

A YAML app can display SiteWatcher results alongside its existing local health
check. This is a read-only public status-page integration; it does not change
health dots, service totals, history or alerts.

```yaml
groups:
  - name: Websites
    apps:
      - name: Example
        url: https://example.com
        sitewatcher:
          status_page: https://monitoring.kurkov.dev/demo
          domain: example.com # exact domains[].domain from your public page
```

Use your own public status-page URL and a domain published on that page. The demo
URL illustrates the format; it does not monitor `example.com`. No owner URL,
credentials or query token is supported. Only public HTTPS destinations on port
443 are accepted. Redirects and private/reserved destinations are rejected.

Homeland reads `<status_page>/data?days=1` with a five-second timeout, a 2 MiB
response limit and a one-minute cache (including failures). Each card shows the
matching domain's `current_state` independently of the percentage. `paused` and
`no_recent_data` remain separate states; errors, missing domains, malformed data
or a response window older than five minutes show **External: no data**. Previous
cached results are discarded after a failed refresh. No website outage is inferred
from a fetch failure or from the historical `latest_availability` field.

The percentage describes successful saved HTTP observations during the last day,
not a time-based SLA. The saved count includes unknown observations; a day with
only unknown results has no percentage. Nothing is fetched when the optional
binding is absent. External observations appear on app cards, not search results.
