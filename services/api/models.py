from pydantic import BaseModel, Field


class EventPayload(BaseModel):
    site_id: str
    page_url: str
    lcp_ms: float
    timestamp: str
    session_id: str


class Experiment(BaseModel):
    id: str
    name: str
    variant: str


class SiteConfig(BaseModel):
    site_id: str
    active_experiments: list[Experiment] = Field(default_factory=list)
    sampling_rate: float = 0.0
