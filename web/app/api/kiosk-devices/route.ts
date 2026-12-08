import { api } from "@/lib/api";

export async function POST(req: Request) {
  try {
    return Response.json(await api("/v1/kiosk-devices", { method: "POST", body: JSON.stringify(await req.json()) }));
  } catch (e: any) {
    return Response.json({ error: e.message }, { status: 400 });
  }
}
