# Scaling Runbook

This runbook covers how to scale each component of the platform. Each section describes current state, scaling strategies (vertical and horizontal), step-by-step procedures, and caveats.

> **PostgreSQL is excluded** from this runbook. Postgres scaling (read replicas, connection pooling, etc.) is a well-documented discipline that warrants its own dedicated runbook.

---

## Table of Contents

1. [API (Python/FastAPI)](#1-api-pythonfastapi)
2. [Go Worker](#2-go-worker)
3. [Caddy (Reverse Proxy & Static Files)](#3-caddy-reverse-proxy--static-files)
4. [Redpanda (Message Broker)](#4-redpanda-message-broker)
5. [VictoriaMetrics (Metrics Storage)](#5-victoriametrics-metrics-storage)

---

## 1. API (Python/FastAPI)

**Current state:** 1 replica, `64Mi/50m` requests, `256Mi/500m` limits.

The API is effectively stateless: it reads config from Postgres and publishes events to Redpanda. Neither operation holds local state that would prevent horizontal scaling.

### Vertical Scaling (bigger pods)

If a single replica is saturating CPU or hitting OOM kills:

```bash
# Edit the deployment in place
kubectl edit deployment api
```

Increase `resources.requests` and `resources.limits` under `spec.template.spec.containers[0].resources`. Reasonable ceilings for a single FastAPI pod:

| Setting | Current | Moderate | Aggressive |
|---------|---------|----------|-------------|
| CPU request | 50m | 200m | 500m |
| CPU limit | 500m | 1000m | 2000m |
| Memory request | 64Mi | 128Mi | 256Mi |
| Memory limit | 256Mi | 512Mi | 1Gi |

Or edit `services/api/k8s/deployment.yaml` and run `make -C services/api deploy`.

### Horizontal Scaling (more replicas)

This is the primary scaling lever for the API. Because it is stateless, you can add replicas freely:

**Manual scaling:**

```bash
kubectl scale deployment api --replicas=3
```

To make it persistent, update `services/api/k8s/deployment.yaml`:

```yaml
spec:
  replicas: 3
```

Then `make -C services/api deploy`.

**Automatic scaling with an HPA:**

Create `services/api/k8s/hpa.yaml`:

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: api-hpa
  namespace: default
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: api
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 70
```

Apply with `kubectl apply -f services/api/k8s/hpa.yaml`.

The existing ClusterIP Service (`api:8000`) already load-balances across all replicas, so no Service changes are needed.

### Caveats

- **Database connections**: Each replica opens connections to Postgres. At high replica counts, add a connection pooler (e.g., PgBouncer) in front of Postgres to avoid exhausting `max_connections`.
- **Redpanda connections**: Each replica is a Redpanda producer. Kafka producers are lightweight, so this scales well to dozens of replicas before needing tuning.
- **Read-after-write consistency**: The API reads `site_configs` from Postgres. Config changes may not be immediately visible across replicas if the app caches results. Ensure the cache TTL is acceptable for your consistency requirements.

---

## 2. Go Worker

**Current state:** 1 replica, `strategy: Recreate`, `64Mi/50m` requests, `256Mi/500m` limits, PVC `worker-data-pvc` mounted at `/data`.

The Go worker consumes events from Redpanda and writes aggregates to an embedded DuckDB file on persistent storage. This is the hardest component to scale horizontally because DuckDB is a single-writer, file-based database.

### Vertical Scaling (bigger pods)

This is the simplest path. Increase CPU and memory to handle higher event throughput on a single worker:

```bash
kubectl edit deployment go-worker
```

| Setting | Current | Moderate | Aggressive |
|---------|---------|----------|-------------|
| CPU request | 50m | 200m | 500m |
| CPU limit | 500m | 1000m | 2000m |
| Memory request | 64Mi | 256Mi | 512Mi |
| Memory limit | 256Mi | 512Mi | 2Gi |

Also increase the PVC size if the DuckDB file grows large. Edit `k8s/persistent-storage/persistent-volumes.yaml` to increase the `worker-data-pv` capacity, and `k8s/persistent-storage/persistent-volume-claims.yaml` for the corresponding PVC, then re-apply.

### Horizontal Scaling Strategy

**You cannot simply add replicas.** DuckDB uses file-level locks and only supports a single writer. Multiple pods writing to the same PVC would corrupt data, and separate PVCs would produce divergent aggregates.

Here are two architectural approaches, in order of increasing scope:

#### Option A: Partition by consumer group (same topic, different work)

Add new worker services that read the same Redpanda topic but with different consumer groups, each computing different aggregates or writing to different sinks. This is the "stream processing" pattern:

1. Create a new deployment (e.g., `go-worker-analytics`) with `REDPANDA_CONSUMER_GROUP=go-worker-analytics`
2. Each worker group gets its own PVC and DuckDB file
3. No data conflicts because consumer groups are independent

This works when each worker is doing logically different work, not when you need more throughput on the same aggregation.

#### Option B: Swap DuckDB for a shared data store

If single-node DuckDB throughput becomes a bottleneck, replace DuckDB with a concurrent-access store:

1. **Postgres for aggregates**: Write aggregate rows to Postgres instead of DuckDB. This lets you run N worker replicas sharing the same database with proper concurrency control.
2. **ClickHouse**: If analytics query volume is high, a dedicated columnar store like ClickHouse supports concurrent writes and fast aggregations.
3. **DuckLake (S3 + Iceberg)**: DuckDB supports an Iceberg/DuckLake backend that writes Parquet to S3. This separates compute from storage, allowing multiple workers to read/write the same data lake.

When migrating away from embedded DuckDB:

1. Change the deployment strategy from `Recreate` to `RollingUpdate` (remove `strategy: Recreate`)
2. Remove the PVC mount from the worker deployment
3. Remove the `DB_PATH` env var and add connection details for the new store
4. Rebuild and redeploy

### Caveats

- **Never scale replicas above 1** with the current DuckDB + PVC architecture. The `Recreate` strategy is there for a reason.
- **Consumer group rebalancing**: If you create multiple consumer groups reading the same topic, each group gets a full copy of the stream. Ensure this is what you want.
- **Aggregate window consistency**: With a single worker, the 5-minute rolling window is always consistent. With multiple workers, you need to coordinate window boundaries or accept slightly different views.

---

## 3. Caddy (Reverse Proxy & Static Files)

**Current state:** 1 replica, `32Mi/50m` requests, `128Mi/250m` limits, NodePort 30080.

Caddy serves static files and reverse-proxies API/worker endpoints. It is completely stateless and straightforward to scale.

### Vertical Scaling

Rarely needed. Caddy is extremely efficient with static files and reverse proxying. If you see high memory usage, check for a misconfigured buffer size or a memory leak in a loaded Caddy plugin.

### Horizontal Scaling (more replicas)

**Manual scaling:**

```bash
kubectl scale deployment caddy --replicas=3
```

Or update `services/caddy/k8s/deployment.yaml` and redeploy.

**With an HPA:**

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: caddy-hpa
  namespace: default
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: caddy
  minReplicas: 2
  maxReplicas: 5
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 60
```

**The NodePort problem:** The current Service uses `type: NodePort` with `nodePort: 30080`. This works fine for a single-node k3d cluster, but in a multi-node production cluster:

- NodePorts route traffic to any node, then kube-proxy forwards to a pod (potentially on another node), adding a hop
- There is no TLS termination at the edge
- NodePort range (30000-32767) is not a standard HTTP port

**Production scaling path:**

Replace the NodePort with a LoadBalancer Service or an Ingress controller:

1. **LoadBalancer Service** (cloud environments):

   ```yaml
   # services/caddy/k8s/service.yaml
   apiVersion: v1
   kind: Service
   metadata:
     name: caddy
   spec:
     type: LoadBalancer
     selector:
       app: caddy
     ports:
       - name: http
         port: 80
         targetPort: 80
   ```

2. **Ingress** (recommended for production): Run Caddy (or nginx) as an Ingress controller, and define routing rules via Ingress resources. This lets you use a single external IP for all HTTP traffic.

3. **Keep NodePort for dev**: The NodePort setup is fine for local development. No need to change it until you move to production infrastructure.

### Caveats

- **WebSocket connections**: If you add WebSocket support (e.g., for live dashboard updates), ensure Caddy is configured with appropriate read/write timeouts and that HPA does not terminate long-lived connections abruptly during scale-down.
- **Static asset caching**: Caddy handles static files. At high scale, consider adding a CDN in front to offload static asset traffic entirely.

---

## 4. Redpanda (Message Broker)

**Current state:** 1-broker StatefulSet deployed via HelmChart CRD, 1 CPU core, 1.5Gi memory, 10Gi PVC, SASL/TLS disabled.

Redpanda is a Kafka-compatible event streaming platform. Scaling it is fundamentally different from stateless services because it holds data and participates in a consensus protocol (Raft).

### Vertical Scaling (bigger broker)

Edit `services/redpanda_broker/k8s/redpanda-helm.yaml` to increase resources:

```yaml
valuesContent: |
  statefulset:
    replicas: 1

  resources:
    cpu:
      cores: 2        # was 1
    memory:
      container:
        max: 4Gi       # was 1.5Gi

  storage:
    persistentVolume:
      enabled: true
      storageClass: manual
      size: 50Gi      # was 10Gi
```

Then `make -C services/redpanda_broker up`.

When increasing storage, you must also update the PV:
1. Edit `k8s/persistent-storage/persistent-volumes.yaml` to increase `redpanda-data-pv` capacity
2. `kubectl apply -f k8s/persistent-storage/`
3. Expand the filesystem on the host path if needed

### Horizontal Scaling (multi-broker cluster)

Adding brokers increases fault tolerance, throughput, and partition capacity. Redpanda requires an odd number of nodes for Raft consensus.

**Step 1: Scale the k3d cluster**

The current k3d cluster has 1 agent node. Add more agents:

```bash
k3d node create agent-1 --cluster platform --role agent
k3d node create agent-2 --cluster platform --role agent
```

Or recreate the cluster with more agents in `scripts/start-cluster.sh`.

**Step 2: Prepare storage for each broker**

Each broker needs its own PV. Add three new PVs and PVCs to the persistent storage manifests, one per broker, each pointing to a separate host path under `/var/storage/redpanda/`.

**Step 3: Update the Helm values**

Edit `services/redpanda_broker/k8s/redpanda-helm.yaml`:

```yaml
valuesContent: |
  statefulset:
    replicas: 3      # was 1

  resources:
    cpu:
      cores: 1
    memory:
      container:
        max: 2Gi

  storage:
    persistentVolume:
      enabled: true
      storageClass: manual
      size: 10Gi
```

**Step 4: Redeploy Redpanda**

```bash
make -C services/redpanda_broker down
make -C services/redpanda_broker up
```

**Step 5: Verify cluster health**

```bash
kubectl exec -n default redpanda-0 -c redpanda -- rpk cluster health
kubectl exec -n default redpanda-0 -c redpanda -- rpk topic list --brokers localhost:9093
```

### Topic configuration for high throughput

The default `events` topic is created with a single partition. For high throughput, increase partitions:

```bash
# This only works for new topics or creates a new topic
kubectl exec -n default redpanda-0 -c redpanda -- \
  rpk topic create events --partitions 12 --replicas 3 --brokers localhost:9093
```

If the topic already exists, you can add partitions but cannot change the replication factor:

```bash
kubectl exec -n default redpanda-0 -c redpanda -- \
  rpk topic alter assignments --partitions 12 events --brokers localhost:9093
```

Partitions determine parallelism: each consumer group member processes partitions in parallel. 12 partitions = up to 12 parallel consumers.

### Caveats

- **HostPath PVs anchor pods to specific nodes.** In a multi-node cluster, each Redpanda pod must be scheduled on the node where its PV data lives. Use `nodeAffinity` or switch to a CSI driver that supports `ReadWriteOnce` across nodes.
- **k3d is for development.** For production Redpanda, use a managed service or run on dedicated nodes with fast NVMe storage.
- **Do not add replicas without adding nodes.** Running 3 Redpanda brokers on 1 node provides no fault tolerance and wastes resources.
- **SASL/TLS is disabled** in the current dev config. Enable both before exposing Redpanda outside the cluster.
- **Topic recreation**: If Redpanda was previously deployed with 1 broker and the `events` topic had `replication-factor: 1`, you must delete and recreate the topic (or increase its replication factor) after scaling to 3 brokers.

---

## 5. VictoriaMetrics (Metrics Storage)

**Current state:** 1 replica (`victoriametrics/victoria-metrics:v1.102.0`), `128Mi/100m` requests, `512Mi/500m` limits, 2Gi PVC, scraping 4 targets.

VictoriaMetrics is running in single-node mode. This is appropriate for monitoring a few services but has scaling limits.

### Vertical Scaling (bigger single node)

The simplest approach. Edit `services/victoriametrics/k8s/deployment.yaml` to increase resources:

| Setting | Current | Moderate | Aggressive |
|---------|---------|----------|-------------|
| CPU request | 100m | 250m | 500m |
| CPU limit | 500m | 1000m | 2000m |
| Memory request | 128Mi | 256Mi | 512Mi |
| Memory limit | 512Mi | 1Gi | 4Gi |

Also increase the PVC size as your metrics retention grows. Update `victoriametrics-data-pv` and `victoriametrics-data-pvc` in the persistent storage manifests, then re-apply.

**Adjust retention and storage:**

Add flags to the VictoriaMetrics container args in the deployment:

```yaml
args:
  - -storageDataPath=/data
  - -promscrape.config=/etc/victoriametrics/scrape.yaml
  - -httpListenAddr=:8428
  - -retentionPeriod=6m    # default is 1 month; adjust as needed
  - -memory.allowedBytes=512MB  # cap in-memory indexing
```

Then `make -C services/victoriametrics deploy`.

### Horizontal Scaling (VictoriaMetrics cluster mode)

When single-node VictoriaMetrics cannot keep up with ingest or query volume, migrate to **VictoriaMetrics cluster**. This separates the write path (vminsert), read path (vmselect), and storage (vmstorage) into individually scalable components.

**This is a significant architectural change.** Steps:

1. **Deploy VictoriaMetrics cluster** using the official Helm chart or by creating manifests for `vmstorage` (StatefulSet), `vminsert` (Deployment), and `vmselect` (Deployment).

2. **Update scrape targets** to point at `vminsert` instead of the single-node instance.

3. **Migrate existing data** using `vmctl`, the VictoriaMetrics migration tool, to move data from single-node to cluster.

4. **Update Grafana/dashboards** (if present) to query `vmselect` instead of the single-node endpoint.

5. **Remove the single-node deployment** after validation.

**Scaling the cluster components:**

| Component | Scales By | Strategy |
|-----------|-----------|----------|
| vminsert | Ingest throughput | Add replicas (stateless) |
| vmselect | Query throughput | Add replicas (stateless, caches in memory) |
| vmstorage | Data volume | Add nodes (stateful, requires restart) |

vmstorage is the bottleneck for both data retention and concurrent queries. A rough guideline:

- Each vmstorage node handles ~5M active time series
- Allocate ~1 CPU and 2-4Gi RAM per vmstorage node
- Use a PVC per vmstorage node

### Caveats

- **The current scrape config** uses Kubernetes service discovery. When adding new services, add a scrape job to `services/victoriametrics/k8s/configmap.yaml` and re-apply.
- **Single-node to cluster migration requires downtime** for data consistency unless you use vmctl with dual-write.
- **PVC expansion** requires the `Recyclable` volume plugin or manual intervention on the host path. With hostPath volumes, you can simply expand the host directory and update the PV capacity.
- **For dev/local**, single-node VictoriaMetrics with a 2Gi volume and 30-day retention is typically sufficient to monitor 10-20 services.

---

## Quick Reference: Scaling Summary

| Component | Vertically Scale | Horizontally Scale | Key Constraint |
|-----------|-----------------|-------------------|----------------|
| **API** | Bump CPU/memory | Add replicas freely | Postgres connection count |
| **Go Worker** | Bump CPU/memory | Cannot scale with current architecture | DuckDB single-writer lock |
| **Caddy** | Rarely needed | Add replicas freely | NodePort in dev; use LoadBalancer/Ingress in prod |
| **Redpanda** | Bump cores/memory/storage | Add brokers (odd number, needs nodes) | Raft consensus; hostPath PVs |
| **VictoriaMetrics** | Bump CPU/memory/storage, adjust retention | Migrate to cluster mode | Single-node cap; data migration required |