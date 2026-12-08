"use client";
import { useEffect, useRef, useState } from "react";

const NOTICE =
  "Digitory Payroll uses a face template (a list of numbers, not a photo) to record this employee's attendance at the outlet kiosk. " +
  "It is used only for attendance, never shared, and deleted when the employee leaves or withdraws consent.";

const ISSUE: Record<string, string> = {
  no_face: "no face found",
  multiple_faces: "more than one person in frame",
  face_too_small: "move closer",
  blurry: "blurry, hold still",
  too_dark: "too dark",
  too_bright: "too bright",
  not_facing_camera: "look straight at the camera",
  head_tilted: "keep the head level",
  low_detection_confidence: "face not clear",
};

export default function FaceEnrol({ id, name, initial }: { id: string; name: string; initial: any }) {
  const [st, setSt] = useState<any>(initial);
  const [by, setBy] = useState("");
  const [agree, setAgree] = useState(false);
  const [camOn, setCamOn] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [shots, setShots] = useState<string[]>([]);
  const video = useRef<HTMLVideoElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const stream = useRef<MediaStream | null>(null);
  const consented = st?.face_consent_at && !st?.face_withdrawn_at;

  useEffect(() => () => stream.current?.getTracks().forEach((t) => t.stop()), []);
  // The <video> only exists once camOn is true, so attach the stream after render.
  useEffect(() => {
    if (camOn && video.current && stream.current) video.current.srcObject = stream.current;
  }, [camOn]);

  const post = async (op: string, body: unknown) => {
    const r = await fetch(`/api/employees/${id}/face/${op}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error);
    return j;
  };

  const consent = async () => {
    setBusy(true);
    try {
      setSt(await post("consent", { recorded_by: by, notice_version: "face-attendance-notice-v1" }));
      setMsg(null);
    } catch (e: any) {
      setMsg({ ok: false, text: e.message });
    }
    setBusy(false);
  };

  const startCam = async () => {
    try {
      stream.current = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "user", width: { ideal: 1280 } } });
      setCamOn(true);
      setShots([]);
      setMsg(null);
    } catch {
      setMsg({ ok: false, text: "Camera not available. Allow camera access, or use a laptop/tablet with a camera." });
    }
  };

  const snap = () => {
    const v = video.current, c = canvas.current;
    if (!v || !c || !v.videoWidth) return;
    c.width = 720;
    c.height = Math.round((v.videoHeight / v.videoWidth) * 720);
    c.getContext("2d")!.drawImage(v, 0, 0, c.width, c.height);
    setShots((s) => [...s, c.toDataURL("image/jpeg", 0.9)].slice(-5));
  };

  const enrol = async () => {
    setBusy(true);
    try {
      const r = await post("enroll", { images: shots.map((s) => s.split(",")[1]) });
      if (r.enrolled) {
        setSt(r.status);
        setMsg({ ok: true, text: `Enrolled from ${r.good_frames} photos. ${name.split(" ")[0]} can now punch at the kiosk.` });
        stream.current?.getTracks().forEach((t) => t.stop());
        setCamOn(false);
        setShots([]);
      } else if (r.reason === "face_already_enrolled") {
        setMsg({ ok: false, text: `This face is already enrolled as ${r.duplicate_of?.name} (${r.duplicate_of?.code}). One person can't have two employee records.` });
      } else {
        const why = (r.frames ?? [])
          .map((f: any, i: number) => (f.ok ? null : `photo ${i + 1}: ${ISSUE[f.error] ?? f.error}`))
          .filter(Boolean)
          .join("; ");
        setMsg({ ok: false, text: `Not enrolled — need 3 good photos (${r.good_frames} passed). ${why}` });
      }
    } catch (e: any) {
      setMsg({ ok: false, text: e.message });
    }
    setBusy(false);
  };

  const erase = async () => {
    if (!window.confirm(`Erase ${name}'s face data? They will need to enrol again to use the kiosk.`)) return;
    const r = await fetch(`/api/employees/${id}/face`, { method: "DELETE" });
    setSt(await r.json());
    setMsg({ ok: true, text: "Face data erased and consent marked withdrawn." });
  };

  return (
    <div className="card">
      <h2>Face attendance</h2>
      <table style={{ marginBottom: 14 }}>
        <tbody>
          <tr><td className="muted" style={{ width: "40%" }}>Status</td><td>
            {st?.templates > 0 ? <span className="pill active">Enrolled</span> : consented ? <span className="pill computed">Consent given, not enrolled</span> : <span className="pill draft">Not set up</span>}
          </td></tr>
          {st?.face_consent_at && <tr><td className="muted">Consent</td><td>{new Date(st.face_consent_at).toLocaleDateString("en-IN")} · recorded by {st.face_consent_by}</td></tr>}
          {st?.templates > 0 && <tr><td className="muted">Templates</td><td>{st.templates} · {st.model} · {new Date(st.enrolled_at).toLocaleDateString("en-IN")}</td></tr>}
          {st?.face_withdrawn_at && <tr><td className="muted">Withdrawn</td><td>{new Date(st.face_withdrawn_at).toLocaleDateString("en-IN")}</td></tr>}
        </tbody>
      </table>

      {!consented && (
        <div className="consent">
          <p className="muted">{NOTICE}</p>
          <label style={{ flexDirection: "row", alignItems: "center", gap: 8, color: "var(--navy)", margin: "8px 0" }}>
            <input type="checkbox" checked={agree} onChange={(e) => setAgree(e.target.checked)} style={{ minWidth: 0 }} />
            {name} has read this notice and agrees
          </label>
          <form className="inline" onSubmit={(e) => { e.preventDefault(); consent(); }}>
            <label>Recorded by<input value={by} onChange={(e) => setBy(e.target.value)} placeholder="Manager name" /></label>
            <button className="btn" disabled={!agree || !by || busy}>Record consent</button>
          </form>
        </div>
      )}

      {consented && !camOn && (
        <div className="actions">
          <button className="btn" onClick={startCam}>{st?.templates > 0 ? "Re-enrol face" : "Enrol face"}</button>
          {(st?.templates > 0 || consented) && <button className="btn secondary" onClick={erase}>Erase face data</button>}
        </div>
      )}

      {camOn && (
        <div>
          <p className="muted" style={{ marginTop: 0 }}>Good light on the face, look straight at the camera. Take 3–5 photos, moving slightly between them.</p>
          <div className="enrol-cam">
            <video ref={video} autoPlay playsInline muted />
            <div className="oval" />
          </div>
          <div className="thumbs">
            {shots.map((s, i) => <img key={i} src={s} alt={`shot ${i + 1}`} />)}
          </div>
          <div className="actions">
            <button className="btn secondary" onClick={snap} disabled={shots.length >= 5}>Take photo ({shots.length}/5)</button>
            <button className="btn" onClick={enrol} disabled={shots.length < 3 || busy}>{busy ? "Checking…" : "Save enrolment"}</button>
          </div>
        </div>
      )}
      <canvas ref={canvas} hidden />
      {msg && <div className={msg.ok ? "okbox" : "err"} style={{ marginTop: 12 }}>{msg.text}</div>}
    </div>
  );
}
