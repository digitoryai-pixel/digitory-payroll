"""Tests for the face service.

Synthetic-face tests run when FACE_TEST_DIR points at a folder of single-face
portraits (we used synthetic, non-real faces; none are committed to the repo):

    FACE_TEST_DIR=/path/to/faces pytest -q
"""
import base64
import glob
import os

import cv2
import numpy as np
import pytest
from fastapi.testclient import TestClient

os.environ.setdefault("FACE_SERVICE_KEY", "test-key")
import app as svc  # noqa: E402
import faces  # noqa: E402

client = TestClient(svc.app)
H = {"X-Face-Key": "test-key"}
TEST_DIR = os.environ.get("FACE_TEST_DIR")


def b64(img) -> str:
    ok, buf = cv2.imencode(".jpg", img, [cv2.IMWRITE_JPEG_QUALITY, 85])
    return base64.b64encode(buf.tobytes()).decode()


def test_auth_required():
    r = client.post("/v1/analyze", json={"images": [b64(np.zeros((10, 10, 3), np.uint8))]})
    assert r.status_code == 401


def test_no_face_and_bad_image():
    blank = np.full((480, 640, 3), 128, np.uint8)
    r = client.post("/v1/analyze", headers=H, json={"purpose": "punch", "images": [b64(blank), "bm90IGFuIGltYWdl"]})
    assert r.status_code == 200
    a, b = r.json()["frames"]
    assert a["ok"] is False and a["error"] == "no_face"
    assert b["ok"] is False and b["error"].startswith("bad_image")


def faces_dir():
    files = sorted(glob.glob(os.path.join(TEST_DIR or "", "*.jpg")))
    if not files:
        pytest.skip("FACE_TEST_DIR not set")
    return files


def embed(img):
    fr = faces.analyze_image(img)
    return np.array(fr.embedding) if fr.ok else None


def test_same_face_matches_across_camera_conditions():
    rng = np.random.default_rng(7)
    for f in faces_dir()[:6]:
        img = cv2.imread(f)
        base = embed(img)
        if base is None:
            continue
        h, w = img.shape[:2]
        M = cv2.getRotationMatrix2D((w / 2, h / 2), rng.uniform(-8, 8), 0.8)
        cam = cv2.warpAffine(img, M, (w, h), borderMode=cv2.BORDER_REFLECT)
        cam = cv2.convertScaleAbs(cv2.resize(cam, (640, 640)), alpha=0.8, beta=-15)
        cam = cv2.imdecode(cv2.imencode(".jpg", cam, [cv2.IMWRITE_JPEG_QUALITY, 50])[1], 1)
        e = embed(cam)
        assert e is not None
        assert float(e @ base) > 0.55, f


def test_different_people_stay_below_accept_threshold():
    embs = [e for e in (embed(cv2.imread(f)) for f in faces_dir()) if e is not None]
    sims = [float(a @ b) for i, a in enumerate(embs) for b in embs[i + 1:]]
    assert sims and max(sims) < 0.55


def test_yaw_sign_and_enrol_gate():
    f = faces_dir()[0]
    img = cv2.imread(f)
    fr = faces.gate(faces.analyze_image(img), "enroll")
    assert fr.quality is not None
    # Mirroring the image flips the yaw sign: the pose estimate is geometric.
    mirrored = faces.analyze_image(cv2.flip(img, 1))
    assert np.sign(mirrored.quality.yaw) == -np.sign(fr.quality.yaw) or abs(fr.quality.yaw) < 0.05
    tiny = cv2.resize(img, (120, 120))
    small = faces.gate(faces.analyze_image(tiny), "enroll")
    assert not small.ok and "face_too_small" in small.issues


def test_api_returns_normalised_embedding():
    f = faces_dir()[0]
    r = client.post("/v1/analyze", headers=H, json={"purpose": "punch", "images": [b64(cv2.imread(f))]})
    fr = r.json()["frames"][0]
    assert fr["ok"] and len(fr["embedding"]) == 128
    assert abs(np.linalg.norm(fr["embedding"]) - 1) < 1e-3


def test_blurry_enrolment_rejected():
    img = cv2.resize(cv2.imread(faces_dir()[0]), (640, 640))
    fr = faces.gate(faces.analyze_image(cv2.GaussianBlur(img, (0, 0), 3)), "enroll")
    assert not fr.ok and "blurry" in fr.issues
