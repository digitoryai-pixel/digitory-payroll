import Link from "next/link";
import { api } from "@/lib/api";
import { inr } from "@/lib/format";

export default async function Employees({ searchParams }: { searchParams: Promise<{ q?: string; outlet_id?: string }> }) {
  const sp = await searchParams;
  const qs = new URLSearchParams({ q: sp.q ?? "", outlet_id: sp.outlet_id ?? "" });
  const [emps, outlets] = await Promise.all([api<any[]>(`/v1/employees?${qs}`), api<any[]>("/v1/outlets")]);
  return (
    <>
      <div className="topbar">
        <div>
          <h1>Employees</h1>
          <div className="sub">Staff are created and updated from Digitory backoffice automatically ({emps.length} shown)</div>
        </div>
        <form className="inline">
          <label>
            Search
            <input name="q" defaultValue={sp.q} placeholder="Name or code" />
          </label>
          <label>
            Outlet
            <select name="outlet_id" defaultValue={sp.outlet_id}>
              <option value="">All outlets</option>
              {outlets.map((o) => (
                <option key={o.id} value={o.id}>{o.name}</option>
              ))}
            </select>
          </label>
          <button className="btn secondary">Filter</button>
        </form>
      </div>
      <div className="card scroll">
        <table>
          <thead>
            <tr>
              <th>Code</th><th>Name</th><th>Designation</th><th>Department</th><th>Outlet</th><th>UAN</th>
              <th>Joined</th><th className="num">Monthly gross</th><th>Status</th>
            </tr>
          </thead>
          <tbody>
            {emps.map((e) => (
              <tr key={e.id}>
                <td className="key">{e.code}</td>
                <td><Link href={`/employees/${e.id}`}><b>{e.name}</b></Link></td>
                <td>{e.designation}</td>
                <td>{e.department}</td>
                <td>{e.outlet}</td>
                <td>{e.uan ?? <span className="muted">—</span>}</td>
                <td>{e.doj}</td>
                <td className="num">{e.monthly_gross ? inr(e.monthly_gross) : <span className="muted">not set</span>}</td>
                <td><span className={`pill ${e.status}`}>{e.status}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
