import json

import pytest


class TestGetConfig:
    def test_known_site_returns_config(self, api_client):
        resp = api_client.get("/config/site-001")
        assert resp.status_code == 200
        data = resp.json()
        assert data["site_id"] == "site-001"
        assert isinstance(data["active_experiments"], list)
        assert len(data["active_experiments"]) == 4
        assert data["sampling_rate"] == 0.5

    def test_unknown_site_returns_404(self, api_client):
        resp = api_client.get("/config/nonexistent-site")
        assert resp.status_code == 404
        assert "Unknown site_id" in resp.json()["detail"]

    def test_config_matches_postgresql(self, api_client, postgres_conn):
        resp = api_client.get("/config/site-002")
        assert resp.status_code == 200
        api_data = resp.json()

        cur = postgres_conn.cursor()
        cur.execute(
            "SELECT site_id, active_experiments, sampling_rate "
            "FROM site_configs WHERE site_id = %s",
            ("site-002",),
        )
        row = cur.fetchone()
        cur.close()

        assert row is not None
        assert api_data["site_id"] == row[0]
        db_experiments = row[1]
        if isinstance(db_experiments, str):
            db_experiments = json.loads(db_experiments)
        assert api_data["active_experiments"] == db_experiments
        assert api_data["sampling_rate"] == row[2]

    def test_empty_experiments_site(self, api_client):
        resp = api_client.get("/config/site-003")
        assert resp.status_code == 200
        data = resp.json()
        assert data["site_id"] == "site-003"
        assert data["active_experiments"] == []
        assert data["sampling_rate"] == pytest.approx(0.1)

    def test_all_seed_sites_exist_in_postgres(self, postgres_conn):
        cur = postgres_conn.cursor()
        cur.execute("SELECT site_id FROM site_configs ORDER BY site_id")
        rows = cur.fetchall()
        cur.close()
        site_ids = [r[0] for r in rows]
        assert "site-001" in site_ids
        assert "site-002" in site_ids
        assert "site-003" in site_ids

    def test_config_response_structure(self, api_client):
        resp = api_client.get("/config/site-001")
        assert resp.status_code == 200
        data = resp.json()

        assert "site_id" in data
        assert "active_experiments" in data
        assert "sampling_rate" in data

        for exp in data["active_experiments"]:
            assert "id" in exp
            assert "name" in exp
            assert "variant" in exp

    def test_slash_in_site_id_returns_404(self, api_client):
        resp = api_client.get("/config/site/001")
        assert resp.status_code == 404

    def test_config_response_type(self, api_client):
        resp = api_client.get("/config/site-001")
        assert resp.status_code == 200
        assert resp.headers["content-type"].startswith("application/json")
