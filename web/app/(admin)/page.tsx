import Link from "next/link";
import { api } from "@/lib/api";
import { inr, monthLabel } from "@/lib/format";

export default async function Dashboard() {
  const d = await api("/v1/dashboard");
  const pools = await api<any[]>("/v1/service-charge/pools");
  const run = d.latest_run;
  const maxHead = Math.max(1, ...d.by_outlet.map((o: any) => o.headcount));
  return (
    <>
      <div className="topbar">
        <div>
          <h1>Dashboard</h1>
          <div className="sub">Headcount, attendance and the latest payroll run across all outlets</div>
        </div>
        <Link className="btn" href="/payroll">
          Run payroll
        </Link>
      </div>

      <div className="kpis">
        <div className="kpi"><b>{d.headcount}</b><span>Active staff</span></div>
        <div className="kpi"><b>{d.outlets}</b><span>Outlets</span></div>
        <div className="kpi"><b>{d.present_today}</b><span>Present today</span></div>
        <div className="kpi"><b>{d.flagged_punches_7d}</b><span>Flagged punches (7 days)</span></div>
      </div>

      <div className="grid2">
        <div className="card">
          <h2>Latest payroll run</h2>
          {run ? (
            <>
              <p style={{ margin: "0 0 12px" }}>
                <Link href={`/payroll/${run.id}`}>
                  <b>{monthLabel(run.period)}</b>
                </Link>{" "}
                <span className={`pill ${run.status}`}>{run.status}</span>
              </p>
              <table>
                <tbody>
                  <tr><td>Employees paid</td><td className="num">{run.totals.employees}</td></tr>
                  <tr><td>Gross earnings</td><td className="num">{inr(run.totals.gross)}</td></tr>
                  <tr><td>Deductions</td><td className="num">{inr(run.totals.deductions)}</td></tr>
                  <tr><td>Net payout</td><td className="num"><b>{inr(run.totals.net)}</b></td></tr>
                  <tr><td>Total employer cost</td><td className="num">{inr(run.totals.employer_cost)}</td></tr>
                </tbody>
              </table>
            </>
          ) : (
            <p className="muted">No payroll run yet.</p>
          )}
        </div>

        <div className="card">
          <h2>Headcount by outlet</h2>
          <table>
            <tbody>
              {d.by_outlet.map((o: any) => (
                <tr key={o.outlet}>
                  <td>{o.outlet}</td>
                  <td style={{ width: "50%" }}>
                    <div className="bar"><i style={{ width: `${(o.headcount / maxHead) * 100}%` }} /></div>
                  </td>
                  <td className="num">{o.headcount}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <h2 style={{ marginTop: 22 }}>Service charge this month</h2>
          <table>
            <tbody>
              {pools.slice(0, 5).map((p: any) => (
                <tr key={p.id}>
                  <td>{p.outlet}</td>
                  <td className="num">{inr(p.distributable)}</td>
                  <td className="num"><span className={`pill ${p.status}`}>{p.status}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </>
  );
}
