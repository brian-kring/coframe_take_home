import logging
import socket
import subprocess
import time
import uuid
from typing import Iterator

import httpx
import psycopg2
import pytest

logging.basicConfig(level=logging.INFO)

K3D_CLUSTER = "platform"
POSTGRES_PORT = 5432
API_PORT = 8000
LOCAL_API_PORT = 18000
LOCAL_POSTGRES_PORT = 15432


class PortForward:
    def __init__(self, svc: str, local_port: int, target_port: int, namespace: str = "default"):
        self.svc = svc
        self.local_port = local_port
        self.target_port = target_port
        self.namespace = namespace
        self._proc: subprocess.Popen | None = None

    def start(self) -> int:
        if self._proc is not None:
            return self.local_port
        spec = f"svc/{self.svc}"
        if self.namespace:
            spec = f"{spec} -n {self.namespace}"
        cmd = f"kubectl port-forward {spec} {self.local_port}:{self.target_port}"
        logging.info("Starting port-forward: %s", cmd)
        self._proc = subprocess.Popen(
            cmd.split(),
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
        )
        self._wait_until_ready()
        return self.local_port

    def stop(self) -> None:
        if self._proc is not None:
            logging.info("Stopping port-forward for %s:%d", self.svc, self.local_port)
            self._proc.terminate()
            try:
                self._proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self._proc.kill()
                self._proc.wait()
            self._proc = None

    def _wait_until_ready(self, timeout: float = 30.0) -> None:
        deadline = time.monotonic() + timeout
        last_error = None
        while time.monotonic() < deadline:
            try:
                with socket.create_connection(("127.0.0.1", self.local_port), timeout=1):
                    logging.info("Port-forward %s:%d is ready", self.svc, self.local_port)
                    return
            except (ConnectionRefusedError, OSError) as e:
                last_error = e
            time.sleep(0.5)
        raise RuntimeError(
            f"Port-forward for {self.svc}:{self.local_port} did not become ready "
            f"within {timeout}s. Last error: {last_error}"
        )


_api_pf = PortForward("api", LOCAL_API_PORT, API_PORT)
_postgres_pf = PortForward("postgres", LOCAL_POSTGRES_PORT, POSTGRES_PORT)


@pytest.fixture(scope="session", autouse=True)
def _start_port_forwards() -> Iterator[None]:
    try:
        subprocess.run(
            ["kubectl", "cluster-info"],
            capture_output=True,
            check=True,
            timeout=10,
        )
    except (subprocess.CalledProcessError, FileNotFoundError, subprocess.TimeoutExpired) as e:
        pytest.exit(
            f"kubectl is not connected to a cluster.\n"
            f"Ensure the k3d cluster '{K3D_CLUSTER}' is running.\n"
            f"Error: {e}"
        )
    _api_pf.start()
    _postgres_pf.start()
    yield
    _postgres_pf.stop()
    _api_pf.stop()


@pytest.fixture(scope="session")
def api_url() -> str:
    url = f"http://localhost:{LOCAL_API_PORT}"
    _wait_for_http(f"{url}/health", timeout=30.0)
    return url


@pytest.fixture(scope="session")
def api_client(api_url: str) -> httpx.Client:
    return httpx.Client(base_url=api_url, timeout=10.0)


@pytest.fixture(scope="session")
def postgres_conn() -> Iterator[psycopg2.extensions.connection]:
    conn = psycopg2.connect(
        host="localhost",
        port=LOCAL_POSTGRES_PORT,
        dbname="platform",
        user="platform",
        password="platform",
    )
    conn.autocommit = True
    try:
        yield conn
    finally:
        conn.close()


@pytest.fixture(scope="session")
def unique_session_id() -> str:
    return uuid.uuid4().hex


def _wait_for_http(url: str, timeout: float = 30.0) -> None:
    deadline = time.monotonic() + timeout
    last_error = None
    while time.monotonic() < deadline:
        try:
            resp = httpx.get(url, timeout=5.0)
            if resp.status_code < 500:
                return
        except httpx.RequestError as e:
            last_error = e
        time.sleep(1.0)
    raise RuntimeError(
        f"HTTP endpoint {url} did not become available within {timeout}s. "
        f"Last error: {last_error}"
    )
