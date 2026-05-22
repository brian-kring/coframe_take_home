# AGENTS.md — coframe-take-home

## What this is

A take-home platform-engineer assignment: a minimal web-performance monitoring stack running entirely on a local k3d cluster. Three app services (Python API, Go worker, static frontend) plus two infra services (PostgreSQL, Redpanda). Everything deploys with `make up`.

## Architecture

```
Browser → Caddy (NodePort 30080) → API:8000 or static files
API → PostgreSQL (config lookup)
API → Redpanda (event publishing)
Go worker → Redpanda (event consumption)
Go worker → DuckDB (rolling aggregates)
```

- **Cluster**: k3d, name `platform`, 1 agent, no LB, no Traefik. Host path `~/.local/share/k3d-storage/platform/` is mounted at `/var/storage` for persistent volumes.
- **Namespace**: `default` for everything.
- **Local images** (must be built + imported into k3d before deploy):
  - `coframe-api:latest` (api)
  - `go-worker:latest` (go_worker)
  - `caddy-frontend:latest` (caddy)
- **External images** (pulled from registry):
  - `postgres:16-alpine` (postgres)
  - `redpanda` + `redpanda-console` (redpanda_broker, via HelmChart CRD)

## Developer commands

| Command | What it does |
|---|---|
| `make deps` | Install uv, Go 1.24.3, and k3d (idempotent) |
| `make cluster` | Start k3d cluster `platform` (idempotent) |
| `make storage` | Create host dirs and apply PV/PVC manifests |
| `make up` | Full deploy: cluster → storage → postgres → redpanda → api → go_worker → caddy |
| `make down` | Remove all services + PV/PVC resources (reverse order) |
| `make status` | Pod status for every service |
| `make logs` | Tail API logs |
| `make clean` | `down` + delete host storage + delete local images |

Per-service: `make -C services/<name> up` is the usual unit of work. For local-image services this is `build → import → deploy`; for external-image services it is just `deploy`.

### Running a single service

```bash
# Local image (e.g. api)
make -C services/api build import deploy

# External image (e.g. postgres)
make -C services/postgres deploy
```

### Testing

```bash
# Requires full stack up and kubectl connected to k3d
make -C services/api test
```

- Tests are in `services/api/tests/`.
- `conftest.py` auto-manages `kubectl port-forward` for Redpanda (`localhost:19092`) and Postgres (`localhost:15432`).
- Tests hit the API via Caddy NodePort `30080`.
- Do **not** run tests before the stack is healthy; the session-scoped fixtures will hard-fail immediately.

## High-signal gotchas

### 1. Redpanda deploys via HelmChart CRD, not plain Helm
The manifest at `services/redpanda_broker/k8s/redpanda-helm.yaml` is a `helm.cattle.io/v1 HelmChart`. k3s applies it and runs a Job (`helm-install-redpanda`) to do the actual Helm install. If the Job fails it retries with backoff. Check its logs with:

```bash
kubectl logs -n kube-system job/helm-install-redpanda
```

### 2. NodePort collisions block Redpanda install
Redpanda creates a `NodePort` service (`redpanda-external`) using ports `30081`, `30082`, `31092`, `31644`. If another service in the cluster already holds one of those nodePorts, the Helm install Job will loop forever uninstalling and re-installing. Fix: delete the conflicting service.

### 3. Local images must be imported into k3d
All three app services set `imagePullPolicy: Never`. If you see `ImagePullBackOff`, you forgot `k3d image import <image>:latest -c platform` (or ran `make import`).

### 4. Topic name mismatch between API and Go worker
- API publishes to topic **`events`** (`KAFKA_TOPIC=events`).
- Go worker consumes topic **`page-events`** (`REDPANDA_TOPIC=page-events`).
These do not match; the pipeline is broken end-to-end until one is changed.

### 5. Redpanda bootstrap addresses differ
- API connects to `redpanda:9093` (ClusterIP, internal TLS-off port).
- Go worker connects to `redpanda-0.redpanda.default.svc.cluster.local:9092` (direct pod, PLAINTEXT port).
Both work when Redpanda is healthy, but the addresses are not interchangeable.

### 6. Deployment order matters
The root Makefile deploys in this order for a reason:
1. `storage` — PV/PVC resources must exist before services that claim them.
2. `postgres` — API needs it for config lookups.
3. `redpanda_broker` — API needs it to publish events.
4. `api`
5. `go_worker`
6. `caddy` — proxies to API, so API should be ready first.

### 7. Data persists on the host filesystem
- Postgres data, Go worker DuckDB data, and Redpanda data are persisted via host-mounted PersistentVolumes to `~/.local/share/k3d-storage/platform/`.
- Data survives pod restarts and cluster recreation (`make down && make up`).
- `make clean` removes the host storage directory for a full reset.

### 8. Frontend is a placeholder
`services/caddy/static/index.html` is a stub. Caddy proxies `/events`, `/config`, `/health`, and `/metrics` to the API; everything else serves static files. The dashboard is not yet wired to display aggregates from the Go worker.

### 9. Go worker uses DuckDB, not Postgres
The worker persists aggregates to an embedded DuckDB file (`/data/aggregates.db`), not the shared Postgres instance. There is currently no exposed endpoint to query those aggregates.

## Files that matter

| File | Why |
|---|---|
| `Makefile` | Root orchestration; deploy order is the contract |
| `scripts/install-deps.sh` | One-shot dev env setup (uv, Go, k3d) |
| `scripts/start-cluster.sh` | Idempotent k3d cluster creation with volume mounts |
| `k8s/persistent-storage/` | PV/PVC manifests for host-mounted persistent storage |
| `services/*/Makefile` | Per-service build/deploy recipes |
| `services/*/k8s/*.yaml` | K8s manifests; env vars and ports live here |
| `services/api/tests/conftest.py` | Integration test harness with port-forward logic |
| `llm_resources/*.md` | Original service specs and architecture diagram |

## Quick health check

```bash
# Cluster
kubectl cluster-info

# All pods
kubectl get pods -n default

# Redpanda topic list (from inside the pod)
kubectl exec -n default redpanda-0 -c redpanda -- rpk topic list --brokers localhost:9093

# API health via Caddy
curl http://localhost:30080/health
```
