"use client";

import { useEffect, useMemo, useState } from "react";
import { v3 } from "@/lib/safliq";
import { Alert, PageHead } from "./Shell";

/* eslint-disable @typescript-eslint/no-explicit-any */

const TIERS = ["Core", "Established", "Emerging", "New"];
const AGE: Record<string, string> = { "<1d": "Under 1 day", "1-3d": "1–3 days", "3-14d": "3–14 days", ">14d": "Over 14 days" };
const SCALE = 1.5;

function Scatter({ d }: { d: { windows: number; predicted_mean_loss: number; realized_mean_loss: number }[] }) {
  const W = 760, H = 320, L = 56, B = 36, T = 12, R = 12;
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
      <line x1={X(0)} y1={Y(0)} x2={X(hi)} y2={Y(hi)} stroke="#3A2E63" strokeDasharray="5 5" />
      <text x={X(hi) - 4} y={Y(hi) + 16} fill="#7E7898" fontSize="11" textAnchor="end">perfect calibration</text>
      {d.map((x, i) => (
        <circle key={i} cx={X(x.predicted_mean_loss)} cy={Y(x.realized_mean_loss)} r={5 + 9 * Math.sqrt(x.windows / maxW)} fill={x.realized_mean_loss > x.predicted_mean_loss ? "#FF8A9B" : "#836EF9"} fillOpacity=".75" stroke="#0B0712">
          <title>{`Decile ${i + 1}: ${x.windows} windows · predicted ${pct(x.predicted_mean_loss)} · realized ${pct(x.realized_mean_loss)} of V0`}</title>
        </circle>
      ))}
      <text x={(L + W) / 2} y={H - 2} fill="#A9A4C2" fontSize="12" textAnchor="middle">Predicted mean payout (share of V0)</text>
    </svg>
  );
}

function Bar({ label, lr, n, limit }: { label: string; lr: number; n: number; limit: number }) {
  const bad = lr > limit;
  const col = bad ? "#FFB07A" : "#836EF9";
  return (
    <div className="sf-lrbar" title={`${n.toLocaleString("en-US")} test windows · limit ${limit}`}>
      <div className="h"><span>{label} <span className="sf-src">{n.toLocaleString("en-US")} windows</span></span><span style={{ color: col }}>{lr.toFixed(2)}</span></div>
      <div className="track">
        <div className="ok" style={{ width: `${(0.9 / SCALE) * 100}%` }} />
        <div className="lim" style={{ left: `${(1 / SCALE) * 100}%` }} />
        <div className="fill" style={{ width: `${Math.min(100, (lr / SCALE) * 100)}%`, background: col }} />
      </div>
    </div>
  );
}

export function Calibration() {
  const [c, setC] = useState<any>();
  const [err, setErr] = useState("");
  const [tier, setTier] = useState("Core");
  const [tenor, setTenor] = useState("");
  useEffect(() => {
    v3.calibration().then((x) => {
      setC(x);
      const t = x?.tenor_by_tier?.Core?.tenor;
      if (t && t !== "no cover") setTenor(t);
    }, (e) => setErr((e as Error).message));
  }, []);
  const res: any[] = useMemo(() => c?.results ?? [], [c]);
  const tenors = res.filter((r) => r.tier === tier).map((r) => r.tenor as string);
  const r = res.find((x) => x.tier === tier && x.tenor === tenor) ?? res.find((x) => x.tier === tier);

  const pickTier = (t: string) => {
    setTier(t);
    const inForce = c?.tenor_by_tier?.[t]?.tenor;
    const list = res.filter((x) => x.tier === t).map((x) => x.tenor);
    setTenor(list.includes(inForce) ? inForce : list[list.length - 1] ?? "");
  };

  const selector = c && (
    <div style={{ display: "flex", gap: 10, flexWrap: "wrap" }}>
      <div className="sf-tabs">{TIERS.map((t) => <button key={t} className={tier === t ? "on" : ""} onClick={() => pickTier(t)}>{t}</button>)}</div>
      <div className="sf-tabs">{tenors.map((t) => <button key={t} className={r?.tenor === t ? "on" : ""} onClick={() => setTenor(t)}>{t} term</button>)}</div>
    </div>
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
            <div><span className="l">Pools in test</span><span className="v">{(r.test_pools ?? r.pools ?? 0).toLocaleString("en-US")}</span></div>
            <div><span className="l">Test windows sold</span><span className="v">{r.sold.windows.toLocaleString("en-US")}</span></div>
            <div><span className="l">Windows that paid</span><span className="v" style={{ color: "#FFB07A" }}>{((r.sold.windows_paid / Math.max(1, r.sold.windows)) * 100).toFixed(0)}%</span></div>
            <div title="Payouts ÷ premiums, before subsidy, c = 30%">
              <span className="l">Loss ratio · {r.pass ? "pass" : "fail"}</span>
              <span className="v" style={{ color: r.pass ? "#6EE7B0" : "#FF9EAD" }}>{r.sold.loss_ratio.toFixed(2)}</span>
            </div>
          </div>

          <section className="sf-panel" style={{ gap: 14 }}>
            <div className="sf-row" style={{ alignItems: "center" }}>
              <h2 style={{ fontSize: 15 }}>Predicted vs realized payout rate · {tier} {r.tenor}</h2>
              <span className="sf-src">dot size = windows · pink = realized above predicted</span>
            </div>
            {r.reliability_deciles ? <Scatter d={r.reliability_deciles} /> : <span className="sf-src">No deciles for this cell.</span>}
          </section>

          <section className="sf-panel" style={{ gap: 18 }}>
            <div className="sf-row" style={{ alignItems: "center" }}>
              <h2 style={{ fontSize: 15 }}>Loss ratio by pool age</h2>
              <span className="sf-src">pass: overall ≤ 0.9 and every age bucket ≤ 1.0</span>
            </div>
            <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
              {Object.entries(r.by_age_bucket ?? {}).map(([k, v]: [string, any]) => <Bar key={k} label={AGE[k] ?? k} lr={v.loss_ratio} n={v.windows} limit={1} />)}
              <Bar label="All windows" lr={r.sold.loss_ratio} n={r.sold.windows} limit={0.9} />
            </div>
            <div className="sf-lrscale"><span style={{ left: 0 }}>0</span><span style={{ left: `${(0.9 / SCALE) * 100}%`, transform: "translateX(-50%)" }}>0.9</span><span style={{ left: `${(1 / SCALE) * 100}%`, transform: "translateX(-50%)" }}>1.0</span><span style={{ right: 0 }}>1.5</span></div>
            <span className="sf-src">{r.pass ? `Pass. Mean k ${r.mean_k?.toFixed(2)}.` : `Fail: ${r.why}. Mean k ${r.mean_k?.toFixed(2)}.`}</span>
          </section>
        </>
      )}

      {c && (
        <>
          <section className="sf-box">
            <h2>Tenor in force by tier</h2>
            <table className="sf-kt"><tbody>
              {TIERS.map((t) => {
                const d = c.tenor_by_tier?.[t] ?? {};
                return (
                  <tr key={t}>
                    <th>{t}</th>
                    <td className={d.tenor_sec ? "good" : ""}>
                      {d.tenor_sec ? `${d.tenor} · LR ${d.loss_ratio?.toFixed(2)} on ${d.test_pools} test pools` : "No cover · LP stays open"}
                      {d.coverage_cap_usd ? ` · capped at $${d.coverage_cap_usd} per market (fewer than 10 test pools)` : ""}
                    </td>
                  </tr>
                );
              })}
            </tbody></table>
            <span className="sf-src" style={{ padding: "0 24px 18px", display: "block" }}>
              One out-of-sample test, run once: fit on outcomes known before {new Date(c.split).toUTCString().slice(5, 16)}, tested on windows from {new Date(c.split).toUTCString().slice(5, 11)} to {new Date(c.test_end).toUTCString().slice(5, 11)} (exclusive), no model change after seeing the result. Each tier gets its longest passing tenor.
            </span>
          </section>

          <section className="sf-box">
            <h2>History</h2>
            <table className="sf-kt"><tbody>
              <tr title={c.v1?.source}><th>v1 · put spread, max loss X</th><td className="bad">Failed: LR {c.v1?.loss_ratio_x20_30_40?.map((x: number) => x.toFixed(2)).join(" / ")} at X = 20/30/40%</td></tr>
              <tr title={c.v2_pool_level?.source}><th>v2 · pool-level dead rule</th><td>Superseded: {Object.entries(c.v2_pool_level?.tenor_by_tier ?? {}).map(([k, v]) => `${k} ${v}`).join("; ")}</td></tr>
              <tr><th>v2 · token-level settlement</th><td className="good">In force (above)</td></tr>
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
