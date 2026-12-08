"""Face engine: OpenCV YuNet (detection, MIT) + SFace (recognition, Apache-2.0).

Both models are licensed for commercial use. The engine is stateless: it turns
images into face measurements and 128-d embeddings. Templates, matching and
liveness decisions live in the payroll API, inside the tenant's own
row-level-secured database, so this service never stores biometric data.
"""
from __future__ import annotations

import base64
import os
import threading
from dataclasses import asdict, dataclass, field

import cv2
import numpy as np

MODEL_DIR = os.environ.get("FACE_MODEL_DIR", os.path.join(os.path.dirname(__file__), "models"))
DETECTOR = os.path.join(MODEL_DIR, "face_detection_yunet_2023mar.onnx")
RECOGNIZER = os.path.join(MODEL_DIR, "face_recognition_sface_2021dec.onnx")
MODEL_ID = "sface_2021dec"

MAX_SIDE = 960  # downscale large frames before detection
MAX_BYTES = 2_000_000


@dataclass
class Quality:
    face_px: int = 0  # min(width, height) of the face box in the working image
    det_score: float = 0.0
    blur: float = 0.0  # variance of Laplacian on the aligned 112x112 crop (sharp ~1000+, sigma-3 blur ~70)
    brightness: float = 0.0  # mean grey level of the aligned crop
    yaw: float = 0.0  # >0: subject turned to their LEFT (unmirrored camera image)
    roll: float = 0.0  # degrees, eye-line tilt


@dataclass
class Frame:
    ok: bool
    faces: int = 0
    error: str | None = None
    issues: list[str] = field(default_factory=list)
    box: list[float] | None = None
    quality: Quality | None = None
    embedding: list[float] | None = None


_local = threading.local()


def _models():
    # OpenCV DNN objects are not thread-safe: one pair per worker thread.
    if not hasattr(_local, "det"):
        _local.det = cv2.FaceDetectorYN.create(DETECTOR, "", (320, 320), 0.7, 0.3, 50)
        _local.rec = cv2.FaceRecognizerSF.create(RECOGNIZER, "")
    return _local.det, _local.rec


def decode(b64: str) -> np.ndarray:
    if "," in b64[:64]:  # tolerate data URLs
        b64 = b64.split(",", 1)[1]
    raw = base64.b64decode(b64, validate=False)
    if len(raw) > MAX_BYTES:
        raise ValueError("image larger than 2 MB")
    img = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
    if img is None:
        raise ValueError("not a JPEG/PNG image")
    h, w = img.shape[:2]
    s = MAX_SIDE / max(h, w)
    if s < 1:
        img = cv2.resize(img, (int(w * s), int(h * s)), interpolation=cv2.INTER_AREA)
    return img


def _pose(f: np.ndarray) -> tuple[float, float]:
    # YuNet landmarks: right eye, left eye, nose tip, right mouth, left mouth
    # Yaw = nose offset from the eye midpoint, measured ALONG the eye line, so a
    # sideways head tilt (roll) or a rotated camera doesn't read as a turn.
    rex, rey, lex, ley, nx, ny = f[4], f[5], f[6], f[7], f[8], f[9]
    ex, ey = lex - rex, ley - rey
    eye_dist = max(1e-3, float(np.hypot(ex, ey)))
    mx, my = (rex + lex) / 2, (rey + ley) / 2
    yaw = ((nx - mx) * ex + (ny - my) * ey) / (eye_dist * eye_dist)
    roll = float(np.degrees(np.arctan2(ey, ex)))
    return float(yaw), roll


def analyze_image(img: np.ndarray, want_embedding: bool = True) -> Frame:
    det, rec = _models()
    h, w = img.shape[:2]
    det.setInputSize((w, h))
    _, faces = det.detect(img)
    if faces is None or len(faces) == 0:
        return Frame(ok=False, faces=0, error="no_face")
    face = max(faces, key=lambda r: r[2] * r[3])
    issues: list[str] = []
    if len(faces) > 1:
        # Only count other faces that are reasonably large (a second person, not a poster far behind).
        big = [f for f in faces if f[2] * f[3] > 0.25 * face[2] * face[3]]
        if len(big) > 1:
            issues.append("multiple_faces")
    aligned = rec.alignCrop(img, face)
    grey = cv2.cvtColor(aligned, cv2.COLOR_BGR2GRAY)
    yaw, roll = _pose(face)
    q = Quality(
        face_px=int(min(face[2], face[3])),
        det_score=round(float(face[14]), 3),
        blur=round(float(cv2.Laplacian(grey, cv2.CV_64F).var()), 1),
        brightness=round(float(grey.mean()), 1),
        yaw=round(yaw, 3),
        roll=round(roll, 1),
    )
    emb = None
    if want_embedding:
        e = rec.feature(aligned).flatten().astype(np.float32)
        e /= max(1e-9, float(np.linalg.norm(e)))
        emb = [round(float(x), 6) for x in e]
    return Frame(ok=True, faces=len(faces), issues=issues, box=[round(float(x), 1) for x in face[:4]], quality=q, embedding=emb)


# Quality gates. Enrolment is strict (a bad template hurts every future punch);
# punches are lenient so staff aren't blocked by a kitchen camera.
ENROLL = dict(min_face_px=90, min_det=0.75, min_blur=150.0, min_bright=45, max_bright=220, max_abs_yaw=0.25, max_abs_roll=20)
PUNCH = dict(min_face_px=60, min_det=0.70, min_blur=40.0, min_bright=30, max_bright=235, max_abs_yaw=9.0, max_abs_roll=35)


def gate(fr: Frame, purpose: str) -> Frame:
    if not fr.ok or fr.quality is None:
        return fr
    g = ENROLL if purpose == "enroll" else PUNCH
    q = fr.quality
    if q.face_px < g["min_face_px"]:
        fr.issues.append("face_too_small")
    if q.det_score < g["min_det"]:
        fr.issues.append("low_detection_confidence")
    if q.blur < g["min_blur"]:
        fr.issues.append("blurry")
    if q.brightness < g["min_bright"]:
        fr.issues.append("too_dark")
    if q.brightness > g["max_bright"]:
        fr.issues.append("too_bright")
    if abs(q.yaw) > g["max_abs_yaw"]:
        fr.issues.append("not_facing_camera")
    if abs(q.roll) > g["max_abs_roll"]:
        fr.issues.append("head_tilted")
    if purpose == "enroll" and fr.issues:
        fr.ok = False
        fr.error = fr.issues[0]
    return fr


def analyze(images_b64: list[str], purpose: str) -> list[dict]:
    out = []
    for b in images_b64:
        try:
            fr = gate(analyze_image(decode(b)), purpose)
        except ValueError as e:
            fr = Frame(ok=False, error=f"bad_image: {e}")
        d = asdict(fr)
        out.append(d)
    return out
