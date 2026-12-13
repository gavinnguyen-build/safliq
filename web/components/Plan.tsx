"use client";

import { useEffect, useRef, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { PublicKey } from "@solana/web3.js";
import { fmtPct, fmtPx, fmtUsd, prov, v3, type PlanResp } from "@/lib/safliq";
import { buildLP, buildSwap, tokenBalance } from "@/lib/tx";
import { Alert, PageHead, ReplayAlert, useApp } from "./Shell";
import { confirmByPolling } from "@/lib/rpc";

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
  const seq = useRef(0);

  const cBps = coverOn ? cPct * 100 : 0;
  useEffect(() => {
    const n = ++seq.current;
    setLoading(true);
    const t = setTimeout(() => {
      v3.plan(pool, amount, cBps, hold).then(
        (p) => { if (n === seq.current) { setPlan(p); setErr(""); setAge(0); } },
        (e) => { if (n === seq.current) setErr((e as Error).message); },
      ).finally(() => { if (n === seq.current) setLoading(false); });
    }, 350);
    return () => clearTimeout(t);
  }, [pool, amount, cBps, hold]);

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
        sub={<>Meteora DLMM{n.tvl_usd && <> · <span title={prov(n.tvl_usd)}>TVL {compactUsd(n.tvl_usd.value)}</span></>}{p0 > 0 && <> · <span title={prov(n.p0_twap15)}>P0 ${fmtPx(p0)}</span></>}</>}
        left={
          <>
            <a href="#/explore" className="sf-back" aria-label="Back to explore">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><path d="M15 6l-6 6 6 6" /></svg>
            </a>
            <Coins a={base ?? ""} b={quote ?? ""} size={36} />
          </>
        }
      />

      {isReplay && <ReplayAlert />}
      {app.cfg?.experimental && <Alert tone="warn" title="Cover is Experimental">No tier passed validation. Coverage is capped at $100 per market.</Alert>}
      {err && <Alert tone="bad" title="Quote failed">{err}</Alert>}
      {ev && ev.status === "Blocked" && <Alert tone="bad" title="Blocked">{ev.reasons?.join("; ")}. No quote, no cover, no Add LP transaction.</Alert>}
      {plan && !plan.devnet_enabled && ev?.status !== "Blocked" && (
        <Alert tone="info" title="Quote only">Live quote from mainnet data. This pool has no devnet mirror, so Add is off: open a pool from the &quot;Live on devnet&quot; tab to transact.</Alert>
      )}

      {pl && (
        <div className="sf-cols">
          <div className="sf-colmain">
            <section className="sf-panel">
              <div className="sf-row" style={{ alignItems: "center" }}>
                <h2 title="Value from the quoter's 16-point curve of your Spot range; above P0 drawn flat at V0 (a lower bound). Includes premium and entry cost.">Your PnL at expiry</h2>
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
                  <tr title={`$${fmtPx(pl.range_lower)} … $${fmtPx(pl.range_upper)} · Spot, ${pl.bins} bins`}><th>LP range</th><td>{p0 ? `${pct(pl.range_lower / p0 - 1)} … ${pct(pl.range_upper / p0 - 1)}` : "—"}</td></tr>
                  <tr title={`Half swapped: ${fmtUsd(pl.swap_usd)}`}><th>Position value V0</th><td>{fmtUsd(pl.v0_usd)}</td></tr>
                  <tr title="c · V0, locked in the vault at purchase"><th>Max payout</th><td className="brand">{cov ? fmtUsd(cov.coverage) : "—"}</td></tr>
                  {isReplay ? (
                    <tr title="Pool TVL and reserves at the replayed time are not in OHLCV"><th>Expected fees</th><td className="muted">not estimated</td></tr>
                  ) : (
                    <>
                      <tr title={`Pool volume · in range ${fmtPct(pl.in_range, 0)} historically · fee APR ${fmtPct(pl.fee_apr, 0)}\n${prov(n.volume_24h_usd)}`}><th>Expected fees{ev?.tenor ? `, ${ev.tenor}` : ""}</th><td className="good">{fmtUsd(pl.expected_fees_per_tenor)}</td></tr>
                      <tr title="Pool fee on both legs + Safliq 0.15% on the swap"><th>Entry and exit cost</th><td className="warn">{fmtUsd(pl.entry_cost)}</td></tr>
                    </>
                  )}
                  <tr title="Minimum out enforced on the swap"><th>Slippage limit</th><td>1.0%</td></tr>
                </tbody></table>
              </section>
              <section className="sf-box">
                <h2>Premium{ev?.tenor ? ` · ${ev.tenor}` : ""}</h2>
                {cov ? (
                  <table className="sf-kt"><tbody>
                    <tr title={`State cell ${cov.cell_level} · ${cov.cell_windows.toLocaleString("en-US")} historical windows`}><th>Loss share, this state</th><td>{fmtPct(cov.el_cell, 2)}</td></tr>
                    <tr title="Realized ÷ predicted payouts over the last 7 days (0.8–3)"><th>Experience factor k</th><td>{cov.k.toFixed(2)}</td></tr>
                    <tr title="c · V0 · k · expected loss share"><th>Expected payout</th><td>{fmtUsd(cov.expected_payout)}</td></tr>
                    {cov.subsidy > 0 && <tr title="Paid from Predict rake only, never underwriter principal"><th>Rake subsidy</th><td className="good">−{fmtUsd(cov.subsidy)}</td></tr>}
                    <tr title="10% of the premium, to the treasury"><th>App fee</th><td className="muted">{fmtUsd(cov.app_fee)}</td></tr>
                    <tr title={cov.floor_applied ? "Floor applied" : ""}><th>Total premium</th><td className="brand">{fmtUsd(cov.premium)}</td></tr>
                  </tbody></table>
                ) : (
                  <p className="sf-box-note">
                    {ev?.cover_paused ? `Cover paused: ${ev.cover_paused}.` : !ev?.tenor_sec ? `No validated cover tenor for the ${ev?.tier} tier (see Calibration). LP stays open.` : coverOn ? pl.why || ev?.reasons?.join("; ") : "Cover is off."}
                  </p>
                )}
              </section>
            </div>

            {pl.scenarios?.length ? (
              <section className="sf-box">
                <h2>If the token drops by expiry</h2>
                <table className="sf-kt grid">
                  <thead><tr><th>Drop</th><td>Loss, no cover</td><td>Cover pays</td><td>Loss with cover</td></tr></thead>
                  <tbody>
                    {pl.scenarios.map((sc) => (
                      <tr key={sc.move} title="Position value from the 16-point curve at the mainnet price, before premium and fees">
                        <th>{fmtPct(sc.move, 0)}</th>
                        <td className="warn">{fmtUsd(sc.loss_usd)}</td>
                        <td className="good">{fmtUsd(sc.payout_usd)}</td>
                        <td>{fmtUsd(sc.net_loss_usd)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </section>
            ) : null}
            <span className="sf-src">Candles: {plan?.candles.source} · as of {plan && new Date(plan.candles.as_of).toLocaleTimeString("en-US")}</span>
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
              <div className="sf-row" style={{ alignItems: "center" }}>
                <span>Cover{coverOn && coverAvail ? <> · pays <b>{cPct}%</b> of your loss</> : ""}</span>
                <span className="sf-seg mini">
                  <button className={coverOn && coverAvail ? "on" : ""} onClick={() => setCoverOn(true)} disabled={!coverAvail}>On</button>
                  <button className={!coverOn || !coverAvail ? "on" : ""} onClick={() => setCoverOn(false)}>Off</button>
                </span>
              </div>
              {coverOn && coverAvail ? (
                <>
                  <input type="range" min={1} max={30} step={1} value={cPct} onChange={(e) => setCPct(Number(e.target.value))} aria-label="Share of your loss paid" />
                  <div className="sf-row">
                    <span>Tenor {ev?.tenor}</span>
                    {ev?.coverage_cap_usd ? <span title={isReplay ? "Replay demo" : tierInfo?.test_pools ? `Validated on ${tierInfo.test_pools} test pools` : ""}>Max coverage ${ev.coverage_cap_usd}</span> : null}
                  </div>
                </>
              ) : (
                ev && !coverAvail && <span className="sf-row warn">{ev.cover_paused ? "Cover paused: " + ev.cover_paused : `No cover for the ${ev.tier ?? ev.status} tier. LP only.`}</span>
              )}
              {capped && <span className="sf-row bad">{plan?.cover_error}</span>}
            </div>
            <div>
              <span className="sf-row">Holding period</span>
              <div className="sf-seg">
                {[1, 7, 30].map((d) => <button key={d} className={hold === d ? "on" : ""} onClick={() => setHold(d)}>{d === 1 ? "1 day" : `${d} days`}</button>)}
              </div>
            </div>
            {isReplay ? (
              <div className="sf-big">
                <span className="l">Premium, 10-minute replay cover</span>
                <span className="v">{cov ? fmtUsd(cov.premium) : "—"}</span>
                <span className="l">Priced with the 1h model. Fees are not estimated in the replay.</span>
              </div>
            ) : (
              <div className="sf-big">
                <span className="l" style={{ color: goodApr ? "#6EE7B0" : "#FF9EAD" }}>Net APR after cover</span>
                <span className="v" style={{ color: goodApr ? "#F2F0FA" : "#FF9EAD" }}>{fmtPct(pl.net_apr_after_cover, 0)}</span>
                <span className="l">{fmtUsd(pl.earn_per_day_usd)} per day on {fmtUsd(amount, 0)}</span>
              </div>
            )}
            <div className="sf-go">
              <div className="sf-row small">
                <span style={{ display: "flex", alignItems: "center", gap: 6 }}>
                  <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></svg>
                  {loading ? "Quoting…" : `Quote ${quoteLeft} s`}
                </span>
                <span className="good" style={{ display: "flex", alignItems: "center", gap: 6 }}><span className="sf-dot" />Mainnet CoinGecko data</span>
              </div>
              {step === "done" ? (
                <a className="sf-btn done" href="#/positions">View position</a>
              ) : (
                <button className="sf-btn" onClick={add}
                  disabled={!wallet.publicKey || !plan?.devnet_enabled || step !== "idle" || ev?.status === "Blocked" || capped || amount < 10}>
                  {step === "swap" ? "Swapping…" : step === "lp" ? "Adding position…" : !wallet.publicKey ? "Connect wallet" : coverOn && coverAvail ? "Add with cover" : "Add LP"}
                </button>
              )}
              {result && <a className="sf-src" href={app.explorer(result)} target="_blank" rel="noreferrer">View transaction</a>}
              <span className="sf-src">Two signatures: the swap, then fee + position{coverOn && coverAvail ? " + cover, co-signed by the Safliq quoter" : ""}.</span>
            </div>
          </aside>
        </div>
      )}
      {!pl && !err && <div className="sf-skel" />}
    </>
  );
}

function compactUsd(v: number): string {
  if (v >= 1e6) return "$" + (v / 1e6).toFixed(1) + "M";
  if (v >= 1e3) return "$" + (v / 1e3).toFixed(0) + "k";
  return "$" + v.toFixed(0);
}

export function Coins({ a, b, size = 34 }: { a: string; b: string; size?: number }) {
  let h = 0;
  for (const ch of a) h = (h * 31 + ch.charCodeAt(0)) % 360;
  const off = Math.round(size * 0.6);
  return (
    <span className="sf-coins" style={{ width: size + off, height: size }}>
      <span className="a" style={{ width: size, height: size, background: `linear-gradient(135deg,hsl(${h} 90% 80%),hsl(${(h + 40) % 360} 75% 60%))` }}>{a.slice(0, 1)}</span>
      <span className="b" style={{ left: off, width: size, height: size, background: b === "USDC" ? "#2775CA" : b === "SOL" ? "#14F195" : "#3A3450", color: b === "SOL" ? "#0B0712" : "#fff", borderColor: "var(--bg)" }}>
        {b === "USDC" ? "$" : b.slice(0, 1)}
      </span>
    </span>
  );
}
