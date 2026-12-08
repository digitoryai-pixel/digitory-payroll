import { api, isDemo } from "@/lib/api";
import { hours, monthLabel } from "@/lib/format";

function monthRange(m: string) {
  const [y, mo] = m.split("-").map(Number);
  const days = new Date(Date.UTC(y, mo, 0)).getUTCDate();
  return { from: `${m}-01`, to: `${m}-${String(days).padStart(2, "0")}`, days, y, mo };
}

export default async function Attendance({ searchParams }: { searchParams: Promise<{ month?: string; outlet_id?: string }> }) {
  const sp = await searchParams;
  const now = new Date();
  const month = sp.month ?? (isDemo ? "2026-11" : `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`);
  const r = monthRange(month);
  const qs = new URLSearchParams({ from: r.from, to: r.to, outlet_id: sp.outlet_id ?? "" });
  const [rows, outlets] = await Promise.all([api<any[]>(`/v1/attendance?${qs}`), api<any[]>("/v1/outlets")]);

  const byEmp = new Map<string, { code: string; name: string; outlet: string; days: Record<string, any> }>();
  for (const a of rows) {
    if (!byEmp.has(a.employee_id)) byEmp.set(a.employee_id, { code: a.code, name: a.name, outlet: a.outlet, days: {} });
    byEmp.get(a.employee_id)!.days[a.work_date.slice(0, 10)] = a;
  }
  const dates = Array.from({ length: r.days }, (_, i) => `${month}-${String(i + 1).padStart(2, "0")}`);
  const dow = (d: string) => "SMTWTFS"[new Date(d + "T00:00:00Z").getUTCDay()];

  return (
    <>
      <div className="topbar">
        <div>
          <h1>Attendance — {monthLabel(r.from)}</h1>
          <div className="sub">From face terminals, biometric devices, geo-selfie app punches and Digitory POS logins</div>
        </div>
        <form className="inline">
          <label>Month<input type="month" name="month" defaultValue={month} /></label>
          <label>
            Outlet
            <select name="outlet_id" defaultValue={sp.outlet_id}>
              <option value="">All outlets</option>
              {outlets.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
            </select>
          </label>
          <button className="btn secondary">Show</button>
        </form>
      </div>
      <div className="card scroll">
        <table className="att">
          <thead>
            <tr>
              <th className="name">Employee</th>
              {dates.map((d) => (
                <th key={d}>{Number(d.slice(8))}<br /><span style={{ opacity: 0.6, fontWeight: 400 }}>{dow(d)}</span></th>
              ))}
              <th>Paid</th><th>Late</th><th>OT</th>
            </tr>
          </thead>
          <tbody>
            {[...byEmp.values()].map((e) => {
              const vals = Object.values(e.days);
              const paid = vals.reduce((s, a: any) => s + (a.status === "A" ? 0 : a.status === "HD" ? 0.5 : 1), 0);
              const late = vals.filter((a: any) => a.late_minutes > 0).length;
              const ot = vals.reduce((s, a: any) => s + a.ot_minutes, 0);
              return (
                <tr key={e.code}>
                  <td className="name"><b>{e.name}</b><div>{e.outlet}</div></td>
                  {dates.map((d) => {
                    const a = e.days[d];
                    if (!a) return <td key={d} className="muted">·</td>;
                    const flagged = (a.flags ?? []).some((f: string) => f === "punch_flagged" || f === "outside_geofence" || f === "missing_out_punch");
                    return (
                      <td key={d}>
                        <span
                          className={`st ${a.status}${flagged ? " flag" : ""}`}
                          title={`${a.status} · worked ${hours(a.worked_minutes)}${a.late_minutes ? ` · late ${a.late_minutes}m` : ""}${a.ot_minutes ? ` · OT ${hours(a.ot_minutes)}` : ""}${a.flags?.length ? ` · ${a.flags.join(", ")}` : ""}`}
                        >
                          {a.status}
                        </span>
                      </td>
                    );
                  })}
                  <td className="num"><b>{paid}</b></td>
                  <td className="num">{late}</td>
                  <td className="num">{hours(ot)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
        {byEmp.size === 0 && <p className="muted">No attendance computed for this month yet.</p>}
        <div className="legend">
          <span><span className="st P">P</span> Present</span>
          <span><span className="st HD">HD</span> Half day</span>
          <span><span className="st A">A</span> Absent (loss of pay)</span>
          <span><span className="st WO">WO</span> Week off</span>
          <span><span className="st L">L</span> Leave</span>
          <span><span className="st P flag">P</span> Needs review (geofence, face match or missing punch)</span>
        </div>
      </div>
    </>
  );
}
