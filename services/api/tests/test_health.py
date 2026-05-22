class TestHealth:
    def test_health_returns_ok(self, api_client):
        resp = api_client.get("/health")
        assert resp.status_code == 200
        assert resp.json() == {"status": "ok"}

    def test_health_returns_uvicorn_server_header(self, api_client):
        resp = api_client.get("/health")
        assert resp.status_code == 200
        assert resp.headers.get("server", "").lower() == "uvicorn"
