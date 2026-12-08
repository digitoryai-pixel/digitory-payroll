import { revalidatePath } from "next/cache";
import { notFound } from "next/navigation";
import { api, isDemo } from "@/lib/api";
import { inr, line, monthLabel, hours } from "@/lib/format";

async function act(form: FormData) {
  "use server";
  const id = String(form.get("id"));
  if (!isDemo) await api(`/v1/payroll-runs/${id}/${form.get("action")}`, { method: "POST" });
  revalidatePath(`/payroll/${id}`);
}

export default async function Run({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const run = await api(`/v1/payroll-runs/${id}`).catch(() => null);
  if (!run) notFound();
  const ps: any[] = run.payslips ?? [];
  const sum = (f: (p: any) => number) => ps.reduce((s, p) => s + f(p), 0);
  const er = (p: any, ...codes: string[]) => codes.reduce((s, c) => s + line(p.employer, c), 0);
  const locked = run.status === "locked" || run.status === "paid";
  const t = run.totals ?? {};

  return (
    <>
      <div className="topbar">
        <div>
          <h1>Payroll — {monthLabel(run.period)}</h1>
          <div className="sub">{run.legal_entity} · <span className={`pill ${run.status}`}>{run.status}</span></div>
        </div>
        <div className="actions">
          <form action={act}>
            <input type="hidden" name="id" value={id} />
            <input type="hidden" name="action" value="compute" />
            <button className="btn secondary" disabled={locked}>Recompute</button>
          </form>
          <form action={act}>
            <input type="hidden" name="id" value={id} />
            <input type="hidden" name="action" value="lock" />
            <button className="btn" disabled={run.status !== "computed"}>Lock run</button>
          </form>
        </div>
      </div>

      <div className="kpis">
        <div className="kpi"><b>{t.employees ?? 0}</b><span>Employees</span></div>
        <div className="kpi"><b>{inr(t.gross)}</b><span>Gross earnings</span></div>
        <div className="kpi"><b>{inr(t.deductions)}</b><span>Deductions</span></div>
        <div className="kpi"><b>{inr(t.net)}</b><span>Net payout</span></div>
        <div className="kpi"><b>{inr(t.employer_cost)}</b><span>Total employer cost</span></div>
      </div>
      {t.skipped?.length > 0 && <div className="err">Skipped: {t.skipped.join("; ")}</div>}

      <div className="grid2">
        <div className="card">
          <h2>Statutory dues this month</h2>
          <table>
            <tbody>
              <tr><td>EPF (employee + employer + EDLI + admin)</td><td className="num">{inr(sum((p) => line(p.deductions, "PF") + er(p, "EPF_ER", "EPS_ER", "EDLI_ER", "PF_ADMIN")))}</td><td className="muted">ECR by 15th</td></tr>
              <tr><td>ESI (0.75% + 3.25%)</td><td className="num">{inr(sum((p) => line(p.deductions, "ESI") + er(p, "ESI_ER")))}</td><td className="muted">by 15th</td></tr>
              <tr><td>Professional tax</td><td className="num">{inr(sum((p) => line(p.deductions, "PT")))}</td><td className="muted">by 20th (KA)</td></tr>
              <tr><td>TDS on salary (s.392)</td><td className="num">{inr(sum((p) => line(p.deductions, "TDS")))}</td><td className="muted">by 7th</td></tr>
              <tr><td>Labour welfare fund</td><td className="num">{inr(sum((p) => line(p.deductions, "LWF") + er(p, "LWF_ER")))}</td><td className="muted">as due</td></tr>
            </tbody>
          </table>
        </div>
        <div className="card">
          <h2>Downloads</h2>
          <div className="actions" style={{ marginBottom: 12 }}>
            <a className="btn secondary" href={`/api/runs/${id}/export/bank`}>Bank transfer CSV</a>
            <a className="btn secondary" href={`/api/runs/${id}/export/ecr`}>EPFO ECR</a>
            <a className="btn secondary" href={`/api/runs/${id}/export/esic`}>ESIC upload</a>
            <a className="btn secondary" href={`/api/runs/${id}/export/journal`}>Accounting journal</a>
          </div>
          <p className="muted">
            The accounting journal goes to Tally through the Digitory accounting connector. Lock the run before paying salaries; after locking, payslips are final and the month&apos;s service-charge pools are marked as paid.
          </p>
        </div>
      </div>

      <div className="card scroll">
        <h2>Payslips</h2>
        <table>
          <thead>
            <tr>
              <th>Code</th><th>Name</th><th>Outlet</th><th className="num">Paid days</th><th className="num">OT</th>
              <th className="num">Service charge</th><th className="num">Gross</th><th className="num">PF</th><th className="num">ESI</th>
              <th className="num">PT</th><th className="num">TDS</th><th className="num">Net</th><th></th>
            </tr>
          </thead>
          <tbody>
            {ps.map((p) => (
              <tr key={p.id}>
                <td className="key">{p.code}</td>
                <td><b>{p.name}</b><div className="muted">{p.designation}</div></td>
                <td>{p.outlet}</td>
                <td className="num">{p.payable_days}{p.lop_days > 0 && <div className="muted">{p.lop_days} LOP</div>}</td>
                <td className="num">{p.ot_minutes ? hours(p.ot_minutes) : "—"}</td>
                <td className="num">{inr(line(p.earnings, "SVC"))}</td>
                <td className="num">{inr(p.gross)}</td>
                <td className="num">{inr(line(p.deductions, "PF"))}</td>
                <td className="num">{inr(line(p.deductions, "ESI"))}</td>
                <td className="num">{inr(line(p.deductions, "PT"))}</td>
                <td className="num">{inr(line(p.deductions, "TDS"))}</td>
                <td className="num"><b>{inr(p.net)}</b></td>
                <td><a className="muted" href={`/api/payslips/${p.id}`} target="_blank">Payslip</a></td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr>
              <td colSpan={5}>Total</td>
              <td className="num">{inr(sum((p) => line(p.earnings, "SVC")))}</td>
              <td className="num">{inr(sum((p) => p.gross))}</td>
              <td className="num">{inr(sum((p) => line(p.deductions, "PF")))}</td>
              <td className="num">{inr(sum((p) => line(p.deductions, "ESI")))}</td>
              <td className="num">{inr(sum((p) => line(p.deductions, "PT")))}</td>
              <td className="num">{inr(sum((p) => line(p.deductions, "TDS")))}</td>
              <td className="num">{inr(sum((p) => p.net))}</td>
              <td></td>
            </tr>
          </tfoot>
        </table>
      </div>
    </>
  );
}
