"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { PublicKey, Transaction } from "@solana/web3.js";
import { ROUND_STATUS, fmtPx, fmtUsd, usdc, v3, type RoundRow } from "@/lib/safliq";
import { claimIx, placeBetIx } from "@/lib/tx";
import { winnerPayout } from "@/lib/payout";
import { Alert, PageHead, useApp } from "./Shell";

function rangeLabel(edges: number[], i: number): string {
  if (i === 0) return `< $${fmtPx(edges[0])}`;
  if (i === 7) return `≥ $${fmtPx(edges[6])}`;
  return `$${fmtPx(edges[i - 1])} – $${fmtPx(edges[i])}`;
}

function clock(s: number) {
  if (s <= 0) return "0:00";
  return `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
}

export function Predict() {
  const app = useApp();
  const { connection } = useConnection();
  const wallet = useWallet();
  const [rows, setRows] = useState<RoundRow[]>([]);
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
      (r) => { setRows(r.rounds ?? []); setErr(""); setKeeper({ tick: r.keeper_last_tick, err: r.keeper_error }); },
      (e) => setErr((e as Error).message),
    );
  }, [owner]);
  useEffect(() => {
    load();
    const t = setInterval(load, 10_000);
    const c = setInterval(() => setNow(Date.now() / 1000), 1000);
    return () => { clearInterval(t); clearInterval(c); };
  }, [load]);

  const syms = useMemo(() => [...new Set(rows.map((r) => r.meta?.symbol).filter(Boolean) as string[])].sort((a, b) => (a === "SOL" ? -1 : b === "SOL" ? 1 : a.localeCompare(b))), [rows]);
  const cur = sym || syms[0] || "";
  const mine = rows.filter((r) => r.meta?.symbol === cur).sort((a, b) => b.round.OpenTS - a.round.OpenTS);
  const open = mine.find((r) => r.round.Status === 0 && now >= r.round.OpenTS && now < r.round.LockTS);
  const measuring = mine.find((r) => r.round.Status === 0 && now >= r.round.LockTS);
  const past = mine.filter((r) => r !== open);

  const bet = async () => {
    if (!open || pick === null || !wallet.publicKey || !app.cfg?.deployment) return;
    setBusy(true);
    try {
      const ix = await placeBetIx(connection, app.cfg.deployment, wallet.publicKey, new PublicKey(open.round.Address), pick, BigInt(Math.round(stake * 1e6)));
      await app.sendTx(new Transaction().add(ix), `Bet ${fmtUsd(stake)} on ${cur} ${rangeLabel(open.meta!.edges_usd, pick)}`);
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

  return (
    <>
      <PageHead
        title="Predict"
        right={<div className="sf-tabs" role="tablist">{syms.map((s) => <button key={s} className={s === cur ? "on" : ""} onClick={() => { setSym(s); setPick(null); }}>{s}</button>)}</div>}
      />
      <Alert tone="info" title="15-minute rounds on where the price closes">
        Bets are open for the first 15 minutes; the result is the 5-minute TWAP of the token&apos;s reference pool from CoinGecko at close. Winners split 80% of the
        losing stakes pro rata, 20% goes to the cover vault. No winner: every bet is refunded. Bets tagged <span className="sf-bot">BOT</span> come from the Safliq demo bettor.
      </Alert>
      {err && <Alert tone="bad" title="Rounds unavailable">{err}</Alert>}
      {keeper.err && <Alert tone="warn" title="Keeper">{keeper.err}</Alert>}

      {open && open.meta ? (
        <section className="sf-panel">
          <div className="sf-row" style={{ alignItems: "center" }}>
            <h2>{cur} round · closes {new Date(open.round.CloseTS * 1000).toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit" })}</h2>
            <span>Betting closes in <b>{clock(open.round.LockTS - now)}</b></span>
          </div>
          <span className="sf-src" title={`${open.meta.range_source}\nas of ${new Date(open.meta.range_as_of).toLocaleString("en-US")}`}>
            Reference ${fmtPx(open.meta.p_ref_usd)} · σ15 {(open.meta.sigma_15m * 100).toFixed(2)}% · ranges at P_ref·e^(kσ), k = −1.5…+1.5 · CoinGecko onchain OHLCV, as of {new Date(open.meta.range_as_of).toLocaleTimeString("en-US")}
          </span>
          <div className="sf-ranges">
            {open.meta.edges_usd && Array.from({ length: 8 }, (_, i) => {
              const t = usdc(open.round.Totals[i]);
              const total = usdc(open.total);
              const after = total + (pick === i ? stake : 0);
              const myStake = (pick === i ? stake : 0);
              const winIfHere = t + myStake > 0 ? Number(winnerPayout(BigInt(Math.round(myStake * 1e6)), BigInt(Math.round((after - t - myStake) * 1e6)), BigInt(Math.round((t + myStake) * 1e6)))) / 1e6 : 0;
              return (
                <button key={i} className={"sf-range" + (pick === i ? " on" : "")} onClick={() => setPick(i)}>
                  <span className="p">{rangeLabel(open.meta!.edges_usd, i)}</span>
                  <span className="o">{total > 0 ? (open.implied[i] * 100).toFixed(0) + "%" : "—"}</span>
                  <span className="s">{fmtUsd(t)} staked{open.bot_stake[i] > 0 && <> · <span className="sf-bot">BOT</span> {fmtUsd(usdc(open.bot_stake[i]), 0)}</>}</span>
                  {pick === i && myStake > 0 && <span className="s good">Pays {fmtUsd(winIfHere)} if it closes here (at current pools)</span>}
                </button>
              );
            })}
          </div>
          <div style={{ display: "flex", gap: 12, alignItems: "center", flexWrap: "wrap" }}>
            <div className="sf-amt" style={{ flex: "0 1 260px" }}>
              <input type="number" min={1} value={stake} onChange={(e) => setStake(Math.max(0, Number(e.target.value) || 0))} style={{ fontSize: 28 }} aria-label="Stake" />
              <span className="sf-token"><i>$</i>tUSDC</span>
            </div>
            <button className="sf-btn" style={{ flex: "1 1 200px" }} onClick={bet} disabled={!wallet.publicKey || pick === null || busy || stake < 1}>
              {!wallet.publicKey ? "Connect wallet" : pick === null ? "Pick a range" : busy ? "Betting…" : `Bet ${fmtUsd(stake, 0)}`}
            </button>
          </div>
          <span className="sf-src" title={`Round account ${open.round.Address}`}>Pool {fmtUsd(usdc(open.total))} · round {open.round.Address.slice(0, 4)}…{open.round.Address.slice(-4)}</span>
        </section>
      ) : (
        <section className="sf-panel">
          <h2>{cur ? `No ${cur} round taking bets right now` : "No rounds yet"}</h2>
          <span className="muted">
            {measuring ? `The ${cur} round is measuring; it closes at ${new Date(measuring.round.CloseTS * 1000).toLocaleTimeString("en-US")}. ` : ""}
            A new round opens on every 15-minute mark when the token&apos;s reference pool has TVL ≥ $250k and 24h volume ≥ $500k.
            {keeper.tick && ` Keeper last tick ${new Date(keeper.tick).toLocaleTimeString("en-US")}.`}
          </span>
        </section>
      )}

      <section className="sf-box" style={{ overflowX: "auto" }}>
        <table className="sf-hist">
          <thead><tr><th>Close</th><th>Status</th><th className="r">Pool</th><th>Result</th><th>Your bets</th></tr></thead>
          <tbody>
            {past.slice(0, 20).map((r) => {
              const st = r.round.Status;
              const measuringNow = st === 0 && now >= r.round.LockTS;
              return (
                <tr key={r.round.Address}>
                  <td className="d" style={{ whiteSpace: "nowrap" }}>{new Date(r.round.CloseTS * 1000).toLocaleString("en-US", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false })}</td>
                  <td><span className={"sf-status " + (measuringNow ? "warn" : st === 1 ? "ok" : "na")}>{measuringNow ? "Measuring" : st === 2 ? "Refunded" : ROUND_STATUS[st]}</span></td>
                  <td className="r">{fmtUsd(usdc(r.total))}{r.bot_stake.some((x) => x > 0) && <> <span className="sf-bot">BOT</span></>}</td>
                  <td>
                    {st === 1 && r.meta && <>Closed ${fmtPx(r.meta.settlement?.price_usd ?? r.round.Price / 1e12)} → {rangeLabel(r.meta.edges_usd, r.round.Winner)}</>}
                    {st === 2 && "No bet on the winning range: all refunded"}
                    {st === 3 && "No price within 1h: all refunded"}
                    {r.meta?.settlement && <small className="sf-src" title={`${r.meta.settlement.source}\n${r.meta.settlement.evidence}`}> · 5-min TWAP, CoinGecko</small>}
                  </td>
                  <td>
                    {(r.my_bets ?? []).map((b) => {
                      const won = st === 1 && b.Range === r.round.Winner;
                      const refund = st === 2 || st === 3;
                      const amt = won ? usdc(Number(winnerPayout(BigInt(b.Amount), BigInt(r.round.Losing), BigInt(r.round.Winning)))) : refund ? usdc(b.Amount) : 0;
                      return (
                        <div key={b.Address} style={{ display: "flex", gap: 8, alignItems: "center" }}>
                          <span>{fmtUsd(usdc(b.Amount))} on #{b.Range + 1}</span>
                          {(won || refund) && !b.Claimed && <button className="sf-btn sm" onClick={() => claim(r, b.Address)}>Claim {fmtUsd(amt)}</button>}
                          {b.Claimed && <span className="good">claimed</span>}
                          {st === 1 && !won && <span className="muted">lost</span>}
                        </div>
                      );
                    })}
                  </td>
                </tr>
              );
            })}
            {past.length === 0 && <tr><td colSpan={5} className="muted">No past rounds.</td></tr>}
          </tbody>
        </table>
      </section>
    </>
  );
}
