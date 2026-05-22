# Frontend (HTMX) — Specification

## Overview

A customer-facing dashboard that displays web performance data computed by the platform. This is one of three services powering the web performance monitoring product.

## Type

- **Static dashboard** served as a web page.
- Keep it minimal — if you find yourself spending four hours on CSS, stop.

## What It Shows

The dashboard must surface the following information, sourced from the platform's API:

| View / Widget                | Description                                           |
|------------------------------|-------------------------------------------------------|
| **Top pages by event volume** | Per site, list pages ranked by number of events       |
| **p75 LCP trend**            | Chart or list showing how p75 LCP evolves over time   |
| **Active experiments**       | A/B experiments currently running per site            |

## Technology

- **Plain HTML + JS** is explicitly called out as sufficient in the assignment.
- The spec file name suggests **HTMX** as a pragmatic enhancement — lightweight, server-driven HTML rendering is acceptable and encouraged if it reduces complexity.
- Do **not** build a full SPA framework (React, Vue, etc.) unless you are already extremely fast with it. The apps are the substrate, not the deliverable.

## Data Source

- The dashboard calls the **Python API** (or whichever service exposes the aggregate data) to fetch the information it displays.
- It does **not** have its own data store or background processing.

## Constraints

- Must run on a laptop (no cloud-only dependencies).
- Must be kept **small** and **minimal** — the service is the substrate for the platform, not the deliverable.
- The whole system (all three services) must be deployable with a single command (e.g. `make up`).
- Must be served behind the platform's routing layer (e.g. reverse proxy, ingress) alongside the other services.

## Non-goals (scope boundaries)

- No authentication/authorization (unless trivially simple).
- No backend logic — this is a static/UI-only service.
- No event ingestion — the Python API handles that.
- No aggregate computation — the Go worker handles that.
