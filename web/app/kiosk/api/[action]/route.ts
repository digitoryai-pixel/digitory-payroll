import { kiosk } from "@/lib/api";

// Thin proxy: the tablet sends its device token; we forward it to the payroll API.
const allowed: Record<string, "GET" | "POST"> = { hello: "GET", challenge: "POST", punch: "POST" };

async function handle(req: Request, { params }: { params: Promise<{ action: string }> }) {
  const { action } = await params;
  if (!allowed[action] || allowed[action] !== req.method) return Response.json({ error: "not found" }, { status: 404 });
  const token = req.headers.get("x-kiosk-token") ?? "";
  const body = req.method === "POST" ? await req.json().catch(() => ({})) : undefined;
  const res = await kiosk(`/v1/kiosk/${action}`, token, body);
  return new Response(await res.text(), { status: res.status, headers: { "content-type": "application/json" } });
}

export { handle as GET, handle as POST };
