import "server-only";
import { demo } from "./demo";

// Server-side client for the payroll API. The tenant API key never reaches the
// browser. With no PAYROLL_API_URL set, the UI runs on demo data so it can be
// previewed (and embedded in Digitory backoffice) before the API is deployed.
const BASE = process.env.PAYROLL_API_URL;
const KEY = process.env.PAYROLL_API_KEY ?? "";

export const isDemo = !BASE;

export async function api<T = any>(path: string, init?: RequestInit): Promise<T> {
  if (!BASE) return demo(path, init) as T;
  const res = await fetch(BASE + path, {
    ...init,
    cache: "no-store",
    headers: { Authorization: `Bearer ${KEY}`, "Content-Type": "application/json", ...(init?.headers ?? {}) },
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error ?? `${res.status} ${res.statusText}`);
  }
  const ct = res.headers.get("content-type") ?? "";
  return (ct.includes("json") ? res.json() : res.text()) as Promise<T>;
}

export async function raw(path: string): Promise<Response> {
  if (!BASE) {
    const body = demo(path) as string;
    const html = path.endsWith("/html");
    return new Response(body, { headers: { "content-type": html ? "text/html; charset=utf-8" : "text/plain" } });
  }
  return fetch(BASE + path, { cache: "no-store", headers: { Authorization: `Bearer ${KEY}` } });
}

// Kiosk calls authenticate with the tablet's own device token (outlet-scoped),
// never the tenant API key.
export async function kiosk(path: string, token: string, body?: unknown): Promise<Response> {
  if (!BASE) {
    const { demoKiosk } = await import("./demo");
    return Response.json(demoKiosk(path, body));
  }
  return fetch(BASE + path, {
    method: body === undefined ? "GET" : "POST",
    cache: "no-store",
    headers: { "X-Kiosk-Token": token, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}
