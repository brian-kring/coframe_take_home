# Python API Service — Specification

## Overview

A FastAPI HTTP service that ingests page performance events from an embedded JS SDK and serves SDK configuration back to it. This is one of three services powering the web performance monitoring product.

## Framework

- **Python** with **FastAPI**

> FastAPI was chosen in the assignment description; the service must be built with it.

## State / Persistence

- **Backing datastore**: **PostgreSQL** for all persisted state.
- **Config store**: SDK site configurations (active experiments, sampling rates) are stored in PostgreSQL.
- **Config seeding**: The PostgreSQL database is seeded with default configs on startup (or via a migration script).
- The service does **not** own the events store; it pushes events onto a queue for the Go worker to consume.

## Endpoints

### `POST /events`

Receives a page performance event from the SDK.

**JSON body shape:**

| Field       | Type   | Description                              |
|-------------|--------|------------------------------------------|
| `site_id`   | string | Identifies the customer site             |
| `page_url`  | string | The URL of the page the event occurred on |
| `lcp_ms`    | number | Largest Contentful Paint in milliseconds  |
| `timestamp` | string | ISO 8601 timestamp of the event          |
| `session_id`| string | Identifies the user session              |

**Behavior upon receipt:**

1. Validate the event payload.
2. Push the event onto a **queue** for the Go worker to consume asynchronously.
3. Return a success response (e.g. `202 Accepted` or `200 OK`).

> The queue technology is an architectural choice (see design doc). Options include in-memory channels, Redis streams, NATS, RabbitMQ, etc.

### `GET /config/{site_id}`

Returns SDK configuration for a given site.

**Response shape (example):**

```json
{
  "site_id": "...",
  "active_experiments": [
    { "id": "...", "name": "...", "variant": "control|treatment" }
  ],
  "sampling_rate": 0.1
}
```

**Behavior:**

1. Look up configuration by `site_id` from the PostgreSQL database.
2. Return the config as JSON.
3. If `site_id` is unknown, return an appropriate error (e.g. `404 Not Found`).

## Queue

- `POST /events` **pushes onto a queue**; this is the boundary between the Python API and the Go worker.
- The choice of queue technology must support the service running on a single laptop and being straightforward to operate at a 5-person company.
- The decision and trade-offs must be explained in `docs/design.md`.

## Constraints

- Must run on a laptop (no cloud-only dependencies).
- Must be kept **small** and **minimal** — the service is the substrate for the platform, not the deliverable.
- The whole system (all three services) must be deployable with a single command (e.g. `make up`).
- Must support observability (logs, metrics, health checks) as part of the platform.

## Non-goals (scope boundaries)

- No authentication/authorization (unless trivially simple).
- No long-term event storage — events are pushed to the queue and consumed by the Go worker.
- No dashboard UI — that is the frontend service's responsibility.
- No aggregate computation — that is the Go worker's responsibility.
