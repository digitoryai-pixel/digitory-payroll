# Face attendance (in-house)

Staff punch in and out at a tablet kiosk at each outlet by looking at the
camera and turning their head the way the screen asks. Everything runs on
Digitory's own servers. No third-party biometric API is used, and **no photos
are stored**.

## Components

| Piece | What it does |
|---|---|
| `face-service/` (Python, OpenCV) | Detects the face (**YuNet**, MIT licence) and turns it into a 128-number template (**SFace**, Apache-2.0). It also measures quality and head pose. It keeps nothing. |
| `backend/internal/face` (Go) | Makes the decisions: enrolment checks, 1:N matching with a margin rule, and the liveness challenge. |
| Payroll API | Consent, enrolment, kiosk devices, challenges, punches and the attempt log. Everything is tenant-isolated by row-level security. |
| `web/app/kiosk` | Full-screen tablet kiosk. |
| Employee page → Face attendance | Consent and webcam enrolment. |
| `/face` admin page | Kiosks, staff still to enrol, recent attempts. |

Both models are licensed for commercial use. InsightFace's ArcFace models were
avoided on purpose because their weights are licensed for non-commercial use only.

## Flow

1. **Consent.** A manager records the employee's consent to the face-attendance notice: who recorded it, when, and the notice version. Enrolment is refused without it.
2. **Enrolment.** 3–5 webcam photos. Each must pass strict checks: one face, sharp, well lit, facing the camera. The photos must match each other, and the face must not already belong to another employee (this blocks one person holding two employee records). Up to 5 templates are stored.
3. **Kiosk punch.**
   1. The tablet (paired with an outlet-scoped device token) asks for a challenge: `left`, `right`, `left_right` or `right_left`, with a single-use nonce that expires in 90 seconds.
   2. It captures 2 straight frames, then 3 per head turn.
   3. The API checks liveness, then matches the face against that outlet's staff, falling back to the rest of the group for staff covering another outlet (flagged `other_outlet`).
   4. A match records a `face` punch with its score. IN or OUT is decided from the day's punches.
4. **Erasure.** Withdrawing consent, or a `staff.exited` webhook, deletes the templates (DPDP Act 2023 data minimisation).

## Thresholds (tenant settings)

| Setting | Default | Meaning |
|---|---|---|
| `face_accept` | 0.62 | Best cosine similarity needed to punch |
| `face_margin` | 0.10 | Best match must beat the next person by this much |
| `face_retry` | 0.45 | Between `face_retry` and `face_accept`, ask to try again |

How these were calibrated (`backend/cmd/faceeval`): 12 synthetic (non-real)
faces, with kiosk-condition probe shots (dim light, blur, JPEG compression,
rotation, scale).

- 16 of 16 genuine probes were matched to the right person.
- 0 of 16 unenrolled-visitor probes were accepted.
- 12 of 12 tilted-photo attacks were blocked, under every challenge.

Look-alike impostors reached 0.56, which is why the threshold is 0.62 and not
SFace's published 0.363. **This is a small synthetic sample.** Run `faceeval` on
photos from the pilot outlet, and review `GET /v1/face/attempts` (scores are
logged for every attempt), before rolling out widely.

## Liveness: what it stops and what it doesn't

The yaw measure is the nose's offset from the eye midpoint, measured along the
eye line and divided by the eye distance. On a flat photo, the nose and eyes
lie in one plane, so tilting a print moves the measure only slightly through
perspective: at most 0.14 in our tests after the roll fix. A real head turn of
about 30° moves it by 0.3 or more. The turn must be at least 0.30 **relative to
the person's own starting pose**.

- **Stops:** printed photos, photos on a phone or tablet held up and tilted, swapping people mid-sequence, two people in frame, and replaying a challenge (single-use nonce).
- **Residual risk:** a video of the employee turning their head that happens to match the random challenge (a 1-in-4 chance per attempt). Every attempt is logged, and repeated failures from one device stand out on the `/face` page.
- **Hardening options:** add a passive anti-spoof model (e.g. MiniFASNet, Apache-2.0) in the face service, or use kiosks with an IR or depth camera.

## Running the face service

```bash
cd face-service
pip install -r requirements.txt
# models (pinned in the Dockerfile by SHA-256):
#   https://huggingface.co/opencv/face_detection_yunet  (face_detection_yunet_2023mar.onnx)
#   https://huggingface.co/opencv/face_recognition_sface (face_recognition_sface_2021dec.onnx)
FACE_SERVICE_KEY=… FACE_MODEL_DIR=./models uvicorn app:app --port 8090
FACE_TEST_DIR=/path/to/test/faces pytest -q
```

The API needs `FACE_SERVICE_URL` and `FACE_SERVICE_KEY`. Without them, the face
endpoints return 503 and everything else works.

## API

| Call | Auth |
|---|---|
| `GET /v1/employees/{id}/face` | tenant key |
| `POST /v1/employees/{id}/face/consent` `{recorded_by, notice_version}` | tenant key |
| `POST /v1/employees/{id}/face/enroll` `{images: [base64 JPEG ×3–5]}` | tenant key |
| `DELETE /v1/employees/{id}/face` (withdraw + erase) | tenant key |
| `GET/POST /v1/kiosk-devices`, `POST /v1/kiosk-devices/{id}/revoke` | tenant key |
| `GET /v1/face/attempts` | tenant key |
| `GET /v1/kiosk/hello`, `POST /v1/kiosk/challenge`, `POST /v1/kiosk/punch` `{nonce, images}` | `X-Kiosk-Token` |
