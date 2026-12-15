// Types and fetchers for the Safliq market API (backend/api). Every number
// the API returns carries its source and fetch time (CLAUDE.md invariant 5).
// Empty NEXT_PUBLIC_API_URL means "same origin" (the VPS deploy: Caddy routes /api/* to the API).
export const API_URL = process.env.NEXT_PUBLIC_API_URL || (typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:8080");

export type Num = { value: number; source: string; as_of: string };

export type Card = {
  address: string;
  name: string;
  token: string;
  token_mint: string;
  status: "Protectable" | "Not worth LPing" | "Cover unavailable" | "Cover paused" | "Blocked" | "Error";
  tier?: string;
  cover_tenor?: string;
  coverage_cap_usd?: number;
  cover_paused?: string;
  devnet_enabled?: boolean;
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

export type Tab = "all" | "protectable" | "notworth" | "blocked" | "hot" | "devnet";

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

export async function fetchPools(tab: Tab, q: string, offset: number, limit: number, signal?: AbortSignal): Promise<PoolsPage> {
  const u = new URL("/api/pools", API_URL);
  u.searchParams.set("tab", tab);
  u.searchParams.set("offset", String(offset));
  u.searchParams.set("limit", String(limit));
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

// ---------------------------------------------------------------- v3 API

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const r = await fetch(API_URL + path, { cache: "no-store", ...init });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error ?? `${path}: HTTP ${r.status}`);
  return body as T;
}

export type TierDecision = { tenor: string; tenor_sec?: number; test_pools?: number; loss_ratio?: number; coverage_cap_usd?: number };

export type Config = {
  tenor_by_tier: Record<string, TierDecision>;
  experimental: boolean;
  split: string;
  deployment?: import("./tx").Deployment & { cluster: string; lookup_table?: string; staged_at?: string };
  deployment_error?: string;
  replay?: { pool: string; name: string; start: string; end: string; source: string; note: string; started: boolean; started_at?: string; replay_now?: string; ends_at?: string };
};

export type Cover = {
  c: number; v0: number; coverage: number; el_cell: number; p_loss_cell: number; cell_level: string; cell_windows: number;
  k: number; el: number; expected_payout: number; gross_premium: number; subsidy: number; premium: number; floor_applied: boolean; app_fee: number;
};

export type Plan = {
  v0_usd: number; swap_usd: number; range_lower: number; range_upper: number; bins: number; v_curve: number[];
  cell_level?: string; cell_windows?: number; k?: number; cover?: Cover; why?: string;
  in_range: number; expected_fees_per_tenor: number; fee_apr: number; headline_apr: number; safliq_swap_fee_usd: number;
  entry_cost: number; premium_apr: number; entry_cost_apr: number; net_apr_after_cover: number; earn_per_day_usd: number;
  scenarios: { move: number; loss_usd: number; payout_usd: number; net_loss_usd: number }[];
};

export type Eval = {
  status: string; reasons?: string[]; tier?: string; tenor?: string; tenor_sec?: number; coverage_cap_usd?: number;
  cover_paused?: string; warnings?: string[]; plan?: Plan;
};

export type BuyCoverArgs = import("./tx").BuyCoverArgs;

export type PlanResp = {
  pool: string; name: string; token: string; token_mint?: string; eval: Eval; numbers: Record<string, Num>; candles: { source: string; as_of: string };
  experimental: boolean; devnet_enabled: boolean; rake_error?: string; cover_error?: string;
  devnet_market?: { symbol: string; market: string; lb_pair: string; test_mint: string; decimals: number };
  swap_usdc?: number; safliq_swap_fee_usdc?: number; quote_id?: string; quote_valid_s?: number; buy_cover?: BuyCoverArgs; quoter?: string;
};

export type Round = {
  Address: string; TokenMint: string; OpenTS: number; LockTS: number; CloseTS: number; Edges: number[]; Totals: number[]; Counts: number[];
  Status: number; Price: number; PricePostedAt: number; Winner: number; Losing: number; Winning: number; Rake: number; Owed: number; Paid: number; Claims: number;
};
export type Bet = { Address: string; Owner: string; Round: string; Range: number; Amount: number; Claimed: boolean; Bot: boolean };
export type Settlement = { price_usd: number; dead: boolean; source: string; sources_checked?: string[]; evidence?: string; as_of: string; [k: string]: unknown };
export type RoundMeta = { round: string; mint: string; symbol: string; open_ts: number; p_ref_usd: number; sigma_15m: number; edges_usd: number[]; range_source: string; range_as_of: string; settlement?: Settlement; kind?: "core" | "new"; supply?: Num };
export type PredictToken = { price?: number; close_60m?: number[]; last_ts?: number; change_24h?: number; source?: string; as_of?: string; error?: string; kind?: "core" | "new"; mint?: string; supply?: Num };
// New-token Predict check (backend market.TokenCheck).
export type TokenCheck = {
  mint: string; symbol: string; name: string; eligible: boolean; reasons?: string[]; blocks?: { code: string; reason: string; source: string }[];
  market_cap_usd?: Num; market_cap_kind?: string; volume_24h_usd?: Num; age_hours?: Num; price_usd?: Num; supply?: Num; mint_authority: boolean;
  ref_pool?: string; thresholds: Record<string, number>; as_of: string;
};
export type StageJob = { pool: string; name?: string; state: "none" | "running" | "done" | "error"; started?: string; finished?: string; error?: string; log_tail?: string };
export type NewToken = { mint: string; symbol: string; added_at: string; added_by: string; check: TokenCheck };
export type RoundRow = { round: Round; meta?: RoundMeta; total: number; implied: number[]; bot_stake: number[]; my_bets?: Bet[]; source: string };

export type CoverAcc = {
  Address: string; ID: number; Owner: string; Market: string; Position: string; EntryPrice: number; CBps: number; V0: number; Coverage: number;
  Curve: number[]; Premium: number; Subsidy: number; TenorSecs: number; ExpiryTS: number; CreatedAt: number; Status: number; Payout: number;
};
export type PositionRow = { cover: CoverAcc; market: { mirrors: string; mainnet_pool: string; mainnet_mint?: string; test_mint: string; lb_pair: string }; settlement?: Settlement; current_payout_usdc?: Num; current_price_usd?: Num; series?: { from: number; to: number; close: number[]; source: string; as_of: string } };

export type VaultResp = Record<string, Num> & {
  covers: number; coverage_ratio: number | null; capacity_per_day: number; bootstrap_allowance_per_day: number; expected_payout_open: number;
  days_since_launch: number; average_window_days: number; staged_at: string; lock_cap_share: number; per_market_cap_bps: number;
  daily: { day: string; premiums: number; rake: number; payouts: number }[]; exposure: Record<string, number>; share_price: number | null;
};

export const v3 = {
  config: () => call<Config>("/api/config"),
  plan: (pool: string, amount: number, c_bps: number, hold_days = 7) =>
    call<PlanResp>("/api/plan", { method: "POST", body: JSON.stringify({ pool, amount, c_bps, hold_days }) }),
  submit: (quote_id: string, tx: string) => call<{ signature: string }>("/api/submit", { method: "POST", body: JSON.stringify({ quote_id, tx }) }),
  rounds: (owner?: string) => call<{ rounds: RoundRow[]; tokens?: Record<string, PredictToken>; new_tokens?: NewToken[] | null; as_of: string; keeper_last_tick?: string; keeper_error?: string }>("/api/rounds?limit=120" + (owner ? `&owner=${owner}` : "")),
  predictCheck: (q: string) => call<{ check: TokenCheck; in_play: boolean; slot_free?: boolean; symbol?: string }>(`/api/predict/check?q=${encodeURIComponent(q)}`),
  replayRestart: () => call<unknown>("/api/demo/replay", { method: "POST" }),
  predictAdd: (mint: string) => call<{ check: TokenCheck; added: boolean }>("/api/predict/add", { method: "POST", body: JSON.stringify({ mint }) }),
  lpEnable: (pool: string) => call<StageJob>("/api/lp/enable", { method: "POST", body: JSON.stringify({ pool }) }),
  lpEnableStatus: (pool: string) => call<StageJob>(`/api/lp/enable?pool=${pool}`),
  positions: (owner: string) => call<{ covers: PositionRow[] | null; as_of: string; price_error?: string }>(`/api/positions?owner=${owner}`),
  vault: () => call<VaultResp>("/api/vault"),
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  calibration: () => call<any>("/api/calibration"),
};

export const fmtUsd = (v: number, d = 2) => (v < 0 ? "−" : "") + "$" + Math.abs(v).toLocaleString("en-US", { minimumFractionDigits: d, maximumFractionDigits: d });
// Compact USD for market caps: $1.12M, $673K.
export const fmtCap = (v: number) => "$" + (v >= 1e9 ? (v / 1e9).toFixed(2) + "B" : v >= 1e6 ? (v / 1e6).toFixed(v >= 1e7 ? 1 : 2) + "M" : v >= 1e3 ? (v / 1e3).toFixed(0) + "K" : v.toFixed(0));
export const fmtPct = (v: number, d = 1) => (v < 0 ? "−" : "") + Math.abs(v * 100).toFixed(d) + "%";
export const fmtPx = (v: number) => (v >= 1000 ? v.toLocaleString("en-US", { maximumFractionDigits: 0 }) : v >= 1 ? v.toFixed(3) : v.toPrecision(4));
export const usdc = (micro: number) => micro / 1e6;
export const ROUND_STATUS = ["Open", "Settled", "No winner (refund)", "Void (refund)"];
export const COVER_STATUS = ["Active", "Paid", "Expired", "Void"];
