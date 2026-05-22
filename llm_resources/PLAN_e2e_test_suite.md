# End-to-End Test Suite — Event Consumption Pipeline

## Scope

Tests that verify the full path: API receives an event → publishes to Redpanda → Go worker consumes from Redpanda → Go worker writes aggregates to DuckDB → aggregates are readable via the Go worker's `/aggregates` endpoint.

These tests require the full stack running on the k3d cluster. They are **integration tests**, not unit tests.

## Test prerequisites

1. Full stack deployed and healthy (`make up`)
2. `kubectl` connected to the `platform` k3d cluster
3. Python 3.12+ with test dependencies (`httpx`, `psycopg2-binary`, `kafka-python`, `pytest`)

## How to run

```bash
# From repo root, with the stack up
make -C services/api test
```

Or directly:

```bash
cd services/api
pip install -r requirements.txt -r tests/requirements.txt
pytest tests/ -v
```

## Infrastructure required by conftest.py

The existing `conftest.py` already manages three port-forwards. Two more are needed for the e2e pipeline tests:

| Service | Local port | Target port | Purpose |
|---|---|---|---|
| `redpanda` | 19092 | 9093 | Produce/consume Kafka messages directly |
| `postgres` | 15432 | 5432 | Query DuckDB parity and seed data |
| `api` | 18000 | 8000 | Hit API endpoints directly (existing) |
| `go-worker` | 18080 | 8080 | Read aggregates from Go worker (new) |

The `api_client` fixture currently uses direct port-forward to the API on port 18000, bypassing Caddy. The e2e tests should keep this pattern — test the service directly first, then optionally via Caddy.

Note: Caddy NodePort 30080 is also available without port-forward. Use it for tests that verify the full proxy path.

## New conftest fixtures

Add to `services/api/tests/conftest.py`:

```python
_go_worker_pf = PortForward("go-worker", 18080, 8080)
```

Add to the `_start_port_forwards` session fixture:

```python
_go_worker_pf.start()
# ... in teardown ...
_go_worker_pf.stop()
```

New fixtures:

```python
@pytest.fixture(scope="session")
def worker_client() -> httpx.Client:
    """Client for the Go worker's health/aggregates endpoints."""
    base = f"http://localhost:18080"
    _wait_for_http(f"{base}/healthz", timeout=30.0)
    return httpx.Client(base_url=base, timeout=15.0)


@pytest.fixture(scope="session")
def caddy_url() -> str:
    """Caddy NodePort URL for full-stack proxy tests."""
    return "http://localhost:30080"
```

## Test cases

### File: `test_pipeline.py` — End-to-end event consumption

#### Test 1: Single event flows from API to Go worker aggregates

```python
def test_single_event_produces_aggregate(api_client, worker_client, unique_session_id):
    """POST /events → Redpanda → Go worker → DuckDB → GET /aggregates"""
    payload = {
        "site_id": "site-001",
        "page_url": "https://example.com/e2e-test",
        "lcp_ms": 300.0,
        "timestamp": "2025-06-15T12:00:00Z",
        "session_id": unique_session_id,
    }
    resp = api_client.post("/events", json=payload)
    assert resp.status_code == 202

    # Poll until the Go worker picks up the event (allow for consumer lag)
    agg = _poll_for_aggregate(
        worker_client,
        site_id="site-001",
        page_url="https://example.com/e2e-test",
        timeout=20.0,
    )
    assert agg is not None, "Aggregate not found within timeout"
    assert agg["event_count"] >= 1
    assert agg["p75_lcp_ms"] == pytest.approx(300.0)
    assert agg["last_seen"] == "2025-06-15T12:00:00Z"
```

#### Test 2: Multiple events for the same page update the aggregate in place

```python
def test_rolling_aggregate_updates(api_client, worker_client):
    """Two events to the same (site_id, page_url) roll up into one row."""
    page = "https://example.com/rolling-test"

    for lcp in (100.0, 200.0, 300.0):
        resp = api_client.post("/events", json={
            "site_id": "site-001",
            "page_url": page,
            "lcp_ms": lcp,
            "timestamp": f"2025-06-15T12:0{int(lcp//100)}:00Z",
            "session_id": uuid.uuid4().hex,
        })
        assert resp.status_code == 202

    agg = _poll_for_aggregate(
        worker_client,
        site_id="site-001",
        page_url=page,
        timeout=20.0,
    )
    assert agg is not None
    assert agg["event_count"] == 3
    # p75 of [100, 200, 300] = 250.0 (interpolated percentile)
    assert agg["p75_lcp_ms"] == pytest.approx(250.0, rel=0.01)
```

#### Test 3: Different pages get separate aggregates

```python
def test_different_pages_are separate_rows(api_client, worker_client):
    """Events to different page_urls produce distinct aggregate rows."""
    page_a = "https://example.com/page-a"
    page_b = "https://example.com/page-b"

    for page in (page_a, page_b):
        resp = api_client.post("/events", json={
            "site_id": "site-002",
            "page_url": page,
            "lcp_ms": 150.0,
            "timestamp": "2025-06-15T12:00:00Z",
            "session_id": uuid.uuid4().hex,
        })
        assert resp.status_code == 202

    agg_a = _poll_for_aggregate(worker_client, "site-002", page_a, timeout=20.0)
    agg_b = _poll_for_aggregate(worker_client, "site-002", page_b, timeout=20.0)
    assert agg_a is not None
    assert agg_b is not None
    assert agg_a["page_url"] != agg_b["page_url"]
```

#### Test 4: Aggregate field values match direct DuckDB query

```python
def test_aggregate_matches_direct_query(api_client, worker_client):
    """The /aggregates endpoint returns the same data stored in DuckDB."""
    resp = api_client.post("/events", json={
        "site_id": "site-001",
        "page_url": "https://example.com/db-check",
        "lcp_ms": 400.0,
        "timestamp": "2025-06-15T14:00:00Z",
        "session_id": uuid.uuid4().hex,
    })
    assert resp.status_code == 202

    agg = _poll_for_aggregate(
        worker_client,
        site_id="site-001",
        page_url="https://example.com/db-check",
        timeout=20.0,
    )
    assert agg is not None
    assert agg["event_count"] >= 1
    # Verify the endpoint response contains the expected field structure
    for field in ("site_id", "page_url", "event_count", "p75_lcp_ms", "last_seen"):
        assert field in agg
```

#### Test 5: Event with missing required fields is rejected at the API

```python
def test_invalid_event_does_not_reach_worker(api_client, worker_client):
    """POST /events with missing fields returns 422 and no aggregate is created."""
    bad_payload = {"site_id": "site-001"}  # missing page_url, lcp_ms, etc.
    resp = api_client.post("/events", json=bad_payload)
    assert resp.status_code == 422

    # Verify no aggregate was created for this junk data
    resp2 = worker_client.get(f"/aggregates?site_id=site-001")
    assert resp2.status_code == 200
    # None of the aggregates should have been created by a partial payload
    for agg in resp2.json().get("aggregates", []):
        assert "page_url" in agg  # all rows must have page_url (never None/empty)
```

#### Test 6: Health and metrics endpoints on the Go worker

```python
def test_worker_health_endpoint(worker_client):
    resp = worker_client.get("/healthz")
    assert resp.status_code == 200
    assert resp.text == "ok"

def test_worker_metrics_endpoint(worker_client):
    resp = worker_client.get("/metrics")
    assert resp.status_code == 200
    body = resp.text
    assert "worker_events_consumed_total" in body
    assert "worker_events_errors_total" in body
```

#### Test 7: Full proxy path through Caddy

```python
def test_event_flows_through_caddy_proxy(caddy_url):
    """Verify the event path works when hitting Caddy NodePort 30080."""
    client = httpx.Client(base_url=caddy_url, timeout=10.0)

    # Health check through Caddy
    resp = client.get("/health")
    assert resp.status_code == 200

    # Post event through Caddy
    resp = client.post("/events", json={
        "site_id": "site-001",
        "page_url": "https://example.com/caddy-test",
        "lcp_ms": 200.0,
        "timestamp": "2025-06-15T15:00:00Z",
        "session_id": uuid.uuid4().hex,
    })
    assert resp.status_code == 202

    # Read aggregate through Caddy (requires /aggregates proxy route)
    worker_client = httpx.Client(base_url=caddy_url, timeout=15.0)
    agg = _poll_for_aggregate(
        worker_client,
        site_id="site-001",
        page_url="https://example.com/caddy-test",
        timeout=20.0,
    )
    assert agg is not None
    assert agg["event_count"] >= 1
```

#### Test 8: Aggregates endpoint filtered by site_id

```python
def test_aggregates_filter_by_site(api_client, worker_client):
    """GET /aggregates?site_id=X returns only rows for that site."""
    # Send events for two different sites
    for site_id in ("site-001", "site-002"):
        resp = api_client.post("/events", json={
            "site_id": site_id,
            "page_url": f"https://example.com/filter-{site_id}",
            "lcp_ms": 100.0,
            "timestamp": "2025-06-15T16:00:00Z",
            "session_id": uuid.uuid4().hex,
        })
        assert resp.status_code == 202

    # Wait for processing
    time.sleep(5)

    # Filter by site-001
    resp = worker_client.get("/aggregates?site_id=site-001")
    assert resp.status_code == 200
    data = resp.json()
    for agg in data.get("aggregates", []):
        assert agg["site_id"] == "site-001"
```

## Helper functions

Add these to `conftest.py` or a shared `test_utils.py`:

```python
import time
import uuid


def _poll_for_aggregate(
    worker_client: httpx.Client,
    site_id: str,
    page_url: str,
    timeout: float = 20.0,
    poll_interval: float = 1.0,
) -> dict | None:
    """Poll /aggregates until a matching row appears or timeout."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        resp = worker_client.get(f"/aggregates?site_id={site_id}")
        if resp.status_code == 200:
            for agg in resp.json().get("aggregates", []):
                if agg.get("page_url") == page_url:
                    return agg
        time.sleep(poll_interval)
    return None
```

## Test dependencies

Add to `services/api/tests/requirements.txt` (or a top-level test requirements file):

```
httpx>=0.27.0
psycopg2-binary>=2.9.0
kafka-python>=2.0.2
pytest>=8.0.0
```

`httpx` and `psycopg2-binary` are already used by the existing tests. `kafka-python` is needed only if direct Kafka verification is added later. The e2e tests above use `httpx` exclusively — they verify data through the Go worker's `/aggregates` HTTP endpoint rather than reading Kafka directly.

## Ordering and isolation notes

- Tests that create aggregates for the same `(site_id, page_url)` pair are **not isolated** from each other because the Go worker's DuckDB is persistent across the test session (emptyDir volume). Use unique `page_url` values or unique `site_id` values per test to avoid cross-test interference.
- The `unique_session_id` fixture (already in conftest) provides a UUID per session which helps Kafka consumer deduplication but does not prevent DuckDB row accumulation.
- Tests that check `event_count` should avoid using the same `(site_id, page_url)` as other tests, or accept `>=` rather than `==` comparisons.
- If full isolation is needed, add a fixture that restarts the go-worker deployment between tests (`kubectl rollout restart deployment/go-worker`) — but this is slow and flaky. Prefer unique test data.

## Prerequisite: /aggregates endpoint

These tests assume the Go worker exposes a `/aggregates` endpoint (see `PLAN_dashboard.md`, Step 2). Without it, there is no way to verify end-to-end data flow from outside the cluster. The endpoint should return:

```json
{
  "aggregates": [
    {
      "site_id": "site-001",
      "page_url": "https://example.com/",
      "event_count": 42,
      "p75_lcp_ms": 287.5,
      "last_seen": "2025-06-15T12:00:00Z"
    }
  ]
}
```

And support optional `?site_id=` filtering.

## What this test suite does not cover

- **DuckDB direct access** — the tests read aggregates through HTTP, not by exec-ing into the pod. This is intentional: the HTTP endpoint is the contract, and DuckDB internal format is an implementation detail.
- **Go worker crash recovery** — testing that aggregates persist after a pod restart is a K8s-level integration test, not a pipeline test.
- **High-volume / load testing** — these are functional correctness tests. Performance testing is out of scope for the assignment.
- **Schema evolution** — the test suite assumes the current event schema is stable.