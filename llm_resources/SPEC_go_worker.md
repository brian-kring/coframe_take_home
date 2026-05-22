# Go Worker — Specification

## Overview

A background worker that consumes page performance events from a queue and computes rolling aggregates. This is one of three services powering the web performance monitoring product.

## Language

- **Go**

## Purpose

Consume events from the queue and maintain rolling aggregates per `(site_id, page_url)`.

## Queue Consumer

- Reads events from the **queue** that were pushed by the Python API's `POST /events` endpoint.
- The queue technology is an architectural choice (see design doc). Options include in-memory channels, Redis streams, NATS, RabbitMQ, etc.
- Must handle graceful shutdown (drain in-flight work before terminating).

## Aggregates

Compute and maintain the following rolling aggregates **per `(site_id, page_url)` pair**:

| Aggregate          | Description                                       |
|--------------------|---------------------------------------------------|
| **event count**    | Total number of events seen for this pair         |
| **p75 LCP**        | 75th percentile of `lcp_ms` values                |
| **last-seen**      | Timestamp of the most recent event                |

- Aggregates are **rolling** — they update as new events arrive.
- The worker should handle concurrent event processing safely.

## Persistence

Persist the aggregates to a store of your choice. Acceptable options:

- **Postgres**
- **Redis**
- **SQLite**
- Any other store that can run on a laptop

> The choice must be documented in `docs/design.md` with trade-offs explained.

## Constraints

- Must run on a laptop (no cloud-only dependencies).
- Must be kept **small** and **minimal** — the service is the substrate for the platform, not the deliverable.
- The whole system (all three services) must be deployable with a single command (e.g. `make up`).
- Must support observability (logs, metrics, health checks) as part of the platform.
- Must integrate with the platform's service lifecycle (health checks, graceful shutdown).

## Non-goals (scope boundaries)

- No HTTP API — this is a background worker, not an HTTP service. (A health endpoint for platform integration is acceptable.)
- No event ingestion from external sources — events come only from the queue.
- No frontend or dashboard — that is the frontend service's responsibility.
- No SDK configuration management — that is the Python API's responsibility.
