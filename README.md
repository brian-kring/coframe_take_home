# Coframe — Web Performance Monitoring Platform

A minimal web-performance monitoring stack running on a local k3d Kubernetes cluster. Three app services (Python API, Go worker, static frontend) plus infrastructure services (PostgreSQL, Redpanda, VictoriaMetrics). Everything deploys with a single command.

## Architecture

```
Browser → Caddy (NodePort 30080)
             ├── /*              → static dashboard
             ├── /events*        → API:8000
             ├── /config/*       → API:8000
             ├── /health*        → API:8000
             ├── /metrics*        → API:8000
             └── /aggregates*    → Go Worker:8080

API → PostgreSQL (site config)
API → Redpanda (event publishing)
Go Worker → Redpanda (event consumption)
Go Worker → DuckDB (rolling aggregates)
VictoriaMetrics ← scrapes Prometheus metrics from API, Go Worker, Caddy
```

### Services

| Service | Language | Image | Purpose |
|---|---|---|---|
| **API** | Python (FastAPI) | `coframe-api:latest` | Ingests events, serves config |
| **Go Worker** | Go | `go-worker:latest` | Consumes events, computes aggregates |
| **Caddy** | Static HTML + Caddy | `caddy-frontend:latest` | Reverse proxy + dashboard |
| **PostgreSQL** | — | `postgres:16-alpine` | Site configuration store |
| **Redpanda** | — | Helm chart | Message broker (Kafka-compatible) |
| **VictoriaMetrics** | — | `victoriametrics/vmagent` | Metrics collection and scraping |

## Prerequisites

- Docker (with BuildKit)
- k3d (`make deps` will install it)
- kubectl
- Go 1.24+ (`make deps` will install it)
- Python 3.12+ with uv or pip

## Quick Start

```bash
# One command to rule them all
make up
```

This creates the k3d cluster, provisions persistent storage, and deploys all services in the correct order.

### Individual commands

```bash
make deps          # Install uv, Go, and k3d (idempotent)
make cluster       # Start the k3d cluster (idempotent)
make storage       # Create host dirs and apply PV/PVC manifests
make up            # Full deploy (cluster → storage → all services)
make down          # Tear down all services (reverse order)
make status        # Show pod status for every service
make logs          # Tail API logs
make clean         # down + delete host storage + delete local images
```

### Deploying a single service

```bash
# Local image (build → import → deploy)
make -C services/api build import deploy
make -C services/go_worker build import deploy
make -C services/caddy build import deploy

# External image (just deploy)
make -C services/postgres deploy
make -C services/redpanda_broker deploy
make -C services/victoriametrics deploy
```

## API Endpoints

All endpoints are accessible through Caddy at `http://localhost:30080`.

| Endpoint | Method | Description |
|---|---|---|
| `/events` | POST | Ingest a page performance event |
| `/config/{site_id}` | GET | Get SDK config for a site |
| `/health` | GET | Health check |
| `/metrics` | GET | Prometheus metrics (API) |
| `/aggregates` | GET | Rolling aggregates from Go Worker |
| `/aggregates?site_id=X` | GET | Filter aggregates by site |

### Event payload

```json
{
  "site_id": "site-001",
  "page_url": "https://example.com/page",
  "lcp_ms": 250.0,
  "timestamp": "2025-06-15T12:00:00Z",
  "session_id": "abc123"
}
```

### Aggregate response

```json
{
  "aggregates": [
    {
      "site_id": "site-001",
      "page_url": "https://example.com/page",
      "event_count": 142,
      "p75_lcp_ms": 287.5,
      "last_seen": "2025-06-15T12:32:00Z"
    }
  ]
}
```

## Testing

Integration tests require the full stack running and kubectl connected to the k3d cluster.

```bash
make -C services/api test
```

The test harness (`services/api/tests/conftest.py`) automatically sets up port-forwards for Redpanda (19092), PostgreSQL (15432), the API (18000), and the Go Worker (18080). Tests hit the API directly and verify end-to-end behavior including event publishing, aggregation, and config lookups.

## Observability

### Prometheus Metrics

| Service | Port | Path |
|---|---|---|
| API | :8000 | `/metrics` (via Caddy at :30080) |
| Go Worker | :2112 | `/metrics` (pod-only) |
| Caddy | :80 | Built-in admin metrics |

**API metrics** (via `prometheus-fastapi-instrumentator`):
- `http_requests_total` — request counter by handler, method, status
- `http_request_duration_seconds` — request latency histogram

**Go Worker metrics** (custom):
- `worker_events_consumed_total` — events successfully processed
- `worker_events_errors_total` — event processing errors
- `worker_aggregation_duration_seconds` — time spent computing aggregates

VictoriaMetrics scrapes all targets and provides a query UI at its service port.

### Health Checks

| Service | Port | Path |
|---|---|---|
| API | :8000 | `/health` (returns `{"status": "ok"}`) |
| Go Worker | :8080 | `/healthz` (returns `ok` or `503` if DuckDB is down) |

## Adding a Fourth Service

1. Create `services/<name>/` with a `Makefile` following the existing pattern (see `services/postgres/Makefile` for external images, `services/api/Makefile` for local builds)
2. Create `services/<name>/k8s/*.yaml` with Deployment + Service manifests
3. Add the service to the root `Makefile` in the correct position in `up` and `down`
4. If it needs Caddy routing, add a `handle` block to `services/caddy/Caddyfile`
5. Run `make up`

Total time: under 15 minutes.

## Project Structure

```
.
├── Makefile                    # Root orchestration
├── scripts/
│   ├── install-deps.sh         # One-shot dev environment setup
│   └── start-cluster.sh        # Idempotent k3d cluster creation
├── k8s/
│   └── persistent-storage/     # PV/PVC manifests for host-mounted volumes
├── services/
│   ├── api/                    # Python FastAPI service
│   │   ├── Containerfile
│   │   ├── main.py, config.py, models.py, database.py, kafka_producer.py
│   │   ├── requirements.txt
│   │   ├── tests/              # Integration tests
│   │   └── k8s/
│   ├── go_worker/              # Go background worker
│   │   ├── Containerfile
│   │   ├── main.go, go.mod, go.sum
│   │   └── k8s/
│   ├── caddy/                  # Static frontend + reverse proxy
│   │   ├── Containerfile, Caddyfile
│   │   ├── static/index.html
│   │   └── k8s/
│   ├── postgres/               # PostgreSQL with seed data
│   │   └── k8s/
│   ├── redpanda_broker/        # Redpanda (HelmChart CRD deployment)
│   │   └── k8s/redpanda-helm.yaml
│   └── victoriametrics/        # Metrics scraper
│       └── k8s/
├── docs/                       # Design doc, user guide, runbook
└── llm_resources/              # Service specs and architecture diagram
```

## Gotchas

- **Local images must be imported into k3d.** All three app services use `imagePullPolicy: Never`. If you see `ImagePullBackOff`, run `make -C services/<name> import`.
- **Redpanda deploys via HelmChart CRD**, not plain Helm. If the install job fails, check its logs: `kubectl logs -n kube-system job/helm-install-redpanda`
- **NodePort collisions block Redpanda install.** Redpanda creates a `NodePort` service using ports 30081, 30082, 31092, 31644. If another service holds one of those ports, the Helm install loops forever.
- **Data persists on the host filesystem** at `~/.local/share/k3d-storage/platform/`. Use `make clean` for a full reset.
- **Deployment order matters.** The root Makefile deploys postgres → redpanda → api → go_worker → victoriametrics → caddy. API needs postgres and redpanda; go_worker needs redpanda; caddy proxies to the others.