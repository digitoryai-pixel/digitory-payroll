import Link from "next/link";
import { redirect } from "next/navigation";
import { revalidatePath } from "next/cache";
import { api, isDemo } from "@/lib/api";
import { inr, monthLabel } from "@/lib/format";

async function createRun(form: FormData) {
  "use server";
  if (isDemo) redirect("/payroll/run-2026-11");
  const run = await api("/v1/payroll-runs", {
    method: "POST",
    body: JSON.stringify({ legal_entity_id: form.get("legal_entity_id"), period: form.get("period") }),
  });
  await api(`/v1/payroll-runs/${run.id}/compute`, { method: "POST" });
  revalidatePath("/payroll");
  redirect(`/payroll/${run.id}`);
}

export default async function Payroll() {
  const [runs, entities] = await Promise.all([api<any[]>("/v1/payroll-runs"), api<any[]>("/v1/legal-entities")]);
  return (
    <>
      <div className="topbar">
        <div>
          <h1>Payroll runs</h1>
          <div className="sub">One run per company (legal entity) per month: compute, review, lock, then pay</div>
        </div>
        <form className="inline" action={createRun}>
          <label>
            Company
            <select name="legal_entity_id" required>
              {entities.map((e) => <option key={e.id} value={e.id}>{e.name}</option>)}
            </select>
          </label>
          <label>Month<input type="month" name="period" required defaultValue="2026-12" /></label>
          <button className="btn">Create &amp; compute</button>
        </form>
      </div>
      <div className="card scroll">
        <table>
          <thead>
            <tr>
              <th>Month</th><th>Company</th><th>Status</th><th className="num">Employees</th>
              <th className="num">Gross</th><th className="num">Net payout</th><th className="num">Employer cost</th>
            </tr>
          </thead>
          <tbody>
            {runs.map((r) => (
              <tr key={r.id}>
                <td className="key"><Link href={`/payroll/${r.id}`}>{monthLabel(r.period)}</Link></td>
                <td>{r.legal_entity}</td>
                <td><span className={`pill ${r.status}`}>{r.status}</span></td>
                <td className="num">{r.totals?.employees ?? "—"}</td>
                <td className="num">{inr(r.totals?.gross)}</td>
                <td className="num"><b>{inr(r.totals?.net)}</b></td>
                <td className="num">{inr(r.totals?.employer_cost)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {runs.length === 0 && <p className="muted">No runs yet. Pick a company and month above.</p>}
      </div>
    </>
  );
}
