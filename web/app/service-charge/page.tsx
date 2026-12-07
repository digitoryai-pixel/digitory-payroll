import { revalidatePath } from "next/cache";
import { api, isDemo } from "@/lib/api";
import { inr, monthLabel, monthShort } from "@/lib/format";

async function distribute(form: FormData) {
  "use server";
  if (!isDemo)
    await api("/v1/service-charge/pools", {
      method: "POST",
      body: JSON.stringify({
        outlet_id: form.get("outlet_id"),
        period: form.get("period"),
        retention_bps: Math.round(Number(form.get("retention_pct") ?? 0) * 100),
        method: form.get("method"),
      }),
    });
  revalidatePath("/service-charge");
}

export default async function ServiceCharge({ searchParams }: { searchParams: Promise<{ pool?: string }> }) {
  const sp = await searchParams;
  const [pools, outlets, points] = await Promise.all([
    api<any[]>("/v1/service-charge/pools"),
    api<any[]>("/v1/outlets"),
    api<any[]>("/v1/service-charge/grade-points"),
  ]);
  const sel = pools.find((p) => p.id === sp.pool) ?? pools[0];
  const detail = sel?.allocations ? sel : null;

  return (
    <>
      <div className="topbar">
        <div>
          <h1>Service charge</h1>
          <div className="sub">Collected at the Digitory POS every day, shared with staff by grade points × days present</div>
        </div>
        <form className="inline" action={distribute}>
          <label>
            Outlet
            <select name="outlet_id">{outlets.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</select>
          </label>
          <label>Month<input type="month" name="period" defaultValue="2026-11" /></label>
          <label>House share %<input type="number" name="retention_pct" defaultValue={10} min={0} max={100} step={0.5} style={{ minWidth: 90 }} /></label>
          <label>
            Method
            <select name="method"><option value="points">Grade points</option><option value="equal_per_day">Equal per day</option></select>
          </label>
          <button className="btn">Distribute</button>
        </form>
      </div>

      <div className="grid2" style={{ gridTemplateColumns: "3fr 2fr" }}>
        <div className="card scroll">
          <h2>Pools</h2>
          <table>
            <thead>
              <tr><th>Outlet</th><th>Month</th><th className="num">POS collected</th><th className="num">House</th><th className="num">To staff</th><th className="num">Staff</th><th>Status</th></tr>
            </thead>
            <tbody>
              {pools.map((p) => (
                <tr key={p.id}>
                  <td><a href={`?pool=${p.id}`}><b>{p.outlet}</b></a></td>
                  <td style={{ whiteSpace: "nowrap" }}>{monthShort(p.period)}</td>
                  <td className="num">{inr(p.pos_collected ?? p.gross_amount)}</td>
                  <td className="num">{p.retention_bps / 100}%</td>
                  <td className="num"><b>{inr(p.distributable)}</b></td>
                  <td className="num">{p.staff}</td>
                  <td><span className={`pill ${p.status}`}>{p.status}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="card">
          <h2>Grade points</h2>
          <table>
            <thead><tr><th>Grade</th><th className="num">Points per day</th></tr></thead>
            <tbody>
              {points.map((g) => (
                <tr key={g.grade}><td>{g.grade.replace("_", " ")}</td><td className="num">{g.points}</td></tr>
              ))}
            </tbody>
          </table>
          <p className="muted" style={{ marginTop: 10 }}>Grades with 0 points (for example managers) don&apos;t take a share. Edit them with PUT /v1/service-charge/grade-points.</p>
        </div>
      </div>

      {detail && (
        <div className="card scroll">
          <h2>{detail.outlet} — {monthLabel(detail.period)} split</h2>
          <table>
            <thead><tr><th>Code</th><th>Name</th><th>Grade</th><th className="num">Days present</th><th className="num">Points</th><th className="num">Share</th></tr></thead>
            <tbody>
              {detail.allocations.map((a: any) => (
                <tr key={a.employee_id}>
                  <td className="key">{a.code}</td><td>{a.name}</td><td>{a.grade}</td>
                  <td className="num">{a.days_present}</td><td className="num">{a.points}</td><td className="num"><b>{inr(a.amount)}</b></td>
                </tr>
              ))}
            </tbody>
            <tfoot>
              <tr><td colSpan={5}>Distributed</td><td className="num">{inr(detail.allocations.reduce((s: number, a: any) => s + a.amount, 0))}</td></tr>
            </tfoot>
          </table>
        </div>
      )}
    </>
  );
}
