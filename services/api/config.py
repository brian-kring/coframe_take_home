import os

DATABASE_URL = os.getenv(
    "DATABASE_URL",
    "postgresql://platform:platform@postgres:5432/platform",
)

KAFKA_BOOTSTRAP_SERVERS = os.getenv(
    "KAFKA_BOOTSTRAP_SERVERS",
    "redpanda:9093",
)

KAFKA_TOPIC = os.getenv("KAFKA_TOPIC", "events")

LOG_LEVEL = os.getenv("LOG_LEVEL", "info")
