"use client";

import { useEffect, useMemo, useState } from "react";
import { v3 } from "@/lib/safliq";
import { Alert, PageHead } from "./Shell";

/* eslint-disable @typescript-eslint/no-explicit-any */

const TIERS = ["Core", "Established", "Emerging", "New"];
const AGE: Record<string, string> = { "<1d": "Under 1 day", "1-3d": "1–3 days", "3-14d": "3–14 days", ">14d": "Over 14 days" };
const SCALE = 2;

function Scatter({ d }: { d: { windows: number; predicted_mean_loss: number; realized_mean_loss: number }[] }) {
  const W = 1040, H = 300, L = 44, B = 26, T = 10, R = 12;
  const hi = Math.max(...d.map((x) => Math.max(x.predicted_mean_loss, x.realized_mean_loss)), 1e-6) * 1.08;
  const X = (v: number) => L + (v / hi) * (W - L - R);
  const Y = (v: number) => H - B - (v / hi) * (H - B - T);
  const maxW = Math.max(...d.map((x) => x.windows), 1);
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => f * hi);
  const pct = (v: number) => (v * 100).toFixed(v * 100 < 1 ? 2 : 1) + "%";
  return (
    <svg viewBox={`0 0 ${W} ${H}`} style={{ width: "100%", height: "auto", display: "block" }} role="img" aria-label="Predicted versus realized payout rate by decile of predicted loss">
      {ticks.map((t, i) => (
        <g key={i}>
          <line x1={L} x2={W - R} y1={Y(t)} y2={Y(t)} stroke="#1A1430" />
          <text x={L - 8} y={Y(t) + 4} fill="#7E7898" fontSize="11" textAnchor="end">{pct(t)}</text>
          <text x={X(t)} y={H - B + 18} fill="#7E7898" fontSize="11" textAnchor="middle">{pct(t)}</text>
        </g>
      ))}
      <line x1={X(0)} y1={Y(0)} x2={X(hi)} y2={Y(hi)} stroke="#4A4466" strokeDasharray="4 5" />
      <path d={[...d].sort((a, b) => a.predicted_mean_loss - b.predicted_mean_loss).map((x, i) => (i ? "L" : "M") + X(x.predicted_mean_loss).toFixed(1) + " " + Y(x.realized_mean_loss).toFixed(1)).join(" ")} fill="none" stroke="#836EF9" strokeWidth="1.6" strokeOpacity=".7" />
      {d.map((x, i) => (
        <circle key={i} cx={X(x.predicted_mean_loss)} cy={Y(x.realized_mean_loss)} r={5 + 9 * Math.sqrt(x.windows / maxW)} fill="#836EF9" fillOpacity=".25" stroke="#B6A8FF" strokeWidth="1.5">
          <title>{`Decile ${i + 1}: ${x.windows} windows · predicted ${pct(x.predicted_mean_loss)} · realized ${pct(x.realized_mean_loss)} of V0`}</title>
        </circle>
      ))}
    </svg>
  );
}

function Bar({ label, lr, title }: { label: string; lr: number; title?: string }) {
  const col = lr <= 0.9 ? "#836EF9" : lr <= 1 ? "#FFB07A" : "#FF8A9B";
  return (
    <div className="sf-lrbar" title={title}>
      <div className="h"><span>{label}</span><span style={{ color: col }}>{lr.toFixed(2)}</span></div>
      <div className="track">
        <div className="ok" style={{ width: `${(0.9 / SCALE) * 100}%` }} />
        <div className="fill" style={{ width: `${Math.min(100, (lr / SCALE) * 100)}%`, background: col }} />
      </div>
    </div>
  );
}

export function Calibration() {
  const [c, setC] = useState<any>();
  const [err, setErr] = useState("");
  const [tier, setTier] = useState("Core");
  const [cover, setCover] = useState<number | null>(null);
  useEffect(() => {
    v3.calibration().then(setC, (e) => setErr((e as Error).message));
    v3.vault().then((v) => setCover(v.coverage_ratio), () => setCover(null));
  }, []);
  const res: any[] = useMemo(() => c?.results ?? [], [c]);
  // A tier's row: its tenor in force, or (no cover) its longest tested tenor.
  const cell = (t: string) => {
    const rows = res.filter((x) => x.tier === t);
    const inForce = c?.tenor_by_tier?.[t]?.tenor;
    return rows.find((x) => x.tenor === inForce) ?? rows[rows.length - 1];
  };
  const r = cell(tier);
  const v1 = c?.v1?.loss_ratio_x20_30_40?.[1];

  const selector = c && (
    <div className="sf-tabs">{TIERS.map((t) => <button key={t} className={tier === t ? "on" : ""} onClick={() => setTier(t)}>{t}</button>)}</div>
  );

  return (
    <>
      <PageHead title="Calibration" right={selector} />
      {err && <Alert tone="bad" title="Calibration unavailable">{err}</Alert>}
      {!c && !err && <div className="sf-skel" />}
      {c?.experimental && <Alert tone="warn" title="No tier passed">Cover ships as Experimental, capped at $100 per market.</Alert>}

      {c && r && (
        <>
          <div className="sf-tiles4">
            <div title={`${tier} ${r.tenor}, test windows Dec 6–13`}><span className="l">Pools in sample</span><span className="v">{(r.test_pools ?? r.pools ?? 0).toLocaleString("en-US")}</span></div>
            <div title={`${r.sold.windows_paid.toLocaleString("en-US")} of ${r.sold.windows.toLocaleString("en-US")} windows paid something (proportional cover pays any loss)`}><span className="l">Windows that paid</span><span className="v" style={{ color: "#FFB07A" }}>{r.sold.windows_paid.toLocaleString("en-US")}</span></div>
            <div><span className="l">Test windows</span><span className="v">{r.sold.windows.toLocaleString("en-US")}</span></div>
            <div title={`Payouts ÷ premiums, before subsidy, c = 30% · ${tier} ${r.tenor} · ${r.pass ? "pass" : r.why}`}>
              <span className="l">Loss ratio</span>
              <span className="v" style={{ color: r.pass ? "#6EE7B0" : "#FF9EAD" }}>{r.sold.loss_ratio.toFixed(2)}</span>
            </div>
          </div>

          <section className="sf-panel" style={{ gap: 14 }}>
            <div className="sf-row" style={{ alignItems: "center" }}>
              <h2 style={{ fontSize: 15 }} title={`${tier} ${r.tenor}: deciles of predicted payout, share of V0`}>Predicted vs realized payout rate</h2>
              <span className="sf-src">dot size = windows</span>
            </div>
            {r.reliability_deciles ? <Scatter d={r.reliability_deciles} /> : <span className="sf-src">No deciles for this cell.</span>}
          </section>

          <section className="sf-panel" style={{ gap: 18 }}>
            <div className="sf-row" style={{ alignItems: "center" }}>
              <h2 style={{ fontSize: 15 }}>Loss ratio by tier</h2>
              <span className="sf-src">pass ≤ 0.9, no age bucket above 1.0</span>
            </div>
            <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
              {TIERS.map((t) => {
                const x = cell(t);
                if (!x) return null;
                const live = !!c.tenor_by_tier?.[t]?.tenor_sec;
                return <Bar key={t} label={`${t} · ${x.tenor}${live ? "" : " (no cover)"}`} lr={x.sold.loss_ratio}
                  title={`${x.sold.windows.toLocaleString("en-US")} test windows · ${x.pass ? "pass" : x.why} · by age: ${Object.entries(x.by_age_bucket ?? {}).map(([k, v]: [string, any]) => `${AGE[k] ?? k} ${v.loss_ratio.toFixed(2)}`).join(", ")}`} />;
              })}
              {v1 && <Bar label="v1 model (put spread, retired)" lr={v1} title={`Loss ratio at X = 30% · ${c.v1?.source}`} />}
            </div>
            <div className="sf-lrscale"><span style={{ left: 0 }}>0</span><span style={{ left: `${(0.9 / SCALE) * 100}%`, transform: "translateX(-50%)" }}>0.9</span><span style={{ left: `${(1 / SCALE) * 100}%`, transform: "translateX(-50%)" }}>1.0</span><span style={{ right: 0 }}>2.0</span></div>
          </section>
        </>
      )}

      {c && (
        <>
          <section className="sf-box">
            <h2>Every tier and tenor tested</h2>
            <div style={{ overflowX: "auto" }}>
              <table className="sf-hist">
                <thead><tr><th>Tier</th>{["1h", "6h", "12h", "24h"].map((t) => <th key={t} className="r">{t}</th>)}<th className="r">In force</th></tr></thead>
                <tbody>
                  {TIERS.map((t) => {
                    const d = c.tenor_by_tier?.[t] ?? {};
                    return (
                      <tr key={t}>
                        <td><b>{t}</b></td>
                        {["1h", "6h", "12h", "24h"].map((tn) => {
                          const x = res.find((y) => y.tier === t && y.tenor === tn);
                          return <td key={tn} className="r" style={{ color: !x ? "#4A4466" : x.pass ? "#6EE7B0" : "#FF9EAD" }} title={x ? `${x.sold.windows.toLocaleString("en-US")} windows · ${x.pass ? "pass" : x.why}` : "Above the tier's maximum tenor: not tested"}>{x ? x.sold.loss_ratio.toFixed(2) : "—"}</td>;
                        })}
                        <td className="r" title={d.coverage_cap_usd ? `Capped at $${d.coverage_cap_usd} per market (fewer than 10 test pools)` : ""}>
                          <span className={"sf-status " + (d.tenor_sec ? "ok" : "na")}>{d.tenor_sec ? `${d.tenor}${d.coverage_cap_usd ? ` · $${d.coverage_cap_usd} cap` : ""}` : "No cover"}</span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <span className="sf-src" style={{ padding: "0 24px 18px", display: "block" }}>
              One out-of-sample test, run once: fit on outcomes known before {new Date(c.split).toUTCString().slice(5, 16)}, tested on windows from {new Date(c.split).toUTCString().slice(5, 11)} to {new Date(c.test_end).toUTCString().slice(5, 11)} (exclusive), no model change after seeing the result. Each tier gets its longest passing tenor.
            </span>
          </section>

          <section className="sf-box">
            <h2>Why our first pricing failed, and what fixed it</h2>
            <table className="sf-kt"><tbody>
              <tr title={c.v1?.source}><th>v1 · put spread, max loss X</th><td className="bad">Failed: LR {c.v1?.loss_ratio_x20_30_40?.map((x: number) => x.toFixed(2)).join(" / ")} at X = 20/30/40%</td></tr>
              <tr title={c.v2_pool_level?.source}><th>v2 · pool-level dead rule</th><td>Superseded: {Object.entries(c.v2_pool_level?.tenor_by_tier ?? {}).map(([k, v]) => `${k} ${v}`).join("; ")}</td></tr>
              <tr><th>v2 · token-level settlement</th><td className="good">In force (above)</td></tr>
              <tr title="Live, from the devnet vault (SPEC 6.11)"><th>Live vault coverage ratio</th><td>{cover == null ? "—" : (cover >= 100 ? cover.toFixed(0) : cover.toFixed(2)) + "×"}</td></tr>
            </tbody></table>
            <span className="sf-src" style={{ padding: "0 24px 18px", display: "block" }}>
              Sample: {c.sample?.pools?.toLocaleString("en-US")} pools ({c.sample?.range}; plus {c.sample?.extra_pools} from {c.sample?.extra}; plus {c.sample?.core_pools} Core pools), {c.sample?.ever_eligible} ever eligible, {c.sample?.state_windows?.toLocaleString("en-US")} state windows. Settlement: {c.settlement}.
              {" "}Sources: {(c.sample?.sources ?? []).join(" · ")}. Generated {new Date(c.generated_at).toLocaleString("en-US")} · data/calibration_v3.json.
            </span>
          </section>
        </>
      )}
    </>
  );
}
