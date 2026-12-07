import { raw } from "@/lib/api";

const names: Record<string, [string, string]> = {
  bank: ["Bank_Transfer.csv", "text/csv"],
  ecr: ["ECR.txt", "text/plain"],
  esic: ["ESIC.csv", "text/csv"],
  journal: ["Payroll_Journal.json", "application/json"],
};

// Proxies export downloads so the tenant API key stays on the server.
export async function GET(_: Request, { params }: { params: Promise<{ id: string; kind: string }> }) {
  const { id, kind } = await params;
  if (!names[kind]) return new Response("unknown export", { status: 400 });
  const res = await raw(`/v1/payroll-runs/${id}/exports/${kind}`);
  const [name, type] = names[kind];
  return new Response(await res.text(), {
    status: res.status,
    headers: {
      "content-type": type,
      "content-disposition": res.headers.get("content-disposition") ?? `attachment; filename="${name}"`,
    },
  });
}
