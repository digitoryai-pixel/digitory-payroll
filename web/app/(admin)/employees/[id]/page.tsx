import { notFound } from "next/navigation";
import { api } from "@/lib/api";
import { inr } from "@/lib/format";
import FaceEnrol from "./face-enrol";

export default async function Employee({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const e = await api(`/v1/employees/${id}`).catch(() => null);
  if (!e) notFound();
  const [structures, faceSt] = await Promise.all([
    api<any[]>(`/v1/employees/${id}/salary-structures`),
    api(`/v1/employees/${id}/face`).catch(() => null),
  ]);
  const cur = structures[0];
  const total = cur ? cur.components.reduce((s: number, c: any) => s + c.monthly, 0) : 0;
  const wages = cur ? cur.components.filter((c: any) => c.is_wage).reduce((s: number, c: any) => s + c.monthly, 0) : 0;
  const rows: [string, any][] = [
    ["Code", e.code], ["Outlet", e.outlet], ["Designation", e.designation], ["Department", e.department],
    ["Grade (service charge)", e.grade], ["Date of joining", e.doj], ["UAN", e.uan], ["ESI IP no.", e.esi_ip_number],
    ["Bank", e.bank_account ? `••••${String(e.bank_account).slice(-4)} · ${e.bank_ifsc}` : null], ["Tax regime", e.tax_regime],
    ["PF / ESI", `${e.pf_applicable ? "PF" : "No PF"} · ${e.esi_applicable ? "ESI" : "No ESI"}`],
    ["Digitory staff id", e.digitory_staff_id],
  ];
  return (
    <>
      <div className="topbar">
        <div>
          <h1>{e.name}</h1>
          <div className="sub">{e.designation} · {e.outlet}</div>
        </div>
        <span className={`pill ${e.status}`}>{e.status}</span>
      </div>
      <div className="grid2">
        <div className="card">
          <h2>Profile</h2>
          <table>
            <tbody>
              {rows.map(([k, v]) => (
                <tr key={k}><td className="muted" style={{ width: "40%" }}>{k}</td><td>{v ?? <span className="muted">—</span>}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="card">
          <h2>Salary structure {cur && <span className="muted">(from {cur.effective_from})</span>}</h2>
          {cur ? (
            <>
              <table>
                <thead><tr><th>Component</th><th>Counts as wages</th><th className="num">Monthly</th></tr></thead>
                <tbody>
                  {cur.components.map((c: any) => (
                    <tr key={c.code}><td>{c.name}</td><td>{c.is_wage ? "Yes" : "—"}</td><td className="num">{inr(c.monthly)}</td></tr>
                  ))}
                </tbody>
                <tfoot><tr><td colSpan={2}>Monthly gross</td><td className="num">{inr(total)}</td></tr></tfoot>
              </table>
              <p className="muted" style={{ marginTop: 12 }}>
                Wages under the Code on Wages: {inr(wages)} ({Math.round((wages / total) * 100)}% of pay).{" "}
                {wages * 2 >= total
                  ? "Meets the 50% rule."
                  : "Below 50%: PF and gratuity are calculated on 50% of pay instead."}
              </p>
            </>
          ) : (
            <p className="muted">No salary structure yet. Post one to /v1/employees/{id}/salary-structures, or send monthly_gross in the Digitory staff.upserted event.</p>
          )}
        </div>
      </div>
      <div className="grid2">
        <FaceEnrol id={id} name={e.name} initial={faceSt} />
      </div>
    </>
  );
}
