import { raw } from "@/lib/api";

export async function GET(_: Request, { params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const res = await raw(`/v1/payslips/${id}/html`);
  return new Response(await res.text(), { status: res.status, headers: { "content-type": "text/html; charset=utf-8" } });
}
