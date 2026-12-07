import { api } from "@/lib/api";

const events = [
  ["outlet.upserted", "Outlet created or edited in backoffice", `{"outlet_id":"dg-o1","name":"Indiranagar","city":"Bengaluru","state_code":"KA","lat":12.9784,"lng":77.6408}`],
  ["staff.upserted", "Staff added or edited (creates the employee; monthly_gross in paise sets a default salary structure)", `{"staff_id":"st-118","outlet_id":"dg-o1","employee_code":"DG118","name":"Ravi Kumar","designation":"Captain","department":"Service","grade":"captain","gender":"M","doj":"2026-12-01","monthly_gross":2400000}`],
  ["staff.exited", "Staff deactivated", `{"staff_id":"st-118","dol":"2027-01-31"}`],
  ["pos.service_charge.daily", "End-of-day service charge per outlet (paise)", `{"outlet_id":"dg-o1","business_date":"2026-12-07","amount":2145000}`],
  ["pos.staff_clock", "Staff POS login/logout, counted as a punch", `{"staff_id":"st-118","outlet_id":"dg-o1","at":"2026-12-07T10:58:00+05:30"}`],
];

export default async function Integration() {
  const me = await api("/v1/me");
  return (
    <>
      <div className="topbar">
        <div>
          <h1>Digitory integration</h1>
          <div className="sub">How Digitory backoffice and POS keep payroll in sync</div>
        </div>
      </div>
      <div className="grid2">
        <div className="card">
          <h2>Connection</h2>
          <table>
            <tbody>
              <tr><td className="muted">Tenant</td><td>{me.name}</td></tr>
              <tr><td className="muted">Digitory account</td><td><code>{me.digitory_account_id ?? "not linked"}</code></td></tr>
              <tr><td className="muted">Webhook URL</td><td><code>POST /v1/integrations/digitory/webhooks</code></td></tr>
              <tr><td className="muted">Headers</td><td><code>X-Digitory-Account</code>, <code>X-Digitory-Signature: sha256=&lt;HMAC&gt;</code></td></tr>
            </tbody>
          </table>
        </div>
        <div className="card">
          <h2>Turning payroll on for a customer</h2>
          <ol style={{ margin: 0, paddingLeft: 18, lineHeight: 1.8 }}>
            <li>Backoffice calls <code>POST /v1/platform/tenants</code> with the account id</li>
            <li>It stores the returned API key and webhook secret against the account</li>
            <li>It replays <code>outlet.upserted</code>, then <code>staff.upserted</code> for current staff</li>
            <li>From then on, POS sends daily service charge and staff clock events</li>
          </ol>
        </div>
      </div>
      <div className="card scroll">
        <h2>Events</h2>
        <table>
          <thead><tr><th>Type</th><th>When</th><th>data</th></tr></thead>
          <tbody>
            {events.map(([t, w, ex]) => (
              <tr key={t}><td className="key"><code>{t}</code></td><td>{w}</td><td><code style={{ fontSize: 11 }}>{ex}</code></td></tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
