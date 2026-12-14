"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { useWalletModal } from "@solana/wallet-adapter-react-ui";
import { PublicKey, Transaction } from "@solana/web3.js";
import { fmtCap, fmtPx, fmtUsd, usdc, v3, type RoundRow, type PredictToken, type NewToken, type TokenCheck } from "@/lib/safliq";
import { claimIx, placeBetIx } from "@/lib/tx";
import { winnerPayout } from "@/lib/payout";
import { Alert, PageHead, useApp } from "./Shell";

type Fmt = (price: number) => string;
const usdPx: Fmt = (p) => `$${fmtPx(p)}`;

// New tokens are predicted as market cap: price x the mainnet mint's supply
// at open (the round still settles on price, so the two are the same bet).
function fmtFor(meta?: { kind?: string; supply?: { value: number } }): Fmt {
  const sup = meta?.kind === "new" ? meta.supply?.value : undefined;
  return sup ? (p) => fmtCap(p * sup) : usdPx;
}

function rangeLabel(edges: number[], i: number, f: Fmt = usdPx): string {
  if (i === 0) return `Below ${f(edges[0])}`;
  if (i === 7) return `Above ${f(edges[6])}`;
  return `${f(edges[i - 1])} – ${f(edges[i])}`;
}

function clock(s: number) {
  if (s <= 0) return "0:00";
  return `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
}

const hhmm = (ts: number) => new Date(ts * 1000).toISOString().slice(11, 16);

function hue(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return h;
}

// Payout per $1 if range i wins with `stake` added to it: the exact parimutuel
// split (80% of the losing side pro rata, SPEC 6A / lib/payout.ts).
function multiple(totals: number[], i: number, stake: number): number {
  const s = BigInt(Math.max(1, Math.round(stake * 1e6)));
  const W = BigInt(totals[i]) + s;
  const L = BigInt(totals.reduce((a, b) => a + b, 0) - totals[i]);
  return Number(winnerPayout(s, L, W)) / Number(s);
}

function Ladder({ row, tok, pick, setPick, stake, now }: { row: RoundRow; tok?: PredictToken; pick: number | null; setPick: (i: number) => void; stake: number; now: number }) {
  const f = fmtFor(row.meta);
  const edges = row.meta!.edges_usd;
  const totals = row.round.Totals;
  const total = totals.reduce((a, b) => a + b, 0);
  const hist = tok?.close_60m ?? [];
  const last = tok?.price ?? row.meta!.p_ref_usd;
  // The scale covers the ranges and the whole last hour, so no price is clipped.
  const span = edges[6] - edges[0];
  const lo = Math.min(edges[0] - span / 6, ...hist, last) - span / 20;
  const hi = Math.max(edges[6] + span / 6, ...hist, last) + span / 20;
  const Y = (p: number) => 2 + (1 - (Math.min(hi, Math.max(lo, p)) - lo) / (hi - lo)) * 292;
  const X = (i: number) => (hist.length > 1 ? (i / (hist.length - 1)) * 500 : 500);
  const path = hist.map((p, i) => (i ? "L" : "M") + X(i).toFixed(1) + " " + Y(p).toFixed(1)).join(" ");
  // Ranges from the top (highest) down; band i spans [edges[i-1], edges[i]].
  const band = (i: number) => {
    const top = i === 7 ? 2 : Y(edges[i]) + 2;
    const bot = i === 0 ? 294 : Y(edges[i - 1]) - 2;
    return { top, h: Math.max(4, bot - top) };
  };
  return (
    <svg viewBox="0 0 760 320" style={{ width: "100%", height: "auto", display: "block" }} role="img" aria-label="Price or market cap over the last hour and this round's ranges at close">
      <title>{tok?.source ? `${tok.source} · as of ${new Date(tok.as_of!).toLocaleTimeString("en-US")}` : row.meta!.range_source}</title>
      <defs>
        <linearGradient id="pa" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="#836EF9" stopOpacity=".34" /><stop offset="1" stopColor="#836EF9" stopOpacity="0" /></linearGradient>
        <linearGradient id="pl" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stopColor="#5B3DE6" /><stop offset="1" stopColor="#DDD7FE" /></linearGradient>
        <linearGradient id="fz" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stopColor="#836EF9" stopOpacity=".10" /><stop offset="1" stopColor="#836EF9" stopOpacity="0" /></linearGradient>
      </defs>
      <rect x="500" y="0" width="170" height="296" fill="url(#fz)" />
      {edges.map((e, k) => (
        <g key={k}>
          <line x1="0" x2="670" y1={Y(e)} y2={Y(e)} stroke="#241B40" strokeDasharray="2 6" />
          {Math.abs(Y(e) - Y(last)) > 13 && <text x="680" y={Y(e) + 4} fill="#6F6A8A" fontSize="10.5">{f(e)}</text>}
        </g>
      ))}
      {Array.from({ length: 8 }, (_, i) => 7 - i).map((i) => {
        const b = band(i);
        const share = total > 0 ? totals[i] / total : 0;
        const on = pick === i;
        return (
          <g key={i} onClick={() => setPick(i)} style={{ cursor: "pointer" }}>
            <title>{`${rangeLabel(edges, i, f)} · ${fmtUsd(usdc(totals[i]))} staked`}</title>
            <rect x="508" y={b.top} width="154" height={b.h} rx="8" fill="#836EF9" fillOpacity={on ? 0.55 : 0.08 + 0.4 * share} stroke={on ? "#B6A8FF" : "transparent"} strokeWidth="1.5" />
            {b.h >= 14 && <text x="585" y={b.top + b.h / 2 + 4} fill={on ? "#F2F0FA" : "#C9BEFF"} fontSize="12" fontWeight="600" textAnchor="middle" style={{ pointerEvents: "none" }}>×{multiple(totals, i, stake).toFixed(2)}</text>}
          </g>
        );
      })}
      {hist.length > 1 && (
        <>
          <path d={path + " L500 296 L0 296 Z"} fill="url(#pa)" />
          <path d={path} fill="none" stroke="url(#pl)" strokeWidth="2.4" strokeLinejoin="round" strokeLinecap="round" />
        </>
      )}
      {hist.length <= 1 && <text x="250" y="150" fill="#7E7898" fontSize="12" textAnchor="middle">{tok?.error ? `Price history unavailable: ${tok.error}` : "Loading price history…"}</text>}
      <line x1="500" x2="670" y1={Y(last)} y2={Y(last)} stroke="#DDD7FE" strokeOpacity=".5" strokeDasharray="1 4" />
      <line x1="500" x2="500" y1="0" y2="296" stroke="#3A2C70" />
      <line x1="670" x2="670" y1="0" y2="296" stroke="#3A2C70" strokeDasharray="3 4" />
      <circle cx="500" cy={Y(last)} r="10" fill="#836EF9" opacity=".22" />
      <circle cx="500" cy={Y(last)} r="4.5" fill="#F2F0FA" />
      <rect x="676" y={Y(last) - 11} width="80" height="22" rx="11" fill="#836EF9" />
      <text x="716" y={Y(last) + 4} fill="#0B0712" fontSize="11.5" fontWeight="700" textAnchor="middle">{f(last)}</text>
      <text x="0" y="314" fill="#6F6A8A" fontSize="11">−60m</text>
      <text x="500" y="314" fill="#A9A4C2" fontSize="11" textAnchor="middle">now</text>
      <text x="670" y="314" fill="#A9A4C2" fontSize="11" textAnchor="middle">{now >= row.round.LockTS ? `close ${hhmm(row.round.CloseTS)}` : "close"}</text>
    </svg>
  );
}

export function Predict() {
  const app = useApp();
  const { connection } = useConnection();
  const wallet = useWallet();
  const walletModal = useWalletModal();
  const [rows, setRows] = useState<RoundRow[]>([]);
  const [tokens, setTokens] = useState<Record<string, PredictToken>>({});
  const [newToks, setNewToks] = useState<NewToken[]>([]);
  const [err, setErr] = useState("");
  const [sym, setSym] = useState("");
  const [pick, setPick] = useState<number | null>(null);
  const [stake, setStake] = useState(10);
  const [now, setNow] = useState(() => Date.now() / 1000);
  const [busy, setBusy] = useState(false);
  const [keeper, setKeeper] = useState<{ tick?: string; err?: string }>({});

  const owner = wallet.publicKey?.toBase58();
  const load = useCallback(() => {
    v3.rounds(owner).then(
      (r) => { setRows(r.rounds ?? []); setTokens(r.tokens ?? {}); setNewToks(r.new_tokens ?? []); setErr(""); setKeeper({ tick: r.keeper_last_tick, err: r.keeper_error }); },
      (e) => setErr((e as Error).message),
    );
  }, [owner]);
  useEffect(() => {
    load();
    const t = setInterval(load, 10_000);
    const c = setInterval(() => setNow(Date.now() / 1000), 1000);
    return () => { clearInterval(t); clearInterval(c); };
  }, [load]);

  // Majors (SPEC 6A thresholds) first, then the new-token set and any new
  // token with a round still open or measuring.
  const { core, fresh } = useMemo(() => {
    const t = rows.reduce((a, r) => Math.max(a, r.round.OpenTS), 0);
    const c = new Set<string>(), n = new Set<string>();
    for (const r of rows) {
      const m = r.meta;
      if (!m?.symbol) continue;
      if (m.kind === "new") { if (r.round.OpenTS >= t - 900) n.add(m.symbol); } else c.add(m.symbol);
    }
    for (const x of newToks) n.add(x.symbol);
    return { core: [...c].sort((a, b) => (a === "SOL" ? -1 : b === "SOL" ? 1 : a.localeCompare(b))), fresh: [...n].sort() };
  }, [rows, newToks]);
  const syms = [...core, ...fresh];
  const cur = sym || syms[0] || "";
  const curNew = newToks.find((x) => x.symbol === cur);
  const mine = rows.filter((r) => r.meta?.symbol === cur).sort((a, b) => b.round.OpenTS - a.round.OpenTS);
  const open = mine.find((r) => r.round.Status === 0 && now >= r.round.OpenTS && now < r.round.LockTS && r.meta);
  const measuring = mine.find((r) => r.round.Status === 0 && now >= r.round.LockTS && r.meta);
  const shown = open ?? measuring;
  const past = mine.filter((r) => r !== open && r !== measuring);
  const tok = tokens[cur];
  const f = fmtFor(shown?.meta ?? (curNew ? { kind: "new", supply: curNew.check.supply } : undefined));
  const isNew = fresh.includes(cur);
  const nextOpen = Math.floor(now / 900) * 900 + 900;

  const bet = async () => {
    if (!open || pick === null || !wallet.publicKey || !app.cfg?.deployment) return;
    setBusy(true);
    try {
      const ix = await placeBetIx(connection, app.cfg.deployment, wallet.publicKey, new PublicKey(open.round.Address), pick, BigInt(Math.round(stake * 1e6)));
      await app.sendTx(new Transaction().add(ix), `Bet ${fmtUsd(stake)} on ${cur} ${rangeLabel(open.meta!.edges_usd, pick, f)}`);
      load();
    } catch (e) {
      app.toast({ kind: "bad", title: "Bet failed", body: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const claim = async (r: RoundRow, betAddr: string) => {
    if (!wallet.publicKey || !app.cfg?.deployment) return;
    try {
      const ix = await claimIx(connection, app.cfg.deployment, wallet.publicKey, new PublicKey(r.round.Address), new PublicKey(betAddr));
      await app.sendTx(new Transaction().add(ix), "Claimed");
      load();
    } catch (e) {
      app.toast({ kind: "bad", title: "Claim failed", body: (e as Error).message });
    }
  };

  const totals = shown?.round.Totals ?? [];
  const total = totals.reduce((a, b) => a + b, 0);
  const lands = open && pick !== null ? multiple(open.round.Totals, pick, stake) * stake : 0;
  const myNow = (shown?.my_bets ?? []);

  return (
    <>
      <PageHead title="Predict" walletBtn />
      {err && <Alert tone="bad" title="Rounds unavailable">{err}</Alert>}
      {keeper.err && <Alert tone="warn" title="Keeper">{keeper.err}</Alert>}

      <div className="sf-tokchips">
        {syms.map((s, idx) => {
          const t = tokens[s];
          const h = hue(s);
          const ch = t?.change_24h;
          return (
            <span key={s} style={{ display: "contents" }}>
              {idx === core.length && fresh.length > 0 && <span className="sf-tokdiv">New tokens</span>}
              <button className={s === cur ? "on" : ""} onClick={() => { setSym(s); setPick(null); }} title={t?.source ? `24h change of the reference pool · ${t.source}` : undefined}>
                <span className="c" style={{ background: `linear-gradient(135deg,hsl(${h} 80% 80%),hsl(${(h + 60) % 360} 70% 62%))` }}>{s.slice(0, 1)}</span>
                {s}
                {ch !== undefined && <span style={{ fontWeight: 500, color: ch >= 0 ? "#7EF0BE" : "#FF9EAD" }}>{(ch >= 0 ? "+" : "−") + Math.abs(ch * 100).toFixed(1)}%</span>}
              </button>
            </span>
          );
        })}
      </div>
      <TokenCheckBox onAdded={(symbol) => { load(); if (symbol) { setSym(symbol); setPick(null); } }} slots={newToks.length} />

      <div className="sf-cols">
        <div className="sf-colmain">
          <section className="sf-panel" style={{ gap: 18 }}>
            <div className="sf-row" style={{ alignItems: "flex-end", flexWrap: "wrap", gap: 16 }}>
              <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
                <span style={{ fontSize: 13, color: "#A9A4C2" }}>{cur || "…"}{isNew ? " market cap" : " / USD"}{shown ? ` · round ${hhmm(shown.round.OpenTS)} UTC` : ""}</span>
                <span style={{ fontSize: 40, fontWeight: 700, letterSpacing: "-0.03em", color: "#F2F0FA" }} title={tok?.source ? `Last closed minute · ${tok.source}` : undefined}>
                  {tok?.price ? f(tok.price) : shown ? f(shown.meta!.p_ref_usd) : "—"}
                </span>
              </div>
              {shown && (
                <div className="sf-clock">
                  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><circle cx="12" cy="13" r="8" /><path d="M12 9v4l2 2M9 3h6" /></svg>
                  <div style={{ display: "flex", flexDirection: "column" }}>
                    <span style={{ fontSize: 12, color: "#A9A4C2" }}>{open ? "Closes in" : "Settles in"}</span>
                    <span style={{ fontSize: 22, fontWeight: 700, letterSpacing: "-0.02em" }}>{clock((open ? open.round.LockTS : shown.round.CloseTS) - now)}</span>
                  </div>
                </div>
              )}
            </div>
            {shown ? (
              <Ladder row={shown} tok={tok} pick={pick} setPick={(i) => open && setPick(i)} stake={stake} now={now} />
            ) : (
              <span className="muted">
                {curNew
                  ? `${cur} is in play. Its first round opens at ${hhmm(nextOpen)} UTC, once the 5-minute candles before it have closed. `
                  : <>{cur ? `No ${cur} round right now. ` : "No rounds yet. "}A new round opens on every 15-minute mark when the token&apos;s reference pool has TVL ≥ $250k and 24h volume ≥ $500k.</>}
                {keeper.tick && ` Keeper last tick ${new Date(keeper.tick).toLocaleTimeString("en-US")}.`}
              </span>
            )}
          </section>

          {shown && (
            <section className="sf-box">
              <div className="sf-rng head"><span>{isNew ? "Market cap at close" : "Range at close"}</span><span>Pool share</span><span className="r">Staked</span><span className="r">Payout</span></div>
              {Array.from({ length: 8 }, (_, i) => 7 - i).map((i) => {
                const share = total > 0 ? totals[i] / total : 0;
                const on = pick === i;
                const bot = shown.bot_stake[i];
                return (
                  <button key={i} type="button" className={"sf-rng" + (on ? " on" : "")} onClick={() => open && setPick(i)} disabled={!open}>
                    <span style={{ fontWeight: 500 }}>{rangeLabel(shown.meta!.edges_usd, i, f)}</span>
                    <span className="bar"><span style={{ width: `${(share * 100).toFixed(1)}%`, background: on ? "#836EF9" : "#3A2C70" }} /></span>
                    <span className="r" style={{ color: "#D8D4EA" }}>
                      {fmtUsd(usdc(totals[i]), 0)}
                      {bot > 0 && <span className="sf-bot" title={`${fmtUsd(usdc(bot), 0)} from the Safliq demo bettor`} style={{ marginLeft: 6 }}>BOT</span>}
                    </span>
                    <span className="r" style={{ fontWeight: 600, color: "#DDD7FE" }} title={`Payout per $1 if it closes here, with your ${fmtUsd(stake, 0)} added, at current pools`}>×{multiple(totals, i, stake).toFixed(2)}</span>
                  </button>
                );
              })}
              <span className="sf-src" style={{ padding: "12px 22px 16px", display: "block" }} title={shown.meta!.range_source}>
                Ranges at P_ref·e^(kσ), k = −1.5…+1.5, σ15 {(shown.meta!.sigma_15m * 100).toFixed(2)}%.
                {shown.meta!.supply && shown.meta!.kind === "new" && <> Market cap = price × {Math.round(shown.meta!.supply.value).toLocaleString("en-US")} tokens, the mainnet mint&apos;s supply at open ({shown.meta!.supply.source}).</>} Settled on the 5-minute TWAP of the token&apos;s reference pool from CoinGecko. Winners split 80% of the losing stakes, 20% goes to the cover vault; no winner: every bet is refunded. <span className="sf-bot">BOT</span> = Safliq demo bettor.
              </span>
            </section>
          )}
        </div>

        <aside className="sf-aside">
          <section className="sf-side-card" style={{ gap: 0 }}>
            <div style={{ padding: "22px 24px", borderBottom: "1px solid #1A1430", display: "flex", flexDirection: "column", gap: 4 }}>
              <span style={{ fontSize: 13, color: "#A9A4C2" }}>Your pick</span>
              <span style={{ fontSize: 22, fontWeight: 700, letterSpacing: "-0.02em" }}>{shown && pick !== null ? rangeLabel(shown.meta!.edges_usd, pick, f) : open ? "Pick a range" : "Betting closed"}</span>
              {myNow.length > 0 && <span className="sf-src">This round: {myNow.map((b) => `${fmtUsd(usdc(b.Amount), 0)} on ${rangeLabel(shown!.meta!.edges_usd, b.Range, f)}`).join(", ")}</span>}
            </div>
            <div style={{ padding: "20px 24px", display: "flex", flexDirection: "column", gap: 10, borderTop: 0 }}>
              <div className="sf-row"><label htmlFor="stake">Stake</label><span>Balance {app.usdc === null ? "—" : app.usdc.toLocaleString("en-US", { maximumFractionDigits: 2 })}</span></div>
              <div className="sf-amt">
                <input id="stake" type="number" min={1} value={stake} onChange={(e) => setStake(Math.max(0, Number(e.target.value) || 0))} />
                <span className="sf-token"><i>$</i>tUSDC</span>
              </div>
            </div>
            <div style={{ padding: "20px 24px", display: "flex", justifyContent: "space-between", alignItems: "flex-end" }}>
              <span style={{ fontSize: 13, color: "#A9A4C2" }}>If it lands</span>
              <span style={{ fontSize: 32, fontWeight: 700, letterSpacing: "-0.03em", color: lands > 0 ? "#6EE7B0" : "#4A4466" }} title="At current pools; the final split uses the pools at close">{lands > 0 ? fmtUsd(lands) : "—"}</span>
            </div>
            <div style={{ padding: "0 24px 24px", borderTop: 0 }}>
              <button className="sf-btn" onClick={wallet.publicKey ? bet : () => walletModal.setVisible(true)}
                disabled={wallet.publicKey ? !open || pick === null || busy || stake < 1 : false}>
                {!wallet.publicKey ? "Connect wallet" : !open ? "Betting closed" : pick === null ? "Pick a range" : busy ? "Placing…" : "Place"}
              </button>
            </div>
          </section>

          <section className="sf-box">
            <h2>Last rounds</h2>
            {past.slice(0, 8).map((r) => {
              const st = r.round.Status;
              const refund = st === 2 || st === 3;
              const win = st === 1 && r.meta ? rangeLabel(r.meta.edges_usd, r.round.Winner, fmtFor(r.meta)) : refund ? "Refunded" : now >= r.round.LockTS ? "Measuring" : "—";
              const mineHere = r.my_bets ?? [];
              let res = 0;
              for (const b of mineHere) {
                if (st === 1 && b.Range === r.round.Winner) res += usdc(Number(winnerPayout(BigInt(b.Amount), BigInt(r.round.Losing), BigInt(r.round.Winning)))) - usdc(b.Amount);
                else if (st === 1) res -= usdc(b.Amount);
              }
              const claimable = mineHere.filter((b) => !b.Claimed && ((st === 1 && b.Range === r.round.Winner) || refund));
              return (
                <div key={r.round.Address} className="sf-lastr" title={r.meta?.settlement ? `${r.meta.settlement.source}\n${r.meta.settlement.evidence}` : `Round ${r.round.Address}`}>
                  <span style={{ color: "#A9A4C2" }}>{hhmm(r.round.CloseTS)}</span>
                  <span style={{ fontWeight: 500, color: refund ? "#A9A4C2" : undefined }}>{win}</span>
                  {claimable.length > 0 ? (
                    <button className="sf-mini" style={{ marginRight: 0 }} onClick={() => claimable.forEach((b) => claim(r, b.Address))}>Claim</button>
                  ) : mineHere.length > 0 && st === 1 ? (
                    <span style={{ color: res >= 0 ? "#6EE7B0" : "#FF9EAD" }}>{(res >= 0 ? "+" : "−") + fmtUsd(Math.abs(res), 0)}</span>
                  ) : (
                    <span style={{ color: "#C9BEFF" }} title="Total staked in the round">{fmtUsd(usdc(r.total), 0)}{r.bot_stake.some((x) => x > 0) && <span className="sf-bot" style={{ marginLeft: 6 }}>BOT</span>}</span>
                  )}
                </div>
              );
            })}
            {past.length === 0 && <div className="sf-lastr"><span className="muted">No past rounds.</span></div>}
          </section>
        </aside>
      </div>
    </>
  );
}

// Check any token by symbol or mint: hard blocks and the new-token floor
// (market cap, 24h volume, age), each number with its CoinGecko or mainnet
// RPC source. A token that passes can be added to the new-token set.
function TokenCheckBox({ onAdded, slots }: { onAdded: (symbol?: string) => void; slots: number }) {
  const [q, setQ] = useState("");
  const [busy, setBusy] = useState(false);
  const [res, setRes] = useState<{ check: TokenCheck; in_play: boolean; slot_free?: boolean; symbol?: string } | null>(null);
  const [err, setErr] = useState("");
  const check = async () => {
    if (!q.trim()) return;
    setBusy(true); setErr(""); setRes(null);
    try { setRes(await v3.predictCheck(q.trim())); } catch (e) { setErr((e as Error).message); } finally { setBusy(false); }
  };
  const add = async () => {
    if (!res) return;
    setBusy(true); setErr("");
    try {
      const r = await v3.predictAdd(res.check.mint);
      if (!r.added) setErr((r.check.reasons ?? ["not added"]).join("; "));
      else { setRes(null); setQ(""); onAdded(); }
    } catch (e) { setErr((e as Error).message); } finally { setBusy(false); }
  };
  const c = res?.check;
  const th = c?.thresholds ?? {};
  const row = (label: string, n: { value: number; source: string; as_of: string } | undefined, txt: string, ok: boolean) => (
    <div className="sf-ckrow" title={n ? `${n.source} · as of ${new Date(n.as_of).toLocaleString("en-US")}` : undefined}>
      <span>{label}</span><span className={ok ? "ok" : "no"}>{n ? txt : "—"}</span>
    </div>
  );
  return (
    <section className="sf-check">
      <div className="sf-checkbar">
        <span style={{ fontSize: 13, color: "#A9A4C2", whiteSpace: "nowrap" }}>Check a new token</span>
        <input value={q} onChange={(e) => setQ(e.target.value)} onKeyDown={(e) => e.key === "Enter" && check()} placeholder="Symbol or mint address" aria-label="Token symbol or mint address" />
        <button className="sf-mini" onClick={check} disabled={busy || !q.trim()}>{busy && !res ? "Checking…" : "Check"}</button>
        <span className="sf-src" style={{ whiteSpace: "nowrap" }}>{slots}/6 new-token slots used</span>
      </div>
      {err && <span style={{ color: "#FF9EAD", fontSize: 13 }}>{err}</span>}
      {c && (
        <div className="sf-ckres">
          <div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
            <b style={{ fontSize: 16 }}>{c.symbol || c.mint.slice(0, 6)}</b>
            <span className="sf-src">{c.name} · {c.mint.slice(0, 4)}…{c.mint.slice(-4)}</span>
            <span className={"sf-status " + (c.eligible ? "ok" : "bad")}>{c.blocks?.length ? "Blocked" : c.eligible ? "Eligible" : "Not eligible"}</span>
          </div>
          {c.blocks?.length ? (
            c.blocks.map((b) => <div key={b.code} className="sf-ckrow" title={b.source}><span>Hard block</span><span className="no">{b.reason}</span></div>)
          ) : (
            <>
              {row(`Market cap${c.market_cap_kind && c.market_cap_kind !== "market_cap" ? ` (${c.market_cap_kind})` : ""} ≥ ${fmtCap(th.min_market_cap_usd ?? 0)}`, c.market_cap_usd, c.market_cap_usd ? fmtCap(c.market_cap_usd.value) : "", (c.market_cap_usd?.value ?? 0) >= (th.min_market_cap_usd ?? 0))}
              {row(`24h volume ≥ ${fmtCap(th.min_volume_24h_usd ?? 0)}`, c.volume_24h_usd, c.volume_24h_usd ? fmtCap(c.volume_24h_usd.value) : "", (c.volume_24h_usd?.value ?? 0) >= (th.min_volume_24h_usd ?? 0))}
              {row(`Age ${th.min_age_hours ?? 1}h – ${Math.round((th.max_age_hours ?? 168) / 24)}d`, c.age_hours, c.age_hours ? (c.age_hours.value < 48 ? `${c.age_hours.value.toFixed(1)}h` : `${(c.age_hours.value / 24).toFixed(1)}d`) : "", !!c.age_hours && c.age_hours.value >= (th.min_age_hours ?? 1) && c.age_hours.value <= (th.max_age_hours ?? 168))}
              {c.mint_authority && <div className="sf-ckrow"><span>Mint authority</span><span className="warn">still set: supply can grow</span></div>}
            </>
          )}
          {c.reasons?.length && !c.blocks?.length && !c.market_cap_usd ? <span className="sf-src">{c.reasons.join(" · ")}</span> : null}
          {res!.in_play ? (
            <button className="sf-mini" onClick={() => onAdded(res!.symbol)}>Open {res!.symbol}</button>
          ) : c.eligible ? (
            <button className="sf-btn" style={{ maxWidth: 260 }} onClick={add} disabled={busy || res!.slot_free === false}>{res!.slot_free === false ? "All 6 slots in use" : busy ? "Adding…" : "Add to Predict"}</button>
          ) : null}
        </div>
      )}
    </section>
  );
}
