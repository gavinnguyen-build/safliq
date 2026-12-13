// Types and fetchers for the Safliq market API (backend/api). Every number
// the API returns carries its source and fetch time (CLAUDE.md invariant 5).
export const API_URL = process.env.NEXT_PUBLIC_API_URL ?? "http://127.0.0.1:8080";

export type Num = { value: number; source: string; as_of: string };

export type Card = {
  address: string;
  name: string;
  token: string;
  token_mint: string;
  status: "Protectable" | "Not worth LPing" | "Cover unavailable" | "Blocked" | "Error";
  reasons?: string[];
  warnings?: string[];
  age_hours: Num;
  tvl_usd?: Num;
  volume_24h_usd?: Num;
  fee_rate?: Num;
  fee_apr?: Num;
  net_apr_after_cover?: Record<string, Num>;
  earn_per_day_1000_x30?: Num;
  heat: number;
  hot: boolean;
  sparkline_24h?: number[];
  sparkline_source?: Num;
};

export type Tab = "all" | "protectable" | "notworth" | "blocked" | "hot";

export type PoolsPage = {
  pools: Card[];
  total: number;
  page: number;
  per_page: number;
  counts: Record<string, number>;
  scanned_at: string;
  assumptions: { amount_usd: number; term_hours: number; hold_days: number };
  stale_error?: string;
};

export async function fetchPools(tab: Tab, q: string, page: number, signal?: AbortSignal): Promise<PoolsPage> {
  const u = new URL("/api/pools", API_URL);
  u.searchParams.set("tab", tab);
  u.searchParams.set("page", String(page));
  if (q) u.searchParams.set("q", q);
  const r = await fetch(u, { signal, cache: "no-store" });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error ?? `API ${r.status}`);
  return body as PoolsPage;
}

/** "source · as of" line for a title attribute. */
export function prov(n?: Num): string {
  if (!n) return "";
  return `${n.source}\nas of ${new Date(n.as_of).toLocaleString()}`;
}
