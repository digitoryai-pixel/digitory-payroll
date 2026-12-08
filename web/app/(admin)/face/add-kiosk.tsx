"use client";
import { useState } from "react";

export default function AddKiosk({ outlets }: { outlets: { id: string; name: string }[] }) {
  const [outlet, setOutlet] = useState(outlets[0]?.id ?? "");
  const [name, setName] = useState("Staff entrance tablet");
  const [token, setToken] = useState<string | null>(null);
  const [err, setErr] = useState("");

  const add = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr("");
    const r = await fetch("/api/kiosk-devices", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ outlet_id: outlet, name }) });
    const j = await r.json();
    if (!r.ok) return setErr(j.error);
    setToken(j.device_token);
  };

  return (
    <div>
      <form className="inline" onSubmit={add}>
        <label>
          Outlet
          <select value={outlet} onChange={(e) => setOutlet(e.target.value)}>
            {outlets.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
          </select>
        </label>
        <label>Device name<input value={name} onChange={(e) => setName(e.target.value)} /></label>
        <button className="btn">Add kiosk</button>
      </form>
      {err && <div className="err" style={{ marginTop: 10 }}>{err}</div>}
      {token && (
        <div className="okbox" style={{ marginTop: 12 }}>
          Open <code>/kiosk</code> on the tablet and enter this device token. It is shown only once:
          <pre style={{ margin: "8px 0 0", userSelect: "all" }}>{token}</pre>
        </div>
      )}
    </div>
  );
}
