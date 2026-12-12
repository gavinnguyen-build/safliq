export const API_URL = process.env.NEXT_PUBLIC_API_URL ?? "http://127.0.0.1:8080";

export type PricePoint = { t: number; price: number };
export type PriceStatus = {
  pythPrice: number;
  pythTime: number;
  shock: { pct: number; until: string };
  shockActive: boolean;
  history: PricePoint[];
  lastError?: string;
};

export type VenuePosition = {
  venue: "jupiter" | "phoenix";
  market: string;
  id: string;
  side: "long" | "short";
  sizeUsd: number;
  collateralUsd: number;
  leverage: number;
  entry: number;
  mark?: number;
  liquidation: number;
};

export type ActivityEvent = {
  sig: string;
  slot: number;
  time: number;
  kind: "deposit" | "withdraw" | "buy" | "payout";
  wallet: string;
  usdc: number;
  shares?: number;
  coverId?: number;
  strike?: number;
  direction?: number;
  coverage?: number;
  feeBps?: number;
  price?: number;
};
export type Activity = {
  events: ActivityEvent[];
  summary: { deposited: number; withdrawn: number; premiumsPaid: number; payoutsReceived: number };
};

export type CoverRow = {
  address: string;
  id: number;
  owner: string;
  strike: number;
  direction: number;
  coverage: number;
  premium: number;
  spotAtPurchase: number;
  createdAt: number;
  expiresAt: number;
  status: number;
};

async function get<T>(path: string): Promise<T> {
  const res = await fetch(API_URL + path, { cache: "no-store" });
  if (!res.ok) throw new Error(`${path}: HTTP ${res.status}`);
  return res.json();
}

export const api = {
  price: () => get<PriceStatus>("/api/price"),
  covers: (owner?: string) => get<CoverRow[]>("/api/covers" + (owner ? `?owner=${owner}` : "")),
  positions: (wallet: string) => get<{ wallet: string; positions: VenuePosition[]; errors?: Record<string, string> }>(`/api/positions?wallet=${wallet}`),
  activity: (wallet: string) => get<Activity>(`/api/activity?wallet=${wallet}`),
  health: () => get<{ ok: boolean; demoMode: boolean; demoNeedsToken?: boolean }>("/api/health"),
  shock: async (pct: number, seconds = 90) => {
    // Only set NEXT_PUBLIC_DEMO_TOKEN in a local .env: anything NEXT_PUBLIC_ ships to the browser.
    const token = process.env.NEXT_PUBLIC_DEMO_TOKEN;
    const res = await fetch(`${API_URL}/api/demo/shock?pct=${pct}&seconds=${seconds}`, {
      method: "POST",
      headers: token ? { "X-Demo-Token": token } : undefined,
    });
    if (!res.ok) throw new Error(await res.text());
  },
};
