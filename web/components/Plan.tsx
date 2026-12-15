"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { useWalletModal } from "@solana/wallet-adapter-react-ui";
import { PublicKey } from "@solana/web3.js";
import { fmtPct, fmtPx, fmtUsd, prov, v3, type PlanResp, type StageJob } from "@/lib/safliq";
import { buildLP, buildSwap, tokenBalance } from "@/lib/tx";
import { Alert, PageHead, ReplayAlert, useApp } from "./Shell";
import { confirmByPolling } from "@/lib/rpc";
import { TokenGlyph } from "./TokenLogo";

// Position value share at a price move m (P/P0 − 1), from the quoter's
// 16-point curve; above P0 the Spot range is worth at least V0 (SPEC 5.2),
// drawn flat at V0 (a lower bound).
function vAt(curve: number[], m: number): number {
  const r = 1 + m;
  if (r >= 1) return 1;
  if (r <= 0) return 0;
  const x = r * 15;
  const j = Math.floor(x);
  return (curve[j] + (curve[j + 1] - curve[j]) * (x - j)) / 1e6;
}

function Chart({ curve, c, costShare, scen, lo, hi }: { curve: number[]; c: number; costShare: number; scen: number; lo: number; hi: number }) {
  const X0 = -0.9, X1 = 0.3;
  const xs = (m: number) => 52 + ((m - X0) / (X1 - X0)) * 652;
  const ys = (r: number) => 306 - (r + 0.9) * 290 / 1.0;
  const pts = Array.from({ length: 121 }, (_, i) => X0 + ((X1 - X0) * i) / 120);
  const raw = (m: number) => vAt(curve, m) - 1;
  const cov = (m: number) => vAt(curve, m) + c * (1 - vAt(curve, m)) - costShare - 1;
  const line = (f: (m: number) => number) => pts.map((m, i) => (i ? "L" : "M") + xs(m).toFixed(1) + " " + ys(f(m)).toFixed(1)).join(" ");
  const area = line(cov) + " " + pts.slice().reverse().map((m) => "L" + xs(m).toFixed(1) + " " + ys(raw(m)).toFixed(1)).join(" ") + " Z";
  const s = scen / 100;
  return (
    <svg viewBox="0 0 720 340" style={{ width: "100%", height: "auto", display: "block" }} role="img" aria-label="PnL at expiry versus token price, with and without cover">
      <defs><linearGradient id="cov" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="#836EF9" stopOpacity=".42" /><stop offset="1" stopColor="#836EF9" stopOpacity=".04" /></linearGradient></defs>
      <rect x={xs(Math.max(X0, lo))} y="16" width={xs(Math.min(X1, hi)) - xs(Math.max(X0, lo))} height="290" fill="#836EF9" opacity=".06" />
      <text x={(xs(Math.max(X0, lo)) + xs(Math.min(X1, hi))) / 2} y="32" fill="#8F84C8" fontSize="11" textAnchor="middle">LP range</text>
      {[0, -20, -40, -60, -80].map((v) => (
        <g key={v}><line x1="52" x2="704" y1={ys(v / 100)} y2={ys(v / 100)} stroke="#1C1532" /><text x="44" y={ys(v / 100) + 4} fill="#7E7898" fontSize="11" textAnchor="end">{v}%</text></g>
      ))}
      {[-80, -60, -40, -20, 0, 20].map((v) => <text key={v} x={xs(v / 100)} y="326" fill="#7E7898" fontSize="11" textAnchor="middle">{(v > 0 ? "+" : "") + v}%</text>)}
      {c > 0 && <path d={area} fill="url(#cov)" />}
      <path d={line(raw)} fill="none" stroke="#7E7898" strokeWidth="2" strokeDasharray="5 5" />
      {c > 0 && <path d={line(cov)} fill="none" stroke="#9C8BFF" strokeWidth="3" strokeLinejoin="round" />}
      <line x1={xs(s)} x2={xs(s)} y1="16" y2="306" stroke="#F2F0FA" strokeOpacity=".35" />
      <circle cx={xs(s)} cy={ys(raw(s))} r="5" fill="#0B0712" stroke="#7E7898" strokeWidth="2" />
      {c > 0 && <circle cx={xs(s)} cy={ys(cov(s))} r="6" fill="#836EF9" stroke="#0B0712" strokeWidth="2" />}
    </svg>
  );
}

type Step = "idle" | "swap" | "lp" | "done";

export function PlanPage({ pool }: { pool: string }) {
  const app = useApp();
  const { connection } = useConnection();
  const wallet = useWallet();
  const walletModal = useWalletModal();
  const [amount, setAmount] = useState(300);
  const [hold, setHold] = useState(7); // holding period H in days (SPEC 4.3)
  const [coverOn, setCoverOn] = useState(true);
  const [cPct, setCPct] = useState(30);
  const [scen, setScen] = useState(-40);
  const [plan, setPlan] = useState<PlanResp>();
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(true);
  const [age, setAge] = useState(0);
  const [step, setStep] = useState<Step>("idle");
  const [result, setResult] = useState<string>();
  const [restarting, setRestarting] = useState(false);
  const [ver, setVer] = useState(0); // bumped when the pool gets a devnet mirror
  const seq = useRef(0);

  const cBps = coverOn ? cPct * 100 : 0;
  useEffect(() => {
    const n = ++seq.current;
    const t = setTimeout(() => {
      setLoading(true);
      v3.plan(pool, amount, cBps, hold).then(
        (p) => { if (n === seq.current) { setPlan(p); setErr(""); setAge(0); } },
        (e) => { if (n === seq.current) setErr((e as Error).message); },
      ).finally(() => { if (n === seq.current) setLoading(false); });
    }, 350);
    return () => clearTimeout(t);
  }, [pool, amount, cBps, hold, ver]);

  useEffect(() => {
    const t = setInterval(() => setAge((a) => a + 1), 1000);
    return () => clearInterval(t);
  }, []);

  const ev = plan?.eval;
  const pl = ev?.plan;
  const cov = pl?.cover;
  const coverAvail = !!ev && !!ev.tenor_sec && !ev.cover_paused && ev.status !== "Cover unavailable";
  const capped = !!(cov && ev?.coverage_cap_usd && cov.coverage > ev.coverage_cap_usd);
  const costShare = pl ? ((cov?.premium ?? 0) + pl.entry_cost) / pl.v0_usd : 0;
  const tierInfo = ev?.tier ? app.cfg?.tenor_by_tier[ev.tier] : undefined;
  const isReplay = ev?.status === "Replay demo";
  const short = app.usdc !== null && amount > app.usdc;

  const add = async () => {
    if (!plan?.devnet_market || !app.cfg?.deployment || !wallet.publicKey || !wallet.signTransaction) return;
    const dep = app.cfg.deployment;
    const m = Object.values(dep.markets).find((x) => x.market === plan.devnet_market!.market)!;
    try {
      setStep("swap");
      const fresh = await v3.plan(pool, amount, coverOn && coverAvail ? cBps : 0, hold);
      if (!fresh.swap_usdc || !fresh.safliq_swap_fee_usdc || !fresh.eval.plan) throw new Error(fresh.cover_error ?? "no plan");
      const mint = new PublicKey(m.test_mint);
      const before = await tokenBalance(connection, mint, wallet.publicKey);
      const sw = await buildSwap(connection, dep, wallet.publicKey, m, BigInt(fresh.swap_usdc));
      await app.sendTx(sw.tx, "Swapped half into " + m.mirrors);
      const got = (await tokenBalance(connection, mint, wallet.publicKey)) - before;
      setStep("lp");
      // The swap took a few seconds: take a new quote for the cover (valid 60 s).
      const q = coverOn && coverAvail ? await v3.plan(pool, amount, cBps, hold) : fresh;
      if (coverOn && coverAvail && (!q.buy_cover || !q.quote_id)) throw new Error(q.cover_error ?? "cover quote unavailable");
      const fee = BigInt(q.safliq_swap_fee_usdc!);
      const usdcLeft = BigInt(Math.round(amount * 1e6)) - BigInt(fresh.swap_usdc) - fee;
      const lp = await buildLP(connection, dep, wallet.publicKey, m, got, usdcLeft, fee, q.eval.plan!.bins, coverOn && coverAvail ? q.buy_cover : undefined);
      let sig: string;
      if (coverOn && coverAvail) {
        const signed = await wallet.signTransaction(lp.tx);
        const res = await v3.submit(q.quote_id!, Buffer.from(signed.serialize()).toString("base64"));
        sig = res.signature;
        await confirmByPolling(connection, sig);
        app.toast({ kind: "ok", title: "Position added with cover", sig });
      } else {
        sig = await app.sendTx(lp.tx, "Position added (no cover)");
      }
      setResult(sig);
      setStep("done");
      app.refresh();
    } catch (e) {
      setStep("idle");
      app.toast({ kind: "bad", title: "Add failed", body: (e as Error).message });
    }
  };

  const name = plan?.name ?? "…";
  const n = plan?.numbers ?? {};
  const [base, quote] = name.split("/").map((s) => s.trim());
  const p0 = n.p0_twap15?.value || 0;
  const pct = (x: number) => (x >= 0 ? "+" : "−") + Math.abs(x * 100).toFixed(0) + "%";
  const pnlNow = pl ? vAt(pl.v_curve, scen / 100) + (cov ? cov.c * (1 - vAt(pl.v_curve, scen / 100)) : 0) - costShare - 1 : 0;
  const goodApr = !!pl && pl.net_apr_after_cover > 0;
  const quoteLeft = Math.max(0, 60 - age);
  return (
    <>
      <PageHead
        small
        title={name}
        sub={<>Meteora DLMM{n.tvl_usd && <> · <span title={prov(n.tvl_usd)}>TVL {compactUsd(n.tvl_usd.value)}</span></>}</>}
        left={
          <>
            <a href="#/explore" className="sf-back" aria-label="Back to explore">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><path d="M15 6l-6 6 6 6" /></svg>
            </a>
            <Coins a={base ?? ""} b={quote ?? ""} size={36} mint={plan?.token_mint} token={plan?.token} />
          </>
        }
      />

      {isReplay && <ReplayAlert />}
      {app.cfg?.experimental && <Alert tone="warn" title="Cover is Experimental">No tier passed validation. Coverage is capped at $100 per market.</Alert>}
      {err && <Alert tone="bad" title="Quote failed">{err}
        {/replay window finished/.test(err) && (
          <button className="sf-btn ghost" style={{ marginTop: 10, width: "auto", padding: "8px 16px" }} disabled={restarting}
            onClick={async () => {
              setRestarting(true);
              try { await v3.replayRestart(); await app.reloadCfg(); setVer((v) => v + 1); } catch (e) { setErr((e as Error).message); } finally { setRestarting(false); }
            }}>{restarting ? "Restarting…" : "Restart the replay"}</button>
        )}
      </Alert>}
      {ev && ev.status === "Blocked" && <Alert tone="bad" title="Blocked">{ev.reasons?.join("; ")}. No quote, no cover, no Add LP transaction.</Alert>}
      {plan && !plan.devnet_enabled && ev?.status !== "Blocked" && (
        <EnableDevnet pool={pool} onReady={async () => { await app.reloadCfg(); setVer((v) => v + 1); }} />
      )}

      {pl && (
        <div className="sf-cols">
          <div className="sf-colmain">
            <section className="sf-panel">
              <div className="sf-row" style={{ alignItems: "center" }}>
                <h2 title={`Value from the quoter's 16-point curve of your Spot range; above P0 drawn flat at V0 (a lower bound). Includes premium and entry cost.\nCandles: ${plan?.candles.source} · as of ${plan ? new Date(plan.candles.as_of).toLocaleTimeString("en-US") : ""}`}>Your PnL at expiry</h2>
                <span style={{ display: "flex", gap: 18 }}>
                  <span style={{ display: "flex", alignItems: "center", gap: 8 }}><span style={{ width: 18, height: 3, borderRadius: 2, background: "#836EF9" }} />With Safliq</span>
                  <span style={{ display: "flex", alignItems: "center", gap: 8 }}><span style={{ width: 18, borderTop: "2px dashed #7E7898" }} />Unprotected</span>
                </span>
              </div>
              <Chart curve={pl.v_curve} c={cov ? cov.c : 0} costShare={costShare} scen={scen} lo={pl.range_lower / (p0 || 1) - 1} hi={pl.range_upper / (p0 || 1) - 1} />
              <div style={{ display: "flex", flexWrap: "wrap", gap: 24, alignItems: "center" }}>
                <label style={{ flex: "1 1 280px", display: "flex", flexDirection: "column", gap: 8, fontSize: 13, color: "#A9A4C2" }}>
                  <span>Token moves {(scen >= 0 ? "+" : "") + scen}% by expiry</span>
                  <input type="range" min={-90} max={30} step={1} value={scen} onChange={(e) => setScen(Number(e.target.value))} />
                </label>
                <span style={{ fontSize: 44, fontWeight: 700, letterSpacing: "-0.03em", color: pnlNow < 0 ? "#FF9EAD" : "#7EF0BE" }}>{fmtPct(pnlNow)}</span>
              </div>
            </section>

            <div className="sf-two">
              <section className="sf-box">
                <h2>Position</h2>
                <table className="sf-kt"><tbody>
                  <tr title={`$${fmtPx(pl.range_lower)} … $${fmtPx(pl.range_upper)} · Spot, ${pl.bins} bins · P0 $${fmtPx(p0)} (15-min TWAP)\n${prov(n.p0_twap15)}`}><th>LP range</th><td>{p0 ? `${pct(pl.range_lower / p0 - 1)} … ${pct(pl.range_upper / p0 - 1)}` : "—"}</td></tr>
                  <tr title="The vault pays this share of the position's loss at expiry"><th>Insurance</th><td>{cov ? `${cPct}% of loss` : "Off"}</td></tr>
                  <tr title="Set by the token tier (Calibration). Renew from Positions with a fresh quote."><th>Cover period</th><td>{ev?.tenor_sec ? `${isReplay ? "10 min" : ev.tenor}, renewable` : "No cover"}</td></tr>
                  <tr title={`c · V0, locked in the vault at purchase · V0 ${fmtUsd(pl.v0_usd)}`}><th>Max payout</th><td className="brand">{cov ? fmtUsd(cov.coverage) : "—"}</td></tr>
                  {isReplay ? (
                    <tr title="Pool TVL and reserves at the replayed time are not in OHLCV"><th>Expected fees</th><td className="muted">not estimated</td></tr>
                  ) : (
                    <>
                      <tr title={`Pool volume · in range ${fmtPct(pl.in_range, 0)} historically · fee APR ${fmtPct(pl.fee_apr, 0)}\n${prov(n.volume_24h_usd)}`}><th>Expected fees{ev?.tenor ? `, ${ev.tenor}` : ""}</th><td className="good">{fmtUsd(pl.expected_fees_per_tenor)}</td></tr>
                      <tr title="Pool fee on both legs + Safliq 0.15% on the swap"><th>Entry and exit cost</th><td className="warn">{fmtUsd(pl.entry_cost)}</td></tr>
                    </>
                  )}
                </tbody></table>
              </section>
              <section className="sf-box">
                <h2>Premium{ev?.tenor ? `, ${isReplay ? "10 min" : ev.tenor}` : ""}</h2>
                {cov ? (
                  <table className="sf-kt"><tbody>
                    <tr title={`c · V0 · expected loss share ${fmtPct(cov.el_cell, 2)} (state cell ${cov.cell_level}, ${cov.cell_windows.toLocaleString("en-US")} historical windows) · experience factor k ${cov.k.toFixed(2)}`}><th>Expected loss covered</th><td>{fmtUsd(cov.expected_payout)}</td></tr>
                    <tr title={`Premium before subsidy minus the expected loss: model loading plus the 10% app fee (${fmtUsd(cov.app_fee)})${cov.floor_applied ? " · premium floor applied" : ""}`}><th>Safety margin</th><td>{fmtUsd(cov.premium + cov.subsidy - cov.expected_payout)}</td></tr>
                    <tr title="Subsidy from the Predict rake balance only, never underwriter principal"><th>Paid by Predict</th><td className={cov.subsidy > 0 ? "good" : "muted"}>{cov.subsidy > 0 ? "−" + fmtUsd(cov.subsidy) : fmtUsd(0)}</td></tr>
                    <tr><th>You pay</th><td className="brand">{fmtUsd(cov.premium)}</td></tr>
                  </tbody></table>
                ) : (
                  <p className="sf-box-note">
                    {ev?.cover_paused ? `Cover paused: ${ev.cover_paused}.` : !ev?.tenor_sec ? `No validated cover tenor for the ${ev?.tier} tier (see Calibration). LP stays open.` : coverOn ? pl.why || ev?.reasons?.join("; ") : "Cover is off."}
                  </p>
                )}
              </section>
            </div>

          </div>

          <aside className="sf-side-card">
            <div>
              <div className="sf-row"><label htmlFor="amt">You deposit</label><span>Balance {app.usdc === null ? "—" : app.usdc.toLocaleString("en-US", { maximumFractionDigits: 2 })}</span></div>
              <div className="sf-amt">
                <input id="amt" type="number" min={10} value={amount} onChange={(e) => setAmount(Math.max(0, Number(e.target.value) || 0))} />
                <span className="sf-token"><i>$</i>tUSDC</span>
              </div>
            </div>
            <div>
              <div className="sf-row" style={{ alignItems: "baseline" }}>
                <label style={{ display: "flex", alignItems: "center", gap: 10 }}>
                  Insurance
                  <button type="button" role="switch" aria-checked={coverOn && coverAvail} aria-label="Cover on or off" className={"sf-switch" + (coverOn && coverAvail ? " on" : "")} disabled={!coverAvail} onClick={() => setCoverOn(!coverOn)}><i /></button>
                </label>
                <span className="sf-ins">{coverOn && coverAvail ? `${cPct}%` : "Off"}</span>
              </div>
              {coverAvail ? (
                <>
                  <input type="range" min={1} max={30} step={1} value={cPct} disabled={!coverOn} onChange={(e) => setCPct(Number(e.target.value))} aria-label="Share of your loss paid" />
                  <div className="sf-row small dim">
                    <span>1%</span>
                    <span title={ev?.coverage_cap_usd ? `Max coverage $${ev.coverage_cap_usd} per market${tierInfo?.test_pools ? ` (validated on ${tierInfo.test_pools} test pools)` : ""}` : "c · V0"}>Max payout {cov ? fmtUsd(cov.coverage) : "—"}</span>
                    <span>30%</span>
                  </div>
                </>
              ) : (
                ev && <span className="sf-row warn">{ev.cover_paused ? "Cover paused: " + ev.cover_paused : !ev.tenor_sec ? `No cover for the ${ev.tier ?? ev.status} tier. LP only.` : `No cover for this pool: ${(ev.reasons ?? []).join("; ") || "not eligible"}. LP only.`}</span>
              )}
              {capped && <span className="sf-row bad">{plan?.cover_error}</span>}
            </div>
            {ev?.tenor_sec ? (
              <div>
                <div className="sf-row" style={{ alignItems: "center" }}>
                  <span>Cover for</span>
                  <span className="sf-tierchip">{isReplay ? "Replay · 10 min" : `${ev.tier} · up to ${ev.tenor}`}</span>
                </div>
                <div className="sf-seg ladder">
                  {ladder(ev.tenor_sec).map((t) => {
                    const on = t.sec === ev.tenor_sec;
                    const above = t.sec > (ev.tenor_sec ?? 0);
                    return (
                      <button key={t.sec} type="button" className={on ? "on" : above ? "locked" : "below"} aria-pressed={on}
                        title={on ? "The validated tenor for this tier" : above ? `Not offered: the ${ev.tier} tier is validated up to ${ev.tenor} (Calibration)` : "Cover is sold at the tier's validated tenor (SPEC 6.1)"}>
                        {above && <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><rect x="5" y="11" width="14" height="10" rx="2" /><path d="M8 11V7a4 4 0 018 0v4" /></svg>}
                        {isReplay && on ? "10m" : t.label}
                      </button>
                    );
                  })}
                </div>
              </div>
            ) : null}
            {isReplay ? (
              <div className="sf-big">
                <span className="l">Premium, 10-minute replay cover</span>
                <span className="v">{cov ? fmtUsd(cov.premium) : "—"}</span>
                <span className="l">Priced with the 1h model. Fees are not estimated in the replay.</span>
              </div>
            ) : (
              <div className="sf-big">
                <span className="l" style={{ color: goodApr ? "#6EE7B0" : "#FF9EAD" }}>{coverOn && coverAvail ? "Net APR after cover" : "Net APR, LP only"}</span>
                <span className="v" style={{ color: goodApr ? "#F2F0FA" : "#FF9EAD" }} title={`${fmtUsd(pl.earn_per_day_usd)} per day on ${fmtUsd(amount, 0)}, entry cost spread over a ${hold}-day hold`}>{fmtPct(pl.net_apr_after_cover, 0)}</span>
                <span className="sf-hold" title="Holding period: entry and exit cost are spread over it (SPEC 6.5)">
                  held
                  {[1, 7, 30].map((d) => <button key={d} type="button" className={hold === d ? "on" : ""} onClick={() => setHold(d)}>{d}d</button>)}
                </span>
              </div>
            )}
            <div className="sf-go">
              <div className="sf-row small">
                <span style={{ display: "flex", alignItems: "center", gap: 6 }}>
                  <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></svg>
                  {loading ? "Quoting…" : `Quote ${quoteLeft} s`}
                </span>
                <span className="good" style={{ display: "flex", alignItems: "center", gap: 6 }} title="The backend refuses to quote when the mainnet price is more than 3% off its 15-minute TWAP (SPEC 6.7)"><span className="sf-dot" />Within 3% of TWAP</span>
              </div>
              {step === "done" ? (
                <a className="sf-btn done" href="#/positions">View position</a>
              ) : (
                <button className="sf-btn" onClick={wallet.publicKey ? add : () => walletModal.setVisible(true)}
                  title={`Two signatures: the swap, then fee + position${coverOn && coverAvail ? " + cover, co-signed by the Safliq quoter" : ""}`}
                  disabled={wallet.publicKey ? !plan?.devnet_enabled || step !== "idle" || ev?.status === "Blocked" || capped || amount < 10 || short : false}>
                  {step === "swap" ? "Swapping…" : step === "lp" ? "Adding position…" : !wallet.publicKey ? "Connect wallet" : short ? "Not enough tUSDC" : "Add"}
                </button>
              )}
              {result && <a className="sf-src" href={app.explorer(result)} target="_blank" rel="noreferrer">View transaction</a>}
            </div>
          </aside>
        </div>
      )}
      {!pl && !err && <div className="sf-skel" />}
    </>
  );
}

const LADDER = [{ sec: 3600, label: "1h" }, { sec: 21600, label: "6h" }, { sec: 43200, label: "12h" }, { sec: 86400, label: "24h" }];
// Three ladder steps around the tier's tenor, as the design shows (1h · 6h · 12h).
function ladder(tenor: number) {
  let i = LADDER.findIndex((t) => t.sec >= tenor);
  if (i < 0) i = LADDER.length - 1;
  const start = Math.max(0, Math.min(i - 1, LADDER.length - 3));
  return LADDER.slice(start, start + 3);
}

function compactUsd(v: number): string {
  if (v >= 1e6) return "$" + (v / 1e6).toFixed(1) + "M";
  if (v >= 1e3) return "$" + (v / 1e3).toFixed(0) + "k";
  return "$" + v.toFixed(0);
}

export function Coins({ a, b, size = 34, mint, token }: { a: string; b: string; size?: number; mint?: string; token?: string }) {
  let h = 0;
  for (const ch of a) h = (h * 31 + ch.charCodeAt(0)) % 360;
  const off = Math.round(size * 0.6);
  return (
    <span className="sf-coins" style={{ width: size + off, height: size }}>
      <span className="a" style={{ width: size, height: size, background: `linear-gradient(135deg,hsl(${h} 90% 80%),hsl(${(h + 40) % 360} 75% 60%))` }}><TokenGlyph symbol={a} mint={token === a ? mint : undefined} /></span>
      <span className="b" style={{ left: off, width: size, height: size, background: b === "USDC" ? "#2775CA" : b === "SOL" ? "#14F195" : "#3A3450", color: b === "SOL" ? "#0B0712" : "#fff", borderColor: "var(--bg)" }}>
        <TokenGlyph symbol={b} mint={token === b ? mint : undefined} />
      </span>
    </span>
  );
}

// A pool without a devnet mirror can get one on demand: the backend stages
// a test mint and a devnet DLMM pool at the mainnet price (about a minute),
// then Add works like on the other devnet pools.
function EnableDevnet({ pool, onReady }: { pool: string; onReady: () => Promise<void> }) {
  const [job, setJob] = useState<StageJob>();
  const [err, setErr] = useState("");
  const [waiting, setWaiting] = useState(false); // another pool is being set up
  const running = job?.state === "running" || waiting;
  // Opening a pool without a devnet copy sets one up at once: no click.
  // onReady is an inline function in the parent: keep the latest in a ref so
  // start (and the effects using it) stay stable across renders.
  const ready = useRef(onReady);
  useEffect(() => { ready.current = onReady; }, [onReady]);
  const start = useCallback(async () => {
    setErr("");
    try {
      const j = await v3.lpEnable(pool);
      setWaiting(false);
      setJob(j);
      if (j.state === "done") ready.current();
    } catch (e) {
      const m = (e as Error).message;
      if (/another pool is being enabled/.test(m)) setWaiting(true);
      else { setWaiting(false); setErr(m); }
    }
  }, [pool]);
  useEffect(() => {
    v3.lpEnableStatus(pool).then((j) => { setJob(j); if (j.state === "none") start(); }, () => {});
  }, [pool, start]);
  useEffect(() => {
    if (!waiting) return;
    const t = setTimeout(start, 10_000);
    return () => clearTimeout(t);
  }, [waiting, start]);
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => {
      v3.lpEnableStatus(pool).then((j) => {
        setJob(j);
        if (j.state === "done") ready.current();
      }, (e) => setErr((e as Error).message));
    }, 4000);
    return () => clearInterval(t);
  }, [running, pool]);
  return (
    <Alert tone={job?.state === "error" || err ? "bad" : "info"} title={running ? "Setting up on devnet…" : job?.state === "error" || err ? "Devnet setup failed" : "Preparing devnet…"}>
      {running ? (
        <>{waiting ? "Another pool is being set up first; this one starts right after. " : ""}Creating a test token and a devnet DLMM pool at this pool&apos;s mainnet price, with seed liquidity. This takes a minute or two{job?.started ? ` (started ${new Date(job.started).toLocaleTimeString("en-US")})` : ""}; Add turns on when it is done.</>
      ) : (
        <>
          Live quote from mainnet data. This pool&apos;s devnet copy {job?.state === "error" || err ? "could not be set up" : "is being prepared"}: a test token priced from this pool, settled on mainnet data like every Safliq market.{" "}
          {(job?.state === "error" || err) && <button className="sf-mini" onClick={start} style={{ marginLeft: 6 }}>Try again</button>}
        </>
      )}
      {(err || job?.error) && <div style={{ marginTop: 6 }}>{err || job?.error}</div>}
    </Alert>
  );
}
