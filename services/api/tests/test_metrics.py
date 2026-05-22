class TestMetrics:
    def test_metrics_endpoint_returns_200(self, api_client):
        resp = api_client.get("/metrics")
        assert resp.status_code == 200

    def test_metrics_contains_prometheus_format(self, api_client):
        resp = api_client.get("/metrics")
        body = resp.text
        assert "# HELP" in body or "# TYPE" in body

    def test_metrics_includes_request_count(self, api_client):
        api_client.get("/health")
        resp = api_client.get("/metrics")
        body = resp.text
        assert "http_requests_total" in body or "requests_total" in body

    def test_metrics_includes_handler_labels(self, api_client):
        api_client.get("/health")
        api_client.get("/config/site-001")
        resp = api_client.get("/metrics")
        body = resp.text
        assert 'handler="/health"' in body
        assert 'handler="/config/{site_id}"' in body
        assert 'method="GET"' in body

    def test_metrics_content_type(self, api_client):
        resp = api_client.get("/metrics")
        assert "text/plain" in resp.headers.get("content-type", "")
