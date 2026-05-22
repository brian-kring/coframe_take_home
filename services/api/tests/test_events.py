import uuid


class TestPostEvents:
    def test_valid_event_returns_202(self, api_client, unique_session_id):
        payload = _make_event(session_id=unique_session_id)
        resp = api_client.post("/events", json=payload)
        assert resp.status_code == 202
        assert resp.json() == {"status": "accepted"}

    def test_event_accepted_with_all_fields(self, api_client):
        payload = {
            "site_id": "site-001",
            "page_url": "https://example.com/page",
            "lcp_ms": 350.0,
            "timestamp": "2025-06-01T12:00:00Z",
            "session_id": uuid.uuid4().hex,
        }
        resp = api_client.post("/events", json=payload)
        assert resp.status_code == 202
        assert resp.json() == {"status": "accepted"}

    def test_missing_required_field_returns_422(self, api_client):
        resp = api_client.post("/events", json={"site_id": "foo"})
        assert resp.status_code == 422

    def test_empty_body_returns_422(self, api_client):
        resp = api_client.post("/events", json={})
        assert resp.status_code == 422

    def test_invalid_lcp_type_returns_422(self, api_client, unique_session_id):
        payload = _make_event(session_id=unique_session_id)
        payload["lcp_ms"] = "not-a-number"
        resp = api_client.post("/events", json=payload)
        assert resp.status_code == 422

    def test_large_lcp_value_accepted(self, api_client, unique_session_id):
        payload = _make_event(session_id=unique_session_id, lcp_ms=99999.99)
        resp = api_client.post("/events", json=payload)
        assert resp.status_code == 202

    def test_multiple_events_accepted(self, api_client):
        for _ in range(3):
            sid = uuid.uuid4().hex
            payload = _make_event(session_id=sid, lcp_ms=150.0)
            resp = api_client.post("/events", json=payload)
            assert resp.status_code == 202


def _make_event(
    site_id="site-001",
    page_url="https://example.com/",
    lcp_ms=150.0,
    timestamp=None,
    session_id=None,
):
    if timestamp is None:
        timestamp = "2025-01-01T00:00:00Z"
    if session_id is None:
        session_id = uuid.uuid4().hex
    return {
        "site_id": site_id,
        "page_url": page_url,
        "lcp_ms": lcp_ms,
        "timestamp": timestamp,
        "session_id": session_id,
    }
