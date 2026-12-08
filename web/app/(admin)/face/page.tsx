import Link from "next/link";
import { api } from "@/lib/api";
import AddKiosk from "./add-kiosk";

const RESULT: Record<string, string> = {
  matched: "Punched",
  retry: "Asked to retry",
  unknown: "Not recognised",
  liveness_failed: "Liveness failed",
};

const ago = (iso: string | null) => {
  if (!iso) return "never";
  const m = Math.round((Date.now() - new Date(iso).getTime()) / 60000);
  return m < 60 ? `${Math.max(m, 0)} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : new Date(iso).toLocaleDateString("en-IN");
};

export default async function FaceAttendance() {
  const [devices, attempts, outlets, emps] = await Promise.all([
    api<any[]>("/v1/kiosk-devices"),
    api<any[]>("/v1/face/attempts"),
    api<any[]>("/v1/outlets"),
    api<any[]>("/v1/employees"),
  ]);
  const statuses = await Promise.all(emps.map((e) => api(`/v1/employees/${e.id}/face`).catch(() => null)));
  const enrolled = statuses.filter((s) => s?.templates > 0).length;
  const missing = emps.filter((_, i) => !(statuses[i]?.templates > 0));
  const matched = attempts.filter((a) => a.result === "matched").length;
  const failed = attempts.filter((a) => a.result === "liveness_failed" || a.result === "unknown").length;

  return (
    <>
      <div className="topbar">
        <div>
          <h1>Face attendance</h1>
          <div className="sub">In-house face recognition with a head-turn liveness check. Kiosk tablets at each outlet; no photos stored.</div>
        </div>
        <a className="btn secondary" href="/kiosk" target="_blank">Open kiosk</a>
      </div>

      <div className="kpis">
        <div className="kpi"><b>{enrolled}/{emps.length}</b><span>Staff enrolled</span></div>
        <div className="kpi"><b>{devices.filter((d) => !d.revoked_at).length}</b><span>Active kiosks</span></div>
        <div className="kpi"><b>{matched}</b><span>Face punches (recent)</span></div>
        <div className="kpi"><b>{failed}</b><span>Rejected attempts (recent)</span></div>
      </div>

      <div className="grid2">
        <div className="card scroll">
          <h2>Kiosk tablets</h2>
          <table style={{ marginBottom: 16 }}>
            <thead><tr><th>Device</th><th>Outlet</th><th>Token</th><th>Last seen</th></tr></thead>
            <tbody>
              {devices.map((d) => (
                <tr key={d.id}>
                  <td><b>{d.name}</b></td>
                  <td>{d.outlet}</td>
                  <td><code>{d.prefix}…</code></td>
                  <td>{d.revoked_at ? <span className="pill draft">revoked</span> : ago(d.last_seen_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <AddKiosk outlets={outlets} />
        </div>
        <div className="card">
          <h2>Still to enrol</h2>
          {missing.length === 0 ? (
            <p className="muted">Everyone is enrolled.</p>
          ) : (
            <table>
              <tbody>
                {missing.map((e) => (
                  <tr key={e.id}>
                    <td className="key">{e.code}</td>
                    <td><Link href={`/employees/${e.id}`}><b>{e.name}</b></Link></td>
                    <td>{e.outlet}</td>
                    <td className="num"><Link className="muted" href={`/employees/${e.id}`}>Enrol →</Link></td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <h2 style={{ marginTop: 22 }}>How a punch is checked</h2>
          <ol style={{ margin: 0, paddingLeft: 18, lineHeight: 1.75, fontSize: 13 }}>
            <li>The kiosk asks for a random head movement (left, right, or both in order)</li>
            <li>The turn must be a real 3-D turn: a printed photo or a phone screen doesn&apos;t produce one</li>
            <li>The face is matched against that outlet&apos;s staff first, then the rest of the group</li>
            <li>The match must score at least 0.62 and beat the next closest person by at least 0.10. Otherwise the person is asked to try again</li>
          </ol>
        </div>
      </div>

      <div className="card scroll">
        <h2>Recent attempts</h2>
        <table>
          <thead><tr><th>Time</th><th>Outlet / device</th><th>Result</th><th>Employee</th><th className="num">Score</th><th className="num">Next best</th><th>Detail</th></tr></thead>
          <tbody>
            {attempts.map((a, i) => (
              <tr key={i}>
                <td style={{ whiteSpace: "nowrap" }}>{new Date(a.at).toLocaleString("en-IN", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })}</td>
                <td>{a.outlet}<div className="muted">{a.device}</div></td>
                <td><span className={`pill ${a.result === "matched" ? "active" : a.result === "retry" ? "computed" : "bad"}`}>{RESULT[a.result] ?? a.result}</span></td>
                <td>{a.name ? <><b>{a.name}</b> <span className="muted">{a.code}</span></> : <span className="muted">—</span>}</td>
                <td className="num">{a.best_score ?? "—"}</td>
                <td className="num">{a.second_score ?? "—"}</td>
                <td className="muted">{a.liveness_reason ? a.liveness_reason.replaceAll("_", " ") : ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
