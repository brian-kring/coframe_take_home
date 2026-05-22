import json
import logging

import asyncpg

from config import DATABASE_URL

logger = logging.getLogger(__name__)

_pool: asyncpg.Pool | None = None


async def get_pool() -> asyncpg.Pool:
    global _pool
    if _pool is None:
        _pool = await asyncpg.create_pool(
            DATABASE_URL,
            min_size=2,
            max_size=10,
        )
        logger.info("Connected to PostgreSQL")
    return _pool


async def close_pool() -> None:
    global _pool
    if _pool is not None:
        await _pool.close()
        _pool = None
        logger.info("Disconnected from PostgreSQL")


async def get_site_config(site_id: str) -> dict | None:
    pool = await get_pool()
    async with pool.acquire() as conn:
        row = await conn.fetchrow(
            "SELECT site_id, active_experiments, sampling_rate "
            "FROM site_configs WHERE site_id = $1",
            site_id,
        )
    if row is None:
        return None
    return {
        "site_id": row["site_id"],
        "active_experiments": json.loads(row["active_experiments"]),
        "sampling_rate": row["sampling_rate"],
    }
