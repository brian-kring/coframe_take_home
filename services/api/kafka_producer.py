import json
import logging

from aiokafka import AIOKafkaProducer
from aiokafka.admin import AIOKafkaAdminClient, NewTopic
from aiokafka.errors import TopicAlreadyExistsError

from config import KAFKA_BOOTSTRAP_SERVERS, KAFKA_TOPIC

logger = logging.getLogger(__name__)

_producer: AIOKafkaProducer | None = None


async def ensure_topic() -> None:
    admin = AIOKafkaAdminClient(bootstrap_servers=KAFKA_BOOTSTRAP_SERVERS)
    await admin.start()
    try:
        existing = await admin.list_topics()
        if KAFKA_TOPIC not in existing:
            await admin.create_topics([
                NewTopic(name=KAFKA_TOPIC, num_partitions=1, replication_factor=1)
            ])
            logger.info("Created topic: %s", KAFKA_TOPIC)
        else:
            logger.info("Topic already exists: %s", KAFKA_TOPIC)
    except TopicAlreadyExistsError:
        logger.info("Topic already exists: %s", KAFKA_TOPIC)
    finally:
        await admin.close()


async def init_producer() -> None:
    global _producer
    await ensure_topic()
    _producer = AIOKafkaProducer(
        bootstrap_servers=KAFKA_BOOTSTRAP_SERVERS,
        value_serializer=lambda v: json.dumps(v).encode("utf-8"),
    )
    await _producer.start()
    logger.info("Connected to Kafka (Redpanda)")


async def close_producer() -> None:
    global _producer
    if _producer is not None:
        await _producer.stop()
        _producer = None
        logger.info("Disconnected from Kafka (Redpanda)")


async def publish_event(event: dict) -> None:
    if _producer is None:
        raise RuntimeError("Kafka producer not initialized")
    await _producer.send_and_wait(KAFKA_TOPIC, event)
