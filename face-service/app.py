"""Digitory face service — internal HTTP API used only by the payroll API.

POST /v1/analyze   {"purpose": "enroll"|"punch", "images": ["<base64 jpeg>", ...]}
  -> {"model": "sface_2021dec", "frames": [{ok, faces, error, issues, box, quality, embedding}]}

Auth: X-Face-Key header must equal FACE_SERVICE_KEY. Run it on a private
network next to the payroll API; it keeps nothing (no images, no embeddings).
"""
import hmac
import os
from typing import Literal

from fastapi import FastAPI, Header, HTTPException
from fastapi.concurrency import run_in_threadpool
from pydantic import BaseModel, Field

import faces

KEY = os.environ.get("FACE_SERVICE_KEY", "")

app = FastAPI(title="Digitory face service", docs_url=None, redoc_url=None)


class AnalyzeReq(BaseModel):
    purpose: Literal["enroll", "punch"] = "punch"
    images: list[str] = Field(min_length=1, max_length=8)


@app.get("/healthz")
def healthz():
    return {"ok": True, "model": faces.MODEL_ID}


@app.post("/v1/analyze")
async def analyze(req: AnalyzeReq, x_face_key: str = Header(default="")):
    if not KEY or not hmac.compare_digest(x_face_key, KEY):
        raise HTTPException(status_code=401, detail="bad key")
    frames = await run_in_threadpool(faces.analyze, req.images, req.purpose)
    return {"model": faces.MODEL_ID, "frames": frames}
