# Producer / Consumer Topic and Schema Mismatch

## Summary

The Python API (producer) and Go worker (consumer) cannot exchange events end-to-end because of two configuration mismatches: the Kafka **topic name** and the **bootstrap server address** differ between the two services. The JSON message schema, however, is aligned.

## Mismatch 1 — Topic name

| Service | Env var | Value | Source |
|---|---|---|---|
| API (producer) | `KAFKA_TOPIC` | `events` | `services/api/k8s/deployment.yaml:31` |
| Go worker (consumer) | `REDPANDA_TOPIC` | `page-events` | `services/go_worker/k8s/deployment.yaml:26` |

The API publishes to a topic called **`events`**; the Go worker subscribes to a topic called **`page-events`**. No messages will ever flow from producer to consumer until one of these values is changed to match the other. The API also auto-creates its topic at startup via `ensure_topic()` in `services/api/kafka_producer.py`, so even if the worker's topic existed, the API would still write to the wrong one.

**Fix**: Align both to the same topic name. The simplest change is to set `REDPANDA_TOPIC=events` in the Go worker's deployment, since the API already creates the `events` topic.

## Mismatch 2 — Bootstrap server address and port

| Service | Env var | Value | Meaning |
|---|---|---|---|
| API (producer) | `KAFKA_BOOTSTRAP_SERVERS` | `redpanda:9093` | ClusterIP Service `redpanda`, port 9093 (Kafka API, internal TLS-off) |
| Go worker (consumer) | `REDPANDA_BROKERS` | `redpanda-0.redpanda.default.svc.cluster.local:9092` | Direct pod DNS, port 9092 (Kafka API, PLAINTEXT) |

Both addresses are reachable when Redpanda is healthy, but they use different service-discovery patterns and different ports:

- **Port 9093** is configured in the Redpanda Helm chart as the internal-listener Kafka API port (TLS-off). It is exposed on the `redpanda` headless ClusterIP Service.
- **Port 9092** is the default Redpanda PLAINTEXT Kafka listener. It is reachable directly on the pod but is **not** exposed on the `redpanda` ClusterIP Service's port list.

The `redpanda` Service (`services/redpanda_broker/k8s/redpanda-helm.yaml`) only publishes port 9093, not 9092. The Go worker's address works because DNS resolves to the pod IP directly via the headless Service, but it is fragile — it depends on the StatefulSet pod name and would break under replication or pod rescheduling.

**Fix**: Change the Go worker to use `redpanda:9093` (or expose port 9092 on the Service if PLAINTEXT is required by the client library). Using the ClusterIP Service is the more standard and resilient pattern.

## Schema alignment (compatible)

The JSON message schemas are aligned across both services:

**API — `EventPayload`** (`services/api/models.py`):

| Field | Python type | JSON key |
|---|---|---|
| `site_id` | `str` | `site_id` |
| `page_url` | `str` | `page_url` |
| `lcp_ms` | `float` | `lcp_ms` |
| `timestamp` | `str` | `timestamp` |
| `session_id` | `str` | `session_id` |

**Go worker — `Event` struct** (`services/go_worker/main.go`):

| Field | Go type | JSON tag |
|---|---|---|
| `SiteID` | `string` | `site_id` |
| `PageURL` | `string` | `page_url` |
| `LCPMs` | `float64` | `lcp_ms` |
| `Timestamp` | `string` | `timestamp` |
| `SessionID` | `string` | `session_id` |

Field names and wire types match. If the topic and bootstrap-address mismatches are fixed, the two services can exchange events without any schema changes.

## Proposed minimal fix

In `services/go_worker/k8s/deployment.yaml`, change:

```yaml
- name: REDPANDA_BROKERS
  value: "redpanda:9093"
- name: REDPANDA_TOPIC
  value: "events"
```

This aligns both the topic name and the bootstrap address with the API's configuration and the Redpanda Service's published port.