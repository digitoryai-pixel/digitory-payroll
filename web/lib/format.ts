// Money is paise everywhere in the API.
const fmt = new Intl.NumberFormat("en-IN", { style: "currency", currency: "INR", maximumFractionDigits: 0 });
const fmt2 = new Intl.NumberFormat("en-IN", { style: "currency", currency: "INR", minimumFractionDigits: 2 });

export const inr = (paise: number | null | undefined) => fmt.format((paise ?? 0) / 100);
export const inr2 = (paise: number | null | undefined) => fmt2.format((paise ?? 0) / 100);

export const monthLabel = (period: string) =>
  new Date(period.slice(0, 7) + "-01T00:00:00Z").toLocaleDateString("en-IN", { month: "long", year: "numeric", timeZone: "UTC" });

export const hours = (min: number) => `${Math.floor(min / 60)}h ${String(min % 60).padStart(2, "0")}m`;

export const line = (lines: { code: string; amount: number }[] | undefined, code: string) =>
  lines?.find((l) => l.code === code)?.amount ?? 0;

export const monthShort = (period: string) =>
  new Date(period.slice(0, 7) + "-01T00:00:00Z").toLocaleDateString("en-IN", { month: "short", year: "numeric", timeZone: "UTC" });
