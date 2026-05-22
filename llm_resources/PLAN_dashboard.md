# Dashboard Implementation Plan — Plain HTML + Chart.js

## Goal

Replace the stub `services/caddy/static/index.html` with a functional dashboard that satisfies the assignment requirements:

> A static dashboard that calls the API to show: top pages by event volume per site, a p75 LCP trend, active experiments.

## What the dashboard must show

| Widget | Data source | Description |
|---|---|---|
| Top pages by event volume per site | Go worker `/aggregates` endpoint | Table or bar chart of pages ranked by event count, filterable by site |
| p75 LCP trend | Go worker `/aggregates` endpoint | Line chart showing p75 LCP over time per (site_id, page_url) |
| Active experiments | API `/config/{site_id}` endpoint | List of active A/B experiments for a given site |

## Prerequisites

These must be completed before the dashboard can work end-to-end:

1. **Fix topic mismatch** — align Go worker to consume from `events` and connect to `redpanda:9093` (see `MISMATCH_producer_consumer.md`)
2. **Add `/aggregates` endpoint to Go worker** — read from DuckDB and serve JSON
3. **Add Caddy route** — proxy `/aggregates*` to `go-worker:8080`

## Architecture

```
Browser → Caddy (:30080)
           ├── /aggregates* → go-worker:8080
           ├── /events*     → api:8000
           ├── /config/*    → api:8000
           ├── /health*     → api:8000
           ├── /metrics*    → api:8000
           └── /*           → static files (index.html, app.js, app.css)
```

No new services or containers. The Go worker already has an HTTP server; it just needs a query endpoint.

## Step-by-step

### Step 1 — Fix the producer/consumer mismatch

In `services/go_worker/k8s/deployment.yaml`, change:

```yaml
- name: REDPANDA_BROKERS
  value: "redpanda:9093"
- name: REDPANDA_TOPIC
  value: "events"
```

Rebuild and redeploy: `make -C services/go_worker build import deploy`

### Step 2 — Add `/aggregates` endpoint to Go worker

In `services/go_worker/main.go`, add to the existing health mux:

```
GET /aggregates              → returns all rows from the aggregates table
GET /aggregates?site_id=X    → filters by site_id
```

Response shape:

```json
{
  "aggregates": [
    {
      "site_id": "site-001",
      "page_url": "https://example.com/page1",
      "event_count": 142,
      "p75_lcp_ms": 287.5,
      "last_seen": "2025-01-15T10:32:00Z"
    }
  ]
}
```

The Go worker's `initDB` already creates the `aggregates` table with columns `(site_id, page_url, event_count, p75_lcp_ms, last_seen)`. Query it with:

```sql
SELECT site_id, page_url, event_count, p75_lcp_ms, last_seen
FROM aggregates
WHERE ($1 = '' OR site_id = $1)
ORDER BY event_count DESC
```

### Step 3 — Add Caddy proxy route

In `services/caddy/Caddyfile`, add before the `file_server` block:

```
handle /aggregates* {
    reverse_proxy go-worker:8080
}
```

The Go worker's k8s Service already exposes port 8080. Rebuild and redeploy Caddy: `make -C services/caddy build import deploy`

### Step 4 — Build the dashboard

Replace `services/caddy/static/index.html` with a working dashboard. Keep it minimal — this is the substrate, not the deliverable.

**Files to create/update:**

| File | Purpose |
|---|---|
| `index.html` | Page layout, site selector dropdown, chart containers |
| `app.js` | Fetch logic, chart rendering, auto-refresh |
| `app.css` | Minimal layout styles (no framework needed) |

**Dependencies (loaded via CDN):**

- Chart.js 4 — for bar and line charts
- No build step, no npm, no bundler

**Dashboard layout:**

```
┌─────────────────────────────────────┐
│  Performance Dashboard              │
│  Site: [ site-001 ▾ ]              │
├─────────────────────────────────────┤
│  Top Pages by Event Volume          │
│  ┌─────────────────────────────────┐│
│  │  Bar chart (Chart.js)           ││
│  └─────────────────────────────────┘│
├─────────────────────────────────────┤
│  p75 LCP Trend                      │
│  ┌─────────────────────────────────┐│
│  │  Line chart (Chart.js)          ││
│  └─────────────────────────────────┘│
├─────────────────────────────────────┤
│  Active Experiments                 │
│  • Exp-1: Hero Banner (control)    │
│  • Exp-2: Hero Banner (treatment)  │
│  • Exp-3: CTA Color (control)      │
│  • Exp-4: CTA Color (treatment)    │
└─────────────────────────────────────┘
```

**Data flow:**

1. On page load, fetch `/config/{site_id}` to populate the experiments section and site selector
2. Fetch `/aggregates?site_id={site_id}` to get aggregate data
3. Render bar chart (event volume per page) and line chart (p75 LCP per page)
4. Auto-refresh every 10 seconds
5. Site selector defaults to `site-001`; changing it reloads all widgets

**Note:** The p75 LCP "trend" is limited by the current schema — `aggregates` stores one p75 value per `(site_id, page_url)`, not a time series. The line chart will show one point per page. A true trend requires adding a timestamp column or a separate time-series table. For the assignment, showing per-page p75 as a bar/line chart is sufficient.

### Step 5 — Verify end-to-end

```bash
# Deploy the fixed stack
make -C services/go_worker build import deploy
make -C services/caddy build import deploy

# Send a test event
curl -X POST http://localhost:30080/events \
  -H "Content-Type: application/json" \
  -d '{"site_id":"site-001","page_url":"https://example.com/","lcp_ms":250.0,"timestamp":"2025-01-01T00:00:00Z","session_id":"abc123"}'

# Check the Go worker consumed it
curl http://localhost:30080/aggregates?site_id=site-001

# Open http://localhost:30080 in a browser
```

## What this does not build (intentionally)

- **No time-series data** — the aggregates table stores one row per `(site_id, page_url)`. A real trend needs either event-level history or a rolling-window table. Adding that is a follow-up.
- **No authentication** — the assignment says auth is out of scope.
- **No build pipeline** — plain HTML/JS/CSS files served by Caddy's file_server. No npm, no bundler, no minification.
- **No server-side rendering** — pure client-side fetch + Chart.js. HTMX is not needed here since we're rendering charts, not HTML fragments.