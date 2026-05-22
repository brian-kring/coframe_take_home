import logging
from contextlib import asynccontextmanager

from fastapi import FastAPI, HTTPException, status
from prometheus_fastapi_instrumentator import Instrumentator

from config import LOG_LEVEL
from database import close_pool, get_site_config
from kafka_producer import close_producer, init_producer, publish_event
from models import EventPayload, SiteConfig

logging.basicConfig(
    level=getattr(logging, LOG_LEVEL.upper(), logging.INFO),
    format="%(asctime)s %(levelname)s %(name)s: %(message)s",
)
logger = logging.getLogger(__name__)


@asynccontextmanager
async def lifespan(app: FastAPI):
    await init_producer()
    yield
    await close_producer()
    await close_pool()


app = FastAPI(title="coframe-api", version="0.1.0", lifespan=lifespan)

Instrumentator().instrument(app).expose(app)


@app.get("/health")
async def health():
    return {"status": "ok"}


@app.post("/events", status_code=status.HTTP_202_ACCEPTED)
async def ingest_event(payload: EventPayload):
    logger.info("Received event site_id=%s page_url=%s", payload.site_id, payload.page_url)
    await publish_event(payload.model_dump())
    return {"status": "accepted"}


@app.get("/config/{site_id}", response_model=SiteConfig)
async def get_config(site_id: str):
    config = await get_site_config(site_id)
    if config is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail=f"Unknown site_id: {site_id}",
        )
    return config
