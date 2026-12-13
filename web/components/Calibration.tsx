"use client";

import { useEffect, useState } from "react";
import { v3 } from "@/lib/safliq";

/* eslint-disable @typescript-eslint/no-explicit-any */

const TIERS = ["Core", "Established", "Emerging", "New"];

function Reliability({ d }: { d: { predicted_mean_loss: number; realized_mean_loss: number }[] }) {
  const hi = Math.max(...d.map((x) => Math.max(x.predicted_mean_loss, x.realized_mean_loss)), 1e-6) * 1.1;
  const S = 120, P = 6;
  const sx = (v: number) => P + (v / hi) * (S - 2 * P);
  const sy = (v: number) => S - P - (v / hi) * (S - 2 * P);
  return (
    <svg width={S} height={S} viewBox={`0 0 ${S} ${S}`} role="img" aria-label="Predicted versus realized mean loss by decile">
      <rect x="0" y="0" width={S} height={S} rx="10" fill="#0B0712" />
      <line x1={sx(0)} y1={sy(0)} x2={sx(hi)} y2={sy(hi)} stroke="#2E2350" strokeDasharray="3 3" />
      {d.map((x, i) => <circle key={i} cx={sx(x.predicted_mean_loss)} cy={sy(x.realized_mean_loss)} r="3.2" fill={x.realized_mean_loss > x.predicted_mean_loss ? "#FF9EAD" : "#A897FF"} />)}
    </svg>
  );
}

export function Calibration() {
  const [c, setC] = useState<any>();
  const [err, setErr] = useState("");
  useEffect(() => {
    v3.calibration().then(setC, (e) => setErr((e as Error).message));
  }, []);
  if (err) return <div className="sf-banner bad">{err}</div>;
  if (!c) return <div className="sf-skel" />;
  const res: any[] = c.results ?? [];
  return (
    <>
      <div className="sf-head"><h1>Calibration</h1></div>
      <p className="muted" style={{ margin: "-12px 0 0", maxWidth: 860 }}>
        Each tier&apos;s cover tenor comes from one out-of-sample test, run once: the model is fit on outcomes known before {new Date(c.split).toUTCString().slice(5, 16)},
        tested on windows starting {new Date(c.split).toUTCString().slice(5, 11)} up to {new Date(c.test_end).toUTCString().slice(5, 11)} (exclusive), with no change after seeing the result.
        A tenor passes when the loss ratio (payouts ÷ premiums, before subsidy, c = 30%) is at most 0.9 and no age bucket is above 1.0. Each tier gets its longest passing tenor.
      </p>
      {c.experimental && <div className="sf-banner warn">No tier passed: cover ships as Experimental, capped at $100 per market.</div>}

      <div className="sf-kv">
        {TIERS.map((t) => {
          const d = c.tenor_by_tier?.[t] ?? {};
          return (
            <div key={t}>
              <span className="l">{t}</span>
              <span className={"v " + (d.tenor_sec ? "good" : "muted")}>{d.tenor_sec ? d.tenor : "No cover"}</span>
              <span className="s">
                {d.tenor_sec ? `LR ${d.loss_ratio?.toFixed(2)} on ${d.test_pools} test pools` : "LP stays open"}
                {d.coverage_cap_usd ? ` · capped at $${d.coverage_cap_usd} per market (fewer than 10 test pools)` : ""}
              </span>
            </div>
          );
        })}
      </div>

      <section className="sf-panel" style={{ padding: 0, gap: 0, overflow: "hidden" }}>
        <h2 style={{ padding: "18px 22px" }}>Test results by tier and tenor</h2>
        <table className="sf-table">
          <thead><tr><th>Tier</th><th>Tenor</th><th className="r">Windows sold</th><th className="r">Pools</th><th className="r">Loss ratio</th><th>By age bucket</th><th className="r">Mean k</th><th>Verdict</th><th>Predicted vs realized</th></tr></thead>
          <tbody>
            {res.map((r) => (
              <tr key={r.tier + r.tenor}>
                <td>{r.tier}</td>
                <td>{r.tenor}</td>
                <td className="r">{r.sold?.windows?.toLocaleString("en-US")}</td>
                <td className="r">{r.test_pools ?? r.pools ?? "—"}</td>
                <td className={"r " + (r.sold?.loss_ratio <= 0.9 ? "good" : "bad")}>{r.sold?.loss_ratio?.toFixed(3)}</td>
                <td>{Object.entries(r.by_age_bucket ?? {}).map(([k, v]: [string, any]) => `${k} ${v.loss_ratio?.toFixed(2)} (${v.windows})`).join(", ")}</td>
                <td className="r">{r.mean_k?.toFixed(2)}</td>
                <td className={r.pass ? "good" : "bad"}>{r.pass ? "Pass" : r.why}</td>
                <td>{r.reliability_deciles && <Reliability d={r.reliability_deciles} />}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section className="sf-panel">
        <h2>Sample</h2>
        <span className="muted">
          {c.sample?.pools?.toLocaleString("en-US")} pools ({c.sample?.range}; plus {c.sample?.extra_pools} pools from {c.sample?.extra}; plus {c.sample?.core_pools} Core pools), {c.sample?.ever_eligible} ever eligible,
          {" "}{c.sample?.state_windows?.toLocaleString("en-US")} state windows. Settlement: {c.settlement}.
        </span>
        <span className="sf-src">Sources: {(c.sample?.sources ?? []).join(" · ")}</span>
        <span className="sf-src">Generated {new Date(c.generated_at).toLocaleString("en-US")} · data/calibration_v3.json · docs/m2/validate-v2-token-2026-12-13.txt</span>
      </section>

      <section className="sf-panel">
        <h2>History</h2>
        <table className="sf-table"><tbody>
          <tr><th>v1 (put spread, max loss X)</th><td className="bad">Failed: loss ratio {c.v1?.loss_ratio_x20_30_40?.map((x: number) => x.toFixed(2)).join(" / ")} at X = 20/30/40%</td><td className="sf-src">{c.v1?.source}</td></tr>
          <tr><th>v2, pool-level dead rule</th><td className="warn">Superseded: {Object.entries(c.v2_pool_level?.tenor_by_tier ?? {}).map(([k, v]) => `${k} ${v}`).join("; ")}</td><td className="sf-src">{c.v2_pool_level?.source}</td></tr>
          <tr><th>v2, token-level settlement</th><td className="good">In force (above)</td><td className="sf-src">docs/m2/validate-v2-token-2026-12-13.txt</td></tr>
        </tbody></table>
      </section>
    </>
  );
}
