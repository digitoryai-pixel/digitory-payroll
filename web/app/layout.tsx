import "./globals.css";
import type { Metadata } from "next";
import Nav from "./nav";
import { api, isDemo } from "@/lib/api";

export const metadata: Metadata = { title: "Digitory Payroll", icons: { icon: "/icon.png" } };
export const dynamic = "force-dynamic";

export default async function RootLayout({ children }: { children: React.ReactNode }) {
  const me = await api<{ name: string }>("/v1/me").catch(() => ({ name: "—" }));
  return (
    <html lang="en">
      <head>
        <link rel="preconnect" href="https://fonts.googleapis.com" />
        <link href="https://fonts.googleapis.com/css2?family=Poppins:wght@400;600&display=swap" rel="stylesheet" />
      </head>
      <body>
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
      </body>
    </html>
  );
}
