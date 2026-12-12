"use client";

import type { CoverRow } from "@/lib/api";
import { span, type Dict } from "@/lib/i18n";
import { fromMicro, pct, px, usd } from "@/lib/format";
import { Monogram } from "./Monogram";

export type CoverStatus = "active" | "near" | "paid" | "expired";

/** Fraction of the way from the purchase spot to the strike, 0..1. */
export function progressToStrike(c: CoverRow, spot: number) {
  const strike = fromMicro(c.strike), start = fromMicro(c.spotAtPurchase);
  if (c.status === 1) return 1;
  if (c.status !== 0 || !(spot > 0)) return 0;
  const total = Math.abs(start - strike) || 1;
  return Math.min(1, Math.max(0, 1 - Math.abs(spot - strike) / total));
}

export function coverStatus(c: CoverRow, spot: number, now = 0): CoverStatus {
  if (c.status === 1) return "paid";
  // settle_cover requires now <= expires_at, so a cover past expiry cannot pay
  // even before the keeper flips it to expired.
  if (c.status !== 0 || (now > 0 && now > c.expiresAt)) return "expired";
  const d = spot > 0 ? Math.abs(spot - fromMicro(c.strike)) / spot : 1;
  return d < 0.02 ? "near" : "active";
}

export function CoverTable({ covers, spot, now, t, full, empty, action }: {
  covers: CoverRow[];
  spot: number;
  now: number;
  t: Dict;
  /** Covers page layout: id column and progress bar. */
  full?: boolean;
  empty: string;
  action?: { label: string; onClick: () => void };
}) {
  if (!covers.length) {
    return (
      <div className="empty">
        <Monogram size={22} color="var(--line-2)" />
        <span>{empty}</span>
        {action && <button className="btn ghost sm" onClick={action.onClick}>{action.label}</button>}
      </div>
    );
  }
  const label = { active: t.stActive, near: t.stNear, paid: t.stPaid, expired: t.stExpired };
  return (
    <div className="tw">
      <table className="tbl">
        <thead>
          <tr>
            <th>{full ? "#" : t.position}</th>
            <th>{t.strike}</th>
            <th>{full ? t.toStrike : t.distance}</th>
            <th className="r">{t.payout}</th>
            <th className="r">{t.premium}</th>
            <th className="r">{t.expiresIn}</th>
            <th className="r">{t.status}</th>
          </tr>
        </thead>
        <tbody>
          {covers.map((c) => {
            const long = c.direction === 0;
            const strike = fromMicro(c.strike);
            const dist = spot > 0 ? Math.abs(spot - strike) / spot : 0;
            const st = coverStatus(c, spot, now);
            const prog = progressToStrike(c, spot);
            const exp =
              c.status === 0 && now <= c.expiresAt ? span(c.expiresAt - now)
                : c.status === 1 ? "—"
                  : new Date(c.expiresAt * 1000).toLocaleDateString("en-US", { month: "short", day: "numeric" });
            return (
              <tr key={c.id}>
                <td>
                  {full && <span className="num id">{String(c.id).padStart(4, "0")}</span>}
                  <span className={full ? "muted" : long ? "long" : "short"}>{long ? "Long" : "Short"}</span>
                  {!full && <span className="muted"> SOL</span>}
                </td>
                <td className="num">{px(strike)}</td>
                <td>
                  {full ? (
                    <div className="tostrike">
                      <span className={"bar" + (st === "near" || st === "paid" ? " hot" : "")}><i style={{ width: `${prog * 100}%` }} /></span>
                      <span className="num muted">{c.status === 0 ? pct(dist) : "—"}</span>
                    </div>
                  ) : (
                    <span className="num muted">{c.status === 0 ? pct(dist) : "—"}</span>
                  )}
                </td>
                <td className="num r">{usd(fromMicro(c.coverage), 0)}</td>
                <td className="num r muted">{usd(fromMicro(c.premium))}</td>
                <td className="num r muted">{exp}</td>
                <td className="r"><span className={"st st-" + st}>{label[st]}</span></td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
