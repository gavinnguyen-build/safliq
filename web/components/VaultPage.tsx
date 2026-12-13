"use client";

import { useCallback, useEffect, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { PublicKey, Transaction } from "@solana/web3.js";
import { getAssociatedTokenAddressSync } from "@solana/spl-token";
import { fmtUsd, v3, type Num, type VaultResp } from "@/lib/safliq";
import { depositIx, withdrawIx } from "@/lib/tx";
import { Alert, PageHead, useApp } from "./Shell";

const COLORS = ["#836EF9", "#C9BEFF", "#5B3DE6", "#6EE7B0", "#FFC29E", "#FF8A9B"];
const money = (v: number) => fmtUsd(v, Math.abs(v) >= 1000 ? 0 : 2);
const provOf = (n?: Num) => (n ? `${n.source}\nas of ${new Date(n.as_of).toLocaleString("en-US")}` : undefined);

function Flows({ days }: { days: VaultResp["daily"] }) {
  const n = days.length;
  const max = Math.max(1e-9, ...days.map((d) => Math.max(d.premiums + d.rake, d.payouts)));
  const slot = 760 / n;
  const w = Math.min(56, slot * 0.52);
  const H = 120;
  return (
    <svg viewBox="0 0 760 300" style={{ width: "100%", height: "auto", display: "block", overflow: "visible" }} role="img" aria-label="Daily premiums and rake in, payouts out">
      <line x1="0" x2="760" y1="140" y2="140" stroke="#2A2245" />
      {days.map((d, i) => {
        const x = i * slot + (slot - w) / 2;
        const hin = ((d.premiums + d.rake) / max) * H;
        const hout = (d.payouts / max) * H;
        const label = n <= 7 || i % 5 === (n - 1) % 5;
        return (
          <g key={d.day}>
            <title>{`${d.day}: premiums ${fmtUsd(d.premiums)} + rake ${fmtUsd(d.rake)} in, payouts ${fmtUsd(d.payouts)} out`}</title>
            {hin > 0 && <rect x={x} y={138 - hin} width={w} height={hin} rx={Math.min(6, w / 4)} fill="#836EF9" />}
            {hout > 0 && <rect x={x} y={143} width={w} height={hout} rx={Math.min(6, w / 4)} fill="#FF8A9B" />}
            {label && <text x={x + w / 2} y="294" fill="#7E7898" fontSize="12" textAnchor="middle">{new Date(d.day + "T00:00:00Z").toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" })}</text>}
          </g>
        );
      })}
    </svg>
  );
}

function Donut({ parts, total }: { parts: [string, number][]; total: number }) {
  const C = 2 * Math.PI * 76;
  let off = 0;
  return (
    <svg width="200" height="200" viewBox="0 0 200 200" role="img" aria-label="Locked cover by market">
      <circle cx="100" cy="100" r="76" fill="none" stroke="#1A1430" strokeWidth="24" />
      {parts.map(([k, v], i) => {
        const len = total > 0 ? (v / total) * C : 0;
        const el = <circle key={k} cx="100" cy="100" r="76" fill="none" stroke={COLORS[i % COLORS.length]} strokeWidth="24" strokeDasharray={`${Math.max(0, len - (parts.length > 1 ? 3 : 0)).toFixed(1)} ${C.toFixed(1)}`} strokeDashoffset={(-off).toFixed(1)} transform="rotate(-90 100 100)" />;
        off += len;
        return el;
      })}
    </svg>
  );
}

export function VaultPage() {
  const app = useApp();
  const { connection } = useConnection();
  const wallet = useWallet();
  const [v, setV] = useState<VaultResp>();
  const [err, setErr] = useState("");
  const [amt, setAmt] = useState(1000);
  const [mode, setMode] = useState<"deposit" | "withdraw">("deposit");
  const [range, setRange] = useState<7 | 30>(7);
  const [shares, setShares] = useState<{ bal: bigint; supply: bigint } | null>(null);
  const dep = app.cfg?.deployment;

  const load = useCallback(() => {
    v3.vault().then((x) => { setV(x); setErr(""); }, (e) => setErr((e as Error).message));
    if (dep && wallet.publicKey) {
      const sm = new PublicKey(dep.share_mint);
      Promise.all([
        connection.getTokenAccountBalance(getAssociatedTokenAddressSync(sm, wallet.publicKey)).then((r) => BigInt(r.value.amount)).catch(() => 0n),
        connection.getTokenSupply(sm).then((r) => BigInt(r.value.amount)),
      ]).then(([bal, supply]) => setShares({ bal, supply }), () => setShares(null));
    }
  }, [dep, wallet.publicKey, connection]);
  useEffect(() => {
    load();
    const t = setInterval(load, 20_000);
    return () => clearInterval(t);
  }, [load]);

  const nav = v?.nav_usdc?.value ?? 0;
  const locked = v?.locked_usdc?.value ?? 0;
  const cap = nav * (v?.lock_cap_share ?? 0.3);
  const room = Math.max(0, cap - locked);
  const price = v?.share_price ?? null;
  const myShares = shares ? Number(shares.bal) / 1e6 : 0;
  const myValue = price ? myShares * price : 0;
  const days = v?.daily ? v.daily.slice(-range) : [];
  const tin = days.reduce((s, d) => s + d.premiums + d.rake, 0);
  const tout = days.reduce((s, d) => s + d.payouts, 0);
  const parts = Object.entries(v?.exposure ?? {}).sort((a, b) => b[1] - a[1]);
  const exposureTotal = parts.reduce((s, [, x]) => s + x, 0);
  const ratio = v?.coverage_ratio;

  const go = async () => {
    if (!dep || !wallet.publicKey) return;
    try {
      if (mode === "deposit") {
        await app.sendTx(new Transaction().add(await depositIx(connection, dep, wallet.publicKey, BigInt(Math.round(amt * 1e6)))), `Deposited ${fmtUsd(amt)}`);
      } else {
        if (!shares || shares.supply === 0n || !price) return;
        const sh = BigInt(Math.floor((amt / price) * 1e6));
        await app.sendTx(new Transaction().add(await withdrawIx(connection, dep, wallet.publicKey, sh > shares.bal ? shares.bal : sh)), `Withdrew ${fmtUsd(amt)}`);
      }
      load();
    } catch (e) {
      app.toast({ kind: "bad", title: mode === "deposit" ? "Deposit failed" : "Withdraw failed", body: (e as Error).message });
    }
  };

  return (
    <>
      <PageHead title="Vault" right={price ? <span className="sf-pillbig" title="NAV per share token (sfLP), from the devnet vault account">sfLP <b>{price.toFixed(4)}</b></span> : null} />
      {err && <Alert tone="bad" title="Vault unavailable">{err}</Alert>}

      <div className="sf-kpis">
        <div title={`${provOf(v?.nav_usdc) ?? ""}\nSeeded with 50,000 tUSDC by the team (README, Limits)`}><span className="l">Net asset value</span><span className="v">{v ? money(nav) : "—"}</span></div>
        <div title="Change in NAV per share since the vault was staged"><span className="l">Return since launch</span><span className="v" style={{ color: price && price < 1 ? "#FF9EAD" : "#6EE7B0" }}>{price ? (price >= 1 ? "+" : "−") + Math.abs((price - 1) * 100).toFixed(2) + "%" : "—"}</span></div>
        <div title={provOf(v?.locked_usdc)}>
          <span className="l">Locked</span><span className="v">{v ? money(locked) : "—"}</span>
          <div className="bar"><div style={{ width: `${cap > 0 ? Math.min(100, (locked / cap) * 100) : 0}%` }} /></div>
          <span className="s">{cap > 0 ? ((locked / cap) * 100).toFixed(1) : "0"}% of the 30% NAV cap</span>
        </div>
        <div title="30% of NAV minus what open covers have locked"><span className="l">Room for new cover</span><span className="v" style={{ color: "#C9BEFF" }}>{v ? money(room) : "—"}</span></div>
      </div>

      <div className="sf-cols">
        <div className="sf-colmain">
          <section className="sf-panel" style={{ padding: "24px 24px 20px", gap: 20 }}>
            <div className="sf-row" style={{ alignItems: "center", flexWrap: "wrap" }}>
              <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                <h2 style={{ fontSize: 15 }}>Premiums &amp; payouts</h2>
                <div style={{ display: "flex", gap: 18, fontSize: 13 }}>
                  <span style={{ display: "flex", gap: 8, alignItems: "center" }}><span className="sq" style={{ background: "#836EF9" }} />In <b>{fmtUsd(tin)}</b></span>
                  <span style={{ display: "flex", gap: 8, alignItems: "center" }}><span className="sq" style={{ background: "#FF8A9B" }} />Out <b>{fmtUsd(tout)}</b></span>
                </div>
              </div>
              <div className="sf-tabs">
                <button className={range === 7 ? "on" : ""} onClick={() => setRange(7)}>7D</button>
                <button className={range === 30 ? "on" : ""} onClick={() => setRange(30)}>30D</button>
              </div>
            </div>
            {days.length ? <Flows days={days} /> : <div className="sf-skel" style={{ height: 220 }} />}
            <span className="sf-src">In: cover premiums net of the 10% app fee, plus 20% Predict rake. Out: cover payouts. From the devnet program accounts.</span>
          </section>

          <section className="sf-panel sf-expo">
            <div className="donut">
              <Donut parts={parts} total={exposureTotal} />
              <div><span className="v">{money(exposureTotal)}</span><span className="l">locked</span></div>
            </div>
            <div className="list">
              <h2>Exposure by market</h2>
              {parts.length === 0 && <span className="sf-src">No open cover.</span>}
              {parts.map(([k, x], i) => (
                <div key={k} className="it">
                  <span><span className="dot" style={{ background: COLORS[i % COLORS.length] }} />{k}</span>
                  <b>{money(x)}</b>
                  <span className="pc">{exposureTotal > 0 ? ((x / exposureTotal) * 100).toFixed(0) : 0}%</span>
                </div>
              ))}
            </div>
          </section>
        </div>

        <div className="sf-aside">
          <aside className="sf-side-card">
            <div style={{ padding: 16 }}>
              <div className="sf-seg dark">
                <button className={mode === "deposit" ? "on" : ""} onClick={() => setMode("deposit")}>Deposit</button>
                <button className={mode === "withdraw" ? "on" : ""} onClick={() => setMode("withdraw")}>Withdraw</button>
              </div>
            </div>
            <div style={{ borderTop: 0, paddingTop: 8 }}>
              <div className="sf-row"><label htmlFor="vamt">Amount</label><span>{mode === "deposit" ? `Balance ${app.usdc === null ? "—" : app.usdc.toLocaleString("en-US", { maximumFractionDigits: 2 })}` : `Your share ${fmtUsd(myValue)}`}</span></div>
              <div className="sf-amt">
                <input id="vamt" type="number" min={1} value={amt} onChange={(e) => setAmt(Math.max(0, Number(e.target.value) || 0))} />
                <span className="sf-token"><i>$</i>tUSDC</span>
              </div>
            </div>
            <div>
              <div className="sf-row"><span>{mode === "deposit" ? "You receive" : "You burn"}</span><b>{price ? `${(amt / price).toLocaleString("en-US", { maximumFractionDigits: 2 })} sfLP` : "—"}</b></div>
              <button className="sf-btn" onClick={go} disabled={!wallet.publicKey || amt <= 0}>{!wallet.publicKey ? "Connect wallet" : mode === "deposit" ? "Deposit" : "Withdraw"}</button>
              <span className="sf-src">Withdrawals cannot take NAV below what open covers have locked.</span>
            </div>
          </aside>

          <section className="sf-box">
            <h2>Vault health</h2>
            <table className="sf-kt"><tbody>
              <tr title={provOf(v?.premiums_total_usdc)}><th>Premiums earned</th><td>{v ? money(v.premiums_total_usdc.value) : "—"}</td></tr>
              <tr title={provOf(v?.rake_total_usdc)}><th>Predict rake earned</th><td className="good">{v ? money(v.rake_total_usdc.value) : "—"}</td></tr>
              <tr title="Held apart from principal; funds premium subsidies only"><th>Rake balance</th><td>{v ? money(v.rake_balance_usdc.value) : "—"}</td></tr>
              <tr title={provOf(v?.payouts_total_usdc)}><th>Payouts</th><td className="bad">{v ? money(v.payouts_total_usdc.value) : "—"}</td></tr>
              <tr><th>Subsidies paid</th><td>{v ? money(v.subsidies_total_usdc.value) : "—"}</td></tr>
              <tr title={v ? `3 days of inflows${v.bootstrap_allowance_per_day > 0 ? " + bootstrap allowance" : ""} ÷ expected payout of open covers (${fmtUsd(v.expected_payout_open)})` : ""}>
                <th>Coverage ratio</th><td className={ratio == null ? "" : ratio >= 1 ? "good" : "bad"}>{ratio == null ? "—" : ratio.toFixed(2) + "×"}</td>
              </tr>
              <tr><th>Covers sold</th><td>{v?.covers ?? "—"}</td></tr>
            </tbody></table>
          </section>
        </div>
      </div>
    </>
  );
}
