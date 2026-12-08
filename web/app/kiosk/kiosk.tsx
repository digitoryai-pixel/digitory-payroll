"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import "./kiosk.css";

type Phase =
  | { kind: "pair" }
  | { kind: "idle" }
  | { kind: "step"; text: string; arrow?: "left" | "right" }
  | { kind: "checking" }
  | { kind: "result"; ok: boolean; title: string; sub: string };

const TOKEN_KEY = "dp_kiosk_token";
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function store(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

export default function Kiosk() {
  const video = useRef<HTMLVideoElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const [token, setToken] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [info, setInfo] = useState<{ outlet: string; tenant: string } | null>(null);
  const [phase, setPhase] = useState<Phase>({ kind: "pair" });
  const [now, setNow] = useState(new Date());
  const [camError, setCamError] = useState("");
  const busy = phase.kind === "step" || phase.kind === "checking";

  useEffect(() => {
    const t = store()?.getItem(TOKEN_KEY);
    if (t) setToken(t);
    const i = setInterval(() => setNow(new Date()), 1000);
    return () => clearInterval(i);
  }, []);

  const call = useCallback(
    async (action: string, body?: unknown) => {
      const res = await fetch(`/kiosk/api/${action}`, {
        method: body === undefined ? "GET" : "POST",
        headers: { "x-kiosk-token": token ?? "", "content-type": "application/json" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      const json = await res.json().catch(() => ({}));
      if (res.status === 401) throw new Error("unpaired");
      if (!res.ok) throw new Error(json.error ?? "Something went wrong");
      return json;
    },
    [token],
  );

  // Pair + camera
  useEffect(() => {
    if (!token) return;
    call("hello")
      .then((h) => {
        setInfo(h);
        setPhase({ kind: "idle" });
      })
      .catch(() => {
        store()?.removeItem(TOKEN_KEY);
        setToken(null);
        setPhase({ kind: "pair" });
      });
    let stream: MediaStream | null = null;
    navigator.mediaDevices
      ?.getUserMedia({ video: { facingMode: "user", width: { ideal: 1280 }, height: { ideal: 720 } }, audio: false })
      .then((s) => {
        stream = s;
        if (video.current) video.current.srcObject = s;
      })
      .catch(() => setCamError("Camera not available. Allow camera access for this page."));
    return () => stream?.getTracks().forEach((t) => t.stop());
  }, [token, call]);

  // Frames are captured UNMIRRORED (the preview is mirrored only for display),
  // which is what the server's yaw sign expects.
  const grab = (): string | null => {
    const v = video.current, c = canvas.current;
    if (!v || !c || !v.videoWidth) return null;
    const w = 640, h = Math.round((v.videoHeight / v.videoWidth) * w);
    c.width = w;
    c.height = h;
    c.getContext("2d")!.drawImage(v, 0, 0, w, h);
    return c.toDataURL("image/jpeg", 0.82).split(",")[1];
  };

  const punch = async () => {
    if (busy) return;
    try {
      const ch = await call("challenge", {});
      const frames: string[] = [];
      setPhase({ kind: "step", text: "Look straight at the camera" });
      await sleep(900);
      for (let i = 0; i < 2; i++) {
        const f = grab();
        if (f) frames.push(f);
        await sleep(250);
      }
      for (const [i, dir] of (ch.steps as ("left" | "right")[]).entries()) {
        setPhase({ kind: "step", text: `${i ? "Now turn" : "Slowly turn"} your head to your ${dir.toUpperCase()}`, arrow: dir });
        await sleep(700);
        for (let k = 0; k < 3; k++) {
          await sleep(330);
          const f = grab();
          if (f) frames.push(f);
        }
      }
      setPhase({ kind: "checking" });
      const r = await call("punch", { nonce: ch.nonce, images: frames.slice(0, 8) });
      if (r.result === "matched") {
        const t = new Date(r.at).toLocaleTimeString("en-IN", { hour: "2-digit", minute: "2-digit" });
        const hello = new Date().getHours() < 12 ? "Good morning" : new Date().getHours() < 17 ? "Good afternoon" : "Good evening";
        setPhase({
          kind: "result",
          ok: true,
          title: `${hello}, ${String(r.employee.name).split(" ")[0]}`,
          sub: `Punched ${r.direction === "out" ? "OUT" : "IN"} at ${t}${r.other_outlet ? " · visiting outlet" : ""}`,
        });
      } else {
        setPhase({ kind: "result", ok: false, title: "Not punched", sub: r.message ?? "Please try again." });
      }
    } catch (e: any) {
      if (e.message === "unpaired") {
        store()?.removeItem(TOKEN_KEY);
        setToken(null);
        setPhase({ kind: "pair" });
        return;
      }
      setPhase({ kind: "result", ok: false, title: "Not punched", sub: e.message });
    }
    await sleep(4000);
    setPhase({ kind: "idle" });
  };

  if (!token || phase.kind === "pair") {
    return (
      <div className="kiosk pair">
        <img src="/lockup_white_text.png" alt="Digitory" className="kl" />
        <h1>Set up this tablet</h1>
        <p>Enter the device token from Payroll → Face attendance → Add kiosk.</p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            store()?.setItem(TOKEN_KEY, draft.trim());
            setToken(draft.trim());
          }}
        >
          <input value={draft} onChange={(e) => setDraft(e.target.value)} placeholder="dk_…" autoFocus />
          <button disabled={!draft.trim()}>Pair kiosk</button>
        </form>
      </div>
    );
  }

  return (
    <div className="kiosk" onClick={phase.kind === "idle" ? punch : undefined}>
      <header>
        <img src="/lockup_white_text.png" alt="Digitory" className="kl" />
        <div className="where">
          <b>{info?.outlet ?? "…"}</b>
          <span>{info?.tenant}</span>
        </div>
        <div className="clock">
          {now.toLocaleTimeString("en-IN", { hour: "2-digit", minute: "2-digit" })}
          <span>{now.toLocaleDateString("en-IN", { weekday: "long", day: "numeric", month: "long" })}</span>
        </div>
      </header>
      <div className={`stage ${phase.kind === "result" ? (phase.ok ? "ok" : "bad") : ""}`}>
        <video ref={video} autoPlay playsInline muted />
        <div className="oval" />
        {phase.kind === "step" && phase.arrow && <div className={`arrow ${phase.arrow}`}>{phase.arrow === "left" ? "◀" : "▶"}</div>}
      </div>
      <canvas ref={canvas} hidden />
      <footer>
        {camError && <div className="msg bad">{camError}</div>}
        {phase.kind === "idle" && !camError && <button className="go">Tap to punch in / out</button>}
        {phase.kind === "step" && <div className="msg">{phase.text}</div>}
        {phase.kind === "checking" && <div className="msg">Checking…</div>}
        {phase.kind === "result" && (
          <div className={`msg ${phase.ok ? "ok" : "bad"}`}>
            <b>{phase.title}</b>
            <span>{phase.sub}</span>
          </div>
        )}
        <p className="privacy">Your face is matched against a numeric template only. No photos are stored.</p>
      </footer>
    </div>
  );
}
