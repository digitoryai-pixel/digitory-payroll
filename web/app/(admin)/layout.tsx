import Nav from "./nav";
import { api, isDemo } from "@/lib/api";

export const dynamic = "force-dynamic";

export default async function AdminLayout({ children }: { children: React.ReactNode }) {
  const me = await api<{ name: string }>("/v1/me").catch(() => ({ name: "—" }));
  return (
    <div className="shell">
      <aside className="side">
        <div className="logo">
          <img src="/lockup_white_text.png" alt="Digitory" />
          <span>Payroll &amp; Attendance</span>
        </div>
        <Nav />
        <div className="tenant">
          Signed in to
          <b>{me.name}</b>
        </div>
      </aside>
      <main>
        {isDemo && (
          <div className="demo">
            Demo mode: showing November 2026 sample data calculated by the payroll engine. Set <code>PAYROLL_API_URL</code> and{" "}
            <code>PAYROLL_API_KEY</code> to connect a live tenant.
          </div>
        )}
        {children}
      </main>
    </div>
  );
}
