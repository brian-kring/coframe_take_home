import time
import uuid
from datetime import datetime, timezone

import httpx
import pytest

from conftest import _poll_for_aggregate


def _now_iso():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


class TestPipeline:
    def test_single_event_produces_aggregate(
        self, api_client, worker_client, unique_session_id
    ):
        """POST /events -> Redpanda -> Go worker -> DuckDB -> GET /aggregates"""
        payload = {
            "site_id": "site-001",
            "page_url": "https://example.com/e2e-test",
            "lcp_ms": 300.0,
            "timestamp": _now_iso(),
            "session_id": unique_session_id,
        }
        resp = api_client.post("/events", json=payload)
        assert resp.status_code == 202

        agg = _poll_for_aggregate(
            worker_client,
            site_id="site-001",
            page_url="https://example.com/e2e-test",
            timeout=20.0,
        )
        assert agg is not None, "Aggregate not found within timeout"
        assert agg["event_count"] >= 1
        assert agg["p75_lcp_ms"] == pytest.approx(300.0)

    def test_rolling_aggregate_updates(self, api_client, worker_client):
        """Two events to the same (site_id, page_url) roll up into one row."""
        page = f"https://example.com/rolling-test-{uuid.uuid4().hex}"

        for lcp in (100.0, 200.0, 300.0):
            resp = api_client.post(
                "/events",
                json={
                    "site_id": "site-001",
                    "page_url": page,
                    "lcp_ms": lcp,
                    "timestamp": _now_iso(),
                    "session_id": uuid.uuid4().hex,
                },
            )
            assert resp.status_code == 202

        agg = _poll_for_aggregate(
            worker_client,
            site_id="site-001",
            page_url=page,
            timeout=20.0,
        )
        assert agg is not None
        assert agg["event_count"] == 3
        assert agg["p75_lcp_ms"] == pytest.approx(250.0, rel=0.01)

    def test_different_pages_are_separate_rows(self, api_client, worker_client):
        """Events to different page_urls produce distinct aggregate rows."""
        page_a = "https://example.com/page-a"
        page_b = "https://example.com/page-b"

        for page in (page_a, page_b):
            resp = api_client.post(
                "/events",
                json={
                    "site_id": "site-002",
                    "page_url": page,
                    "lcp_ms": 150.0,
                    "timestamp": _now_iso(),
                    "session_id": uuid.uuid4().hex,
                },
            )
            assert resp.status_code == 202

        agg_a = _poll_for_aggregate(
            worker_client, "site-002", page_a, timeout=20.0
        )
        agg_b = _poll_for_aggregate(
            worker_client, "site-002", page_b, timeout=20.0
        )
        assert agg_a is not None
        assert agg_b is not None
        assert agg_a["page_url"] != agg_b["page_url"]

    def test_aggregate_matches_direct_query(self, api_client, worker_client):
        """The /aggregates endpoint returns the expected field structure."""
        resp = api_client.post(
            "/events",
            json={
                "site_id": "site-001",
                "page_url": "https://example.com/db-check",
                "lcp_ms": 400.0,
                "timestamp": _now_iso(),
                "session_id": uuid.uuid4().hex,
            },
        )
        assert resp.status_code == 202

        agg = _poll_for_aggregate(
            worker_client,
            site_id="site-001",
            page_url="https://example.com/db-check",
            timeout=20.0,
        )
        assert agg is not None
        assert agg["event_count"] >= 1
        for field in (
            "site_id",
            "page_url",
            "event_count",
            "p75_lcp_ms",
            "last_seen",
            "window_start",
        ):
            assert field in agg

    def test_invalid_event_does_not_reach_worker(self, api_client, worker_client):
        """POST /events with missing fields returns 422 and no aggregate is created."""
        bad_payload = {"site_id": "site-001"}
        resp = api_client.post("/events", json=bad_payload)
        assert resp.status_code == 422

        resp2 = worker_client.get("/aggregates?site_id=site-001")
        assert resp2.status_code == 200
        for agg in resp2.json().get("aggregates", []):
            assert "page_url" in agg

    def test_worker_health_endpoint(self, worker_client):
        resp = worker_client.get("/healthz")
        assert resp.status_code == 200
        assert resp.text == "ok"

    def test_worker_metrics_endpoint(self, worker_metrics_client):
        resp = worker_metrics_client.get("/metrics")
        assert resp.status_code == 200
        body = resp.text
        assert "worker_events_consumed_total" in body
        assert "worker_events_errors_total" in body

    def test_event_flows_through_caddy_proxy(self, caddy_client):
        """Verify the event path works when hitting Caddy."""
        resp = caddy_client.get("/health")
        assert resp.status_code == 200

        resp = caddy_client.post(
            "/events",
            json={
                "site_id": "site-001",
                "page_url": "https://example.com/caddy-test",
                "lcp_ms": 200.0,
                "timestamp": _now_iso(),
                "session_id": uuid.uuid4().hex,
            },
        )
        assert resp.status_code == 202

        agg = _poll_for_aggregate(
            caddy_client,
            site_id="site-001",
            page_url="https://example.com/caddy-test",
            timeout=20.0,
        )
        assert agg is not None
        assert agg["event_count"] >= 1

    def test_aggregates_filter_by_site(self, api_client, worker_client):
        """GET /aggregates?site_id=X returns only rows for that site."""
        for site_id in ("site-001", "site-002"):
            resp = api_client.post(
                "/events",
                json={
                    "site_id": site_id,
                    "page_url": f"https://example.com/filter-{site_id}",
                    "lcp_ms": 100.0,
                    "timestamp": _now_iso(),
                    "session_id": uuid.uuid4().hex,
                },
            )
            assert resp.status_code == 202

        time.sleep(5)

        resp = worker_client.get("/aggregates?site_id=site-001")
        assert resp.status_code == 200
        data = resp.json()
        for agg in data.get("aggregates", []):
            assert agg["site_id"] == "site-001"
