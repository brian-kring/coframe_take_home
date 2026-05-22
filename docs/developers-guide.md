# Developer's Guide

## Overview

This project is a minimal web-performance monitoring stack running on a local k3d Kubernetes cluster. It consists of six services:

| Service | Language | Image Type | Role |
|---|---|---|---|
| `postgres` | - | External (`postgres:16-alpine`) | Config and event metadata storage |
| `redpanda_broker` | - | External (HelmChart CRD) | Kafka-compatible event stream |
| `api` | Python/FastAPI | Local (`coframe-api:latest`) | HTTP API, publishes events to Redpanda |
| `go_worker` | Go | Local (`go-worker:latest`) | Consumes events, computes rolling aggregates in DuckDB |
| `victoriametrics` | - | External (`victoriametrics/victoria-metrics:v1.102.0`) | Prometheus-compatible metrics storage |
| `caddy` | Go/Caddy | Local (`caddy-frontend:latest`) | Reverse proxy + static file server |

**Architecture:**

```
Browser → Caddy (NodePort 30080) → API:8000 or static files
API → PostgreSQL (config lookup)
API → Redpanda (event publishing)
Go worker → Redpanda (event consumption)
Go worker → DuckDB (rolling aggregates)
All services → VictoriaMetrics (Prometheus metrics)
```

All services run in the `default` namespace. Data persists on the host at `~/.local/share/k3d-storage/platform/`.

---

## Cold Start

### Prerequisites

- Docker (running daemon)
- `kubectl` connected to a k3d cluster

### 1. Install dependencies

This installs `uv`, Go 1.24.3, and `k3d`. The script is idempotent — safe to re-run.

```bash
make deps
```

After installation, restart your shell or source your rc file so `uv` and `go` are on `PATH`.

### 2. Start the cluster

```bash
make cluster
```

This creates (or starts) the k3d cluster named `platform` with:
- 1 agent node, no load balancer, no Traefik
- Host directory `~/.local/share/k3d-storage/platform/` mounted at `/var/storage` for persistent volumes
- NodePort `30080` mapped to the server node for Caddy

### 3. Create persistent storage

```bash
make storage
```

This creates host directories and applies PV/PVC manifests. Must run before deploying services that claim volumes (postgres, go_worker, victoriametrics, redpanda).

### 4. Deploy all services

```bash
make up
```

This runs the full deployment in order: `cluster` → `storage` → `postgres` → `redpanda_broker` → `api` → `go_worker` → `victoriametrics` → `caddy`. The deployment order matters because:

1. **Storage** must exist before services claim PVCs
2. **Postgres** must be running before the API starts (config lookups)
3. **Redpanda** must be running before the API publishes events
4. **API** should be ready before the Go worker and Caddy connect to it

Each step waits for rollout to complete before moving on.

### 5. Verify everything is running

```bash
make status
```

Or check all pods at once:

```bash
kubectl get pods
```

You should see all pods in `Running` state with ready containers. Then test the API:

```bash
curl http://localhost:30080/health
```

A successful response confirms the full stack is operational.

### Troubleshooting

- **`ImagePullBackOff` on api, go-worker, or caddy**: Local images were not imported. Run `k3d image import <image>:latest -c platform` or `make -C services/<name> import`.
- **Redpanda pod not appearing**: Redpanda deploys via a HelmChart CRD, which triggers a Job (`helm-install-redpanda`). Check with: `kubectl logs -n kube-system job/helm-install-redpanda`.
- **NodePort collisions**: Redpanda claims NodePorts 30081, 30082, 31092, 31644. If another service holds one of these, the Helm install loops. Delete the conflicting service.
- **Redpanda not ready yet**: The Redpanda StatefulSet can take up to 180 seconds. The Makefile waits for it, but if you deployed manually, give it time.

---

## Running Tests

Integration tests live in `services/api/tests/` and require the full stack to be running.

### Run all API integration tests

```bash
make -C services/api test
```

### How the test harness works

The test suite (`conftest.py`) automatically:

1. Verifies `kubectl` is connected to the cluster
2. Sets up `kubectl port-forward` tunnels for:
   - API → `localhost:18000`
   - Postgres → `localhost:15432`
   - Go worker → `localhost:18080`
   - Go worker metrics → `localhost:12112`
   - Caddy → `localhost:13080`
3. Waits for each service to respond on its health endpoint before running tests
4. Tears down port-forwards after the session

### Important

- **Do not run tests before the stack is healthy.** The session-scoped fixtures hard-fail immediately if services are unreachable.
- Tests also hit the Caddy NodePort at `localhost:30080` for full-stack proxy tests.
- Port-forwards are managed per-session — if you interrupt tests mid-run, stale `kubectl port-forward` processes may linger. Kill them with `pkill -f "kubectl port-forward"`.

### Run Go worker unit tests (no cluster required)

```bash
make -C services/go_worker test
```

### Run Go worker integration tests (cluster required)

```bash
make -C services/go_worker integration-test
```

---

## Adding a New Service

This section walks through adding a new service to the platform. We'll use a hypothetical `notifier` service (Python) as the running example.

### Step 1: Create the service directory

```
services/notifier/
├── k8s/
│   ├── deployment.yaml
│   └── service.yaml
├── Containerfile
├── Makefile
├── requirements.txt
└── app/
    └── main.py
```

### Step 2: Write a Containerfile

Use multi-stage builds to keep images small. Example:

```dockerfile
FROM python:3.12-slim AS build
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

FROM python:3.12-slim
WORKDIR /app
COPY --from=build /usr/local/lib/python3.12/site-packages /usr/local/lib/python3.12/site-packages
COPY . .
CMD ["python", "-m", "app.main"]
```

### Step 3: Write Kubernetes manifests

**`k8s/deployment.yaml`** — follow the existing conventions:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: notifier
  namespace: default
  labels:
    app: notifier
spec:
  replicas: 1
  selector:
    matchLabels:
      app: notifier
  template:
    metadata:
      labels:
        app: notifier
    spec:
      containers:
        - name: notifier
          image: notifier:latest
          imagePullPolicy: Never          # Required for local images
          ports:
            - containerPort: 8000
              name: http
          env:
            - name: REDPANDA_BROKERS
              value: "redpanda:9093"
            - name: REDPANDA_TOPIC
              value: "events"
            - name: REDPANDA_CONSUMER_GROUP
              value: "notifier"
          resources:
            requests:
              memory: "64Mi"
              cpu: "50m"
            limits:
              memory: "256Mi"
              cpu: "500m"
          readinessProbe:
            httpGet:
              path: /health
              port: 8000
            initialDelaySeconds: 5
            periodSeconds: 5
          livenessProbe:
            httpGet:
              path: /health
              port: 8000
            initialDelaySeconds: 10
            periodSeconds: 10
```

Key conventions:
- Use `imagePullPolicy: Never` for local images
- Include `readinessProbe` and `livenessProbe`
- Set resource requests and limits
- Use the `default` namespace
- Reference other services by their Kubernetes service name (e.g., `redpanda:9093`, `postgres:5432`)

**`k8s/service.yaml`** — only if the service needs to be reachable by other pods:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: notifier
  namespace: default
spec:
  selector:
    app: notifier
  ports:
    - port: 8000
      targetPort: 8000
      name: http
```

### Step 4: Write a Makefile

Copy the pattern from an existing local-image service like `services/api/Makefile`:

```makefile
SERVICE     := notifier
IMAGE       := notifier
TAG         := latest
CLUSTER     := platform
NAMESPACE   := default
K8S_DIR     := ./k8s
CONTAINERFILE := Containerfile

.PHONY: all build import deploy up down status logs clean

all: build import deploy

build:
	@echo "==> Building $(IMAGE):$(TAG) ..."
	docker build -f $(CONTAINERFILE) -t $(IMAGE):$(TAG) .

import:
	@echo "==> Importing $(IMAGE):$(TAG) into k3d cluster '$(CLUSTER)' ..."
	k3d image import $(IMAGE):$(TAG) -c $(CLUSTER)

deploy:
	@echo "==> Deploying $(SERVICE) ..."
	kubectl apply -n $(NAMESPACE) -f $(K8S_DIR)/
	@echo "==> Waiting for rollout ..."
	kubectl rollout status -n $(NAMESPACE) deployment/$(SERVICE) --timeout=60s

up: all

down:
	@echo "==> Removing $(SERVICE) ..."
	kubectl delete -n $(NAMESPACE) -f $(K8S_DIR)/ --ignore-not-found=true

status:
	kubectl get pods -n $(NAMESPACE) -l app=$(SERVICE)

logs:
	kubectl logs -n $(NAMESPACE) -l app=$(SERVICE) --tail=100 -f

clean: down
	@echo "==> Removing local image $(IMAGE):$(TAG) ..."
	docker rmi $(IMAGE):$(TAG) 2>/dev/null || true
```

For external-image services (no local build needed), use the simpler pattern from `services/postgres/Makefile` (just `deploy`, no `build`/`import`).

### Step 5: Add persistent storage (if needed)

If your service needs persistent data:

1. **Add a PV** in `k8s/persistent-storage/persistent-volumes.yaml`:

```yaml
apiVersion: v1
kind: PersistentVolume
metadata:
  name: notifier-data-pv
spec:
  storageClassName: manual
  capacity:
    storage: 1Gi
  accessModes:
    - ReadWriteOnce
  persistentVolumeReclaimPolicy: Retain
  hostPath:
    path: /var/storage/notifier
```

2. **Add a PVC** in `k8s/persistent-storage/persistent-volume-claims.yaml`:

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: notifier-data-pvc
  namespace: default
spec:
  storageClassName: manual
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
```

3. **Add the host directory** to the `storage` target in the root `Makefile`:

```makefile
STORAGE_DIR := $(HOME)/.local/share/k3d-storage/platform

storage:
	@mkdir -p $(STORAGE_DIR)/{postgres,worker,redpanda,victoriametrics,notifier}
	kubectl apply -f k8s/persistent-storage/
```

4. **Mount the volume** in your deployment manifest:

```yaml
spec:
  containers:
    - name: notifier
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: notifier-data-pvc
```

### Step 6: Register the service in the root Makefile

Add your service to the `up` and `down` targets in the correct position in the dependency chain. Services that depend on other services must come after them:

```makefile
up: cluster storage
	@$(MAKE) -s -C services/postgres up
	@$(MAKE) -s -C services/redpanda_broker up
	@$(MAKE) -s -C services/api up
	@$(MAKE) -s -C services/go_worker up
	@$(MAKE) -s -C services/victoriametrics up
	@$(MAKE) -s -C services/notifier up
	@$(MAKE) -s -C services/caddy up

down:
	@$(MAKE) -s -C services/caddy down
	@$(MAKE) -s -C services/notifier down
	@$(MAKE) -s -C services/victoriametrics down
	@$(MAKE) -s -C services/go_worker down
	@$(MAKE) -s -C services/api down
	@$(MAKE) -s -C services/redpanda_broker down
	@$(MAKE) -s -C services/postgres down
	kubectl delete -f k8s/persistent-storage/ --ignore-not-found=true
```

Note: `down` is in reverse order of `up`.

Also add it to `status` and `clean`:

```makefile
status:
	...
	@echo "=== Notifier ==="
	@$(MAKE) -s -C services/notifier status
	...

clean: down
	@rm -rf $(STORAGE_DIR)
	@$(MAKE) -s -C services/api clean
	@$(MAKE) -s -C services/go_worker clean
	@$(MAKE) -s -C services/caddy clean
	@$(MAKE) -s -C services/notifier clean
```

### Step 7: Deploy and verify

```bash
# Build, import, and deploy in one command
make -C services/notifier up

# Or step by step
make -C services/notifier build import deploy

# Check status
make -C services/notifier status

# View logs
make -C services/notifier logs
```

To redeploy after a code change:

```bash
make -C services/notifier build import deploy
```

### Step 8: Update Caddy (if the service needs HTTP access from the browser)

Edit `services/caddy/Caddyfile` (or equivalent config) to add a reverse proxy route to the new service, then rebuild and redeploy Caddy:

```bash
make -C services/caddy build import deploy
```

---

## Common Operations

| Command | Description |
|---|---|
| `make up` | Full cold start (cluster, storage, all services) |
| `make down` | Tear down all services and PVCs (data survives on host) |
| `make clean` | `down` + remove host storage + remove local images |
| `make status` | Show pod status for every service |
| `make logs` | Tail API logs |
| `make -C services/<name> status` | Check a single service |
| `make -C services/<name> logs` | Tail a single service's logs |
| `make -C services/<name> up` | Build, import, deploy a local-image service |
| `make -C services/<name> down` | Remove a single service |
| `kubectl get pods` | List all pods |
| `kubectl describe pod <name>` | Debug a pod that won't start |
| `curl http://localhost:30080/health` | Health check via Caddy |

---

## Key Concepts

### Local vs External Images

Services with local images (`api`, `go_worker`, `caddy`) must be built with Docker and imported into k3d before deploying. All three set `imagePullPolicy: Never`, meaning Kubernetes will never try to pull from a registry. If you see `ImagePullBackOff`, you forgot `k3d image import`.

External images (`postgres`, `redpanda`, `victoriametrics`) are pulled from their respective registries. They use `imagePullPolicy: IfNotPresent`.

### Data Persistence

PV data lives at `~/.local/share/k3d-storage/platform/` on the host, mounted at `/var/storage` in the cluster. This means:

- Data survives `make down && make up`
- Data survives pod restarts
- `make clean` is required to fully reset state (drops the host storage directory)

### Aggregates Window

The Go worker computes aggregates (event count, p75 LCP, last-seen) over a **5-minute rolling window**. Events older than 5 minutes are excluded. The `window_start` field in the `/aggregates` response indicates the window start.

### Redpanda Deployment

Redpanda is deployed via a `helm.cattle.io/v1 HelmChart` CRD, not plain Helm. k3s applies the manifest and runs a Job (`helm-install-redpanda`). If the Job fails, it retries with backoff. Check its logs:

```bash
kubectl logs -n kube-system job/helm-install-redpanda
```