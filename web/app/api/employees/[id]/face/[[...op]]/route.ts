import { api } from "@/lib/api";

// Server-side proxy for face consent / enrolment so the tenant key stays here.
type Ctx = { params: Promise<{ id: string; op?: string[] }> };

async function forward(method: string, path: string, body?: unknown) {
  try {
    const out = await api(path, { method, body: body === undefined ? undefined : JSON.stringify(body) });
    return Response.json(out);
  } catch (e: any) {
    return Response.json({ error: e.message }, { status: 400 });
  }
}

export async function GET(_: Request, { params }: Ctx) {
  const { id } = await params;
  return forward("GET", `/v1/employees/${id}/face`);
}

export async function DELETE(_: Request, { params }: Ctx) {
  const { id } = await params;
  return forward("DELETE", `/v1/employees/${id}/face`);
}

export async function POST(req: Request, { params }: Ctx) {
  const { id, op } = await params;
  const action = op?.[0];
  if (action !== "consent" && action !== "enroll") return Response.json({ error: "not found" }, { status: 404 });
  return forward("POST", `/v1/employees/${id}/face/${action}`, await req.json());
}
