"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { fetchPools, prov, type Card, type PoolsPage, type Tab } from "@/lib/safliq";
import { PageHead, useApp } from "./Shell";

const TABS: { id: Tab; label: string; count: string }[] = [
  { id: "all", label: "All", count: "" },
  { id: "protectable", label: "Protectable", count: "Protectable" },
  { id: "notworth", label: "Not worth LPing", count: "Not worth LPing" },
  { id: "blocked", label: "Blocked", count: "Blocked" },
  { id: "hot", label: "Hot", count: "Hot" },
];

// Rug flags as the API names them, shown as warnings (they carry no
// surcharge: SPEC 6.3, unobservable historically).
const FLAG_LABEL: Record<string, string> = {
  mint_authority_set: "Mint open",
  "mint authority set": "Mint open",
  top10_over_50: "Top 10 hold > 50%",
  "top 10 holders over 50% (or unknown)": "Top 10 hold > 50%",
  top10_over_70: "Top 10 hold > 70%",
  net_selling_1h: "Net selling",
  "1h net selling": "Net selling",
  no_cohort_windows: "No history",
};
const TIER_COLOR: Record<string, string> = { Core: "#7EF0BE", Established: "#C9BEFF", Emerging: "#FFC29E", New: "#FF9EAD" };
const shortFlag = (f: string) => FLAG_LABEL[f] ?? (f.length > 22 ? f.slice(0, 21) + "…" : f);

function Fire({ size = 14 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="#FF9F5A" aria-hidden="true">
      <path d="M12 2c.6 3.4 3 5.2 4.6 7.4A7.5 7.5 0 1 1 5.3 13c.4-2 1.6-3.4 2.9-4.5.1 1.7.8 3 2.1 3.8C10.1 8.4 10.9 4.9 12 2z" />
    </svg>
  );
}

function usd(v: number): string {
  if (v >= 1e6) return "$" + (v / 1e6).toFixed(1) + "M";
  if (v >= 1e3) return "$" + (v / 1e3).toFixed(0) + "k";
  return "$" + v.toFixed(0);
}

function age(h: number): string {
  if (h < 24) return Math.max(1, Math.round(h)) + "h";
  return Math.round(h / 24) + "d";
}

function pairParts(name: string): [string, string] {
  const [a, b] = name.split("/").map((s) => s.trim());
  return [a ?? name, b ?? ""];
}

function hue(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return h;
}

function Spark({ c, kind }: { c: Card; kind: string }) {
  const pts = c.sparkline_24h ?? [];
  if (pts.length < 2) {
    return <div className="sf-spark"><div className="none">No 24h candles</div></div>;
  }
  const lo = Math.min(...pts), hi = Math.max(...pts);
  const Y = (x: number) => 66 - ((x - lo) / (hi - lo || 1)) * 58;
  const path = pts.map((x, i) => (i ? "L" : "M") + ((i / (pts.length - 1)) * 300).toFixed(1) + " " + Y(x).toFixed(1)).join(" ");
  const chg = pts[pts.length - 1] / pts[0] - 1;
  const line = kind === "blocked" || kind === "na" ? "#5A5470" : kind === "bad" || kind === "paused" ? "#FF8A9B" : "#A897FF";
  const gid = "g" + c.address.slice(0, 8);
  return (
    <div className="sf-spark" title={prov(c.sparkline_source)}>
      <svg viewBox="0 0 300 72" preserveAspectRatio="none" role="img" aria-label={`${c.name} price over 24 hours`}>
        <defs>
          <linearGradient id={gid} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor={line} stopOpacity=".3" />
            <stop offset="1" stopColor={line} stopOpacity="0" />
          </linearGradient>
        </defs>
        <path d={path + " L300 72 L0 72 Z"} fill={`url(#${gid})`} />
        <path d={path} fill="none" stroke={line} strokeWidth="2" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
      </svg>
      <span className="chg" style={{ color: chg >= 0 ? "#7EF0BE" : "#FF9EAD" }}>
        {(chg >= 0 ? "+" : "−") + Math.abs(chg * 100).toFixed(1)}% 24h
      </span>
    </div>
  );
}

function earnTitle(c: Card): string {
  const parts = [`After cover at c = 30%${c.cover_tenor ? ` (${c.cover_tenor} tenor)` : ""}`];
  const apr = c.net_apr_after_cover?.["30"];
  if (apr) parts.push(`net APR ${(apr.value * 100).toFixed(0)}%`);
  if (c.fee_apr) parts.push(`fee APR ${(c.fee_apr.value * 100).toFixed(0)}%`);
  if (c.fee_rate) parts.push(`pool fee ${(c.fee_rate.value * 100).toFixed(2)}%`);
  return parts.join(" · ") + (c.earn_per_day_1000_x30 ? " — " + prov(c.earn_per_day_1000_x30) : "");
}

function PoolCard({ c }: { c: Card }) {
  const [a, b] = pairParts(c.name);
  const kind = c.status === "Protectable" ? "ok" : c.status === "Not worth LPing" ? "bad" : c.status === "Cover paused" ? "paused" : c.status === "Blocked" ? "blocked" : "na";
  const canPlan = c.status !== "Blocked" && c.status !== "Error";
  const earn = c.earn_per_day_1000_x30;
  const h = hue(a);
  const grad = kind === "blocked" ? "linear-gradient(135deg,#5A5470,#3A3450)" : `linear-gradient(135deg,hsl(${h} 90% 80%),hsl(${(h + 40) % 360} 75% 60%))`;
  const flags = c.warnings ?? [];
  const reason = (c.reasons ?? []).join("; ");
  return (
    <article className="sf-card">
      <div className="sf-card-top">
        <div className="sf-pair">
          <span className="sf-coins">
            <span className="a" style={{ background: grad }}>{a.slice(0, 1)}</span>
            <span className="b" style={{ background: b === "USDC" ? "#2775CA" : b === "SOL" ? "#14F195" : "#3A3450", color: b === "SOL" ? "#0B0712" : "#fff" }}>
              {b === "USDC" ? "$" : b.slice(0, 1)}
            </span>
          </span>
          <div style={{ display: "flex", flexDirection: "column", gap: 2, minWidth: 0 }}>
            <div className="sf-name">{a} <i>/ {b}</i></div>
            <div className="sf-sub">
              <span title={prov(c.age_hours)}>{age(c.age_hours.value)}</span>
              {c.tvl_usd && <> · <span title={prov(c.tvl_usd)}>TVL {usd(c.tvl_usd.value)}</span></>}
              {c.tier && <> · <span style={{ color: TIER_COLOR[c.tier] ?? "#A9A4C2" }} title={`Tier ${c.tier}: cover ${c.cover_tenor || "not offered"}${c.coverage_cap_usd ? `, max $${c.coverage_cap_usd} per market` : ""} (Calibration)`}>{c.tier}</span></>}
            </div>
          </div>
        </div>
        <span className={"sf-pill " + kind}>{c.status}</span>
      </div>

      <Spark c={c} kind={kind} />

      {earn ? (
        <div className="sf-earn" title={earnTitle(c)}>
          <span className="l">$1,000 earns</span>
          <span className="v" style={{ color: earn.value < 0 ? "#FF9EAD" : "#F2F0FA" }}>
            {(earn.value < 0 ? "−$" : "$") + Math.abs(earn.value).toFixed(2)}<small> /day</small>
          </span>
        </div>
      ) : (
        <div className="sf-reason">
          {kind === "blocked" && (
            <svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#FF8A9B" strokeWidth="1.6" strokeLinecap="round" aria-hidden="true">
              <path d="M12 3l8 3v6c0 5-3.5 8.3-8 9.5C7.5 20.3 4 17 4 12V6z" /><path d="M9.5 9.5l5 5M14.5 9.5l-5 5" />
            </svg>
          )}
          <span>{reason || c.status}</span>
        </div>
      )}

      <div className="sf-foot">
        <div className="sf-flags">
          {c.devnet_enabled && <span className="sf-flag tier" title="This pool has a devnet mirror: Add LP and cover send real devnet transactions">Live on devnet</span>}
          {flags.length > 0
            ? flags.map((f) => <span key={f} className="sf-flag" title={f}>{shortFlag(f)}</span>)
            : earn && <span className="sf-flag clean">No flags</span>}
        </div>
        {canPlan && (
          <a className={"sf-cta" + (kind === "ok" ? " go" : "")} href={`#/plan/${c.address}`} aria-label={`Plan ${a} position`}>
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true"><path d="M5 12h14M13 6l6 6-6 6" /></svg>
          </a>
        )}
      </div>
    </article>
  );
}

// The demo replay market (CLAUDE.md invariant 7) is not in the mainnet scan;
// it is shown as the first card, flagged REPLAY, with its source pool and window.
function ReplayCard({ r }: { r: NonNullable<ReturnType<typeof useApp>["cfg"]>["replay"] & object }) {
  const [a, b] = pairParts(r.name);
  const h = hue(a);
  return (
    <article className="sf-card">
      <div className="sf-card-top">
        <div className="sf-pair">
          <span className="sf-coins">
            <span className="a" style={{ background: `linear-gradient(135deg,hsl(${h} 90% 80%),hsl(${(h + 40) % 360} 75% 60%))` }}>{a.slice(0, 1)}</span>
            <span className="b" style={{ background: b === "USDC" ? "#2775CA" : "#14F195", color: b === "USDC" ? "#fff" : "#0B0712" }}>{b === "USDC" ? "$" : b.slice(0, 1)}</span>
          </span>
          <div style={{ display: "flex", flexDirection: "column", gap: 2, minWidth: 0 }}>
            <div className="sf-name">{a} <i>/ {b}</i></div>
            <div className="sf-sub">Recorded crash · 10-min cover</div>
          </div>
        </div>
        <span className="sf-pill ok">REPLAY</span>
      </div>
      <div className="sf-reason" style={{ alignItems: "flex-start", textAlign: "left" }}>
        <span>Real CoinGecko minute candles of pool {r.pool.slice(0, 4)}…{r.pool.slice(-4)}, {r.start.replace("T", " ").slice(0, 16)} to {r.end.replace("T", " ").slice(0, 16)} UTC, played back in real time. Every other market is live.</span>
      </div>
      <div className="sf-foot">
        <div className="sf-flags"><span className="sf-flag tier">Live on devnet</span><span className="sf-flag">Demo</span></div>
        <a className="sf-cta go" href={`#/plan/${r.pool}`} aria-label="Open the replay market"><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true"><path d="M5 12h14M13 6l6 6-6 6" /></svg></a>
      </div>
    </article>
  );
}

export function Explore() {
  const [tab, setTab] = useState<Tab>("all");
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [pages, setPages] = useState<PoolsPage[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const sentinel = useRef<HTMLDivElement>(null);

  // Debounce the search box.
  useEffect(() => {
    const t = setTimeout(() => setQuery(q.trim()), 250);
    return () => clearTimeout(t);
  }, [q]);

  const load = useCallback(async (page: number, signal?: AbortSignal) => {
    setLoading(true);
    try {
      const p = await fetchPools(tab, query, page, signal);
      setPages((prev) => (page === 1 ? [p] : [...prev, p]));
      setError("");
    } catch (e) {
      if ((e as Error).name !== "AbortError") setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, [tab, query]);

  useEffect(() => {
    const ac = new AbortController();
    setPages([]);
    load(1, ac.signal);
    return () => ac.abort();
  }, [load]);

  const last = pages[pages.length - 1];
  const cards = pages.flatMap((p) => p.pools);
  const more = !!last && cards.length < last.total;

  // Lazy-load the next 24 cards when the sentinel scrolls into view.
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !more || loading) return;
    const io = new IntersectionObserver((es) => {
      if (es.some((e) => e.isIntersecting)) load(last.page + 1);
    }, { rootMargin: "400px" });
    io.observe(el);
    return () => io.disconnect();
  }, [more, loading, last, load]);

  const app = useApp();
  const replay = app.cfg?.replay;
  return (
    <>
      <PageHead title="Explore" faucet walletBtn />

      <div className="sf-bar">
        <div className="sf-tabs" role="tablist" aria-label="Filter pools">
          {TABS.map((t) => (
            <button key={t.id} role="tab" aria-selected={tab === t.id} className={tab === t.id ? "on" : ""} onClick={() => setTab(t.id)}>
              {t.id === "hot" && <Fire />}
              {t.label}
            </button>
          ))}
        </div>
        <label className="sf-search">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="M20 20l-3.5-3.5" /></svg>
          <span style={{ position: "absolute", width: 1, height: 1, overflow: "hidden" }}>Search pools</span>
          <input placeholder="Search token or pool" value={q} onChange={(e) => setQ(e.target.value)} />
        </label>
      </div>

      {last?.stale_error && <div className="sf-error" style={{ padding: 0 }}>{last.stale_error}</div>}
      {error && <div className="sf-error">Could not load pools: {error}</div>}

      <div className="sf-grid">
        {replay && (tab === "all" || tab === "protectable") && !query && <ReplayCard r={replay} />}
        {cards.map((c) => <PoolCard key={c.address} c={c} />)}
        {loading && Array.from({ length: cards.length ? 3 : 6 }, (_, i) => <div key={"s" + i} className="sf-skel" />)}
      </div>
      {!loading && !error && cards.length === 0 && (
        <div className="sf-empty">{tab === "hot" ? "No pool is hot right now" : "No pools match"}</div>
      )}
      <div ref={sentinel} />
      {more && !loading && (
        <div className="sf-more"><button onClick={() => load(last.page + 1)}>Load 24 more</button></div>
      )}

      <div className="sf-note">
        <span>Powered by CoinGecko API · pool fee and mint data from Solana mainnet accounts</span>
        {last && (
          <span>
            {last.total} pools · {tab === "hot" ? "sorted by heat" : "sorted by net APR after cover"} · ${last.assumptions.amount_usd.toLocaleString("en-US")}, cover {last.assumptions.term_hours}h renewed daily, held {last.assumptions.hold_days} days · scanned {new Date(last.scanned_at).toLocaleTimeString("en-US")}
          </span>
        )}
      </div>
    </>
  );
}
