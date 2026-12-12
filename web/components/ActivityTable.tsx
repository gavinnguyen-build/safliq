"use client";

import type { ActivityEvent } from "@/lib/api";
import type { Dict } from "@/lib/i18n";
import { USDC } from "@/lib/program";
import { fromMicro, px, usd } from "@/lib/format";
import { explorer } from "./useParachute";

/** The wallet's on-chain history from the backend indexer: deposits, withdrawals, covers bought, payouts. */
export function ActivityTable({ events, t }: { events: ActivityEvent[]; t: Dict }) {
  if (!events.length) return <div className="empty"><span>{t.actNone}</span></div>;
  const label: Record<string, string> = { deposit: t.actDeposit, withdraw: t.actWithdraw, buy: t.actBuy, payout: t.actPayout };
  const incoming = (k: string) => k === "payout" || k === "withdraw";
  return (
    <div className="tw">
      <table className="tbl">
        <thead>
          <tr><th>{t.actWhen}</th><th>{t.actWhat}</th><th>{t.actDetail}</th><th className="r">{t.actAmount}</th><th className="r"></th></tr>
        </thead>
        <tbody>
          {events.map((e) => (
            <tr key={e.sig + e.kind}>
              <td className="num muted">{e.time ? new Date(e.time * 1000).toLocaleString() : "—"}</td>
              <td><span className={"act-kind " + e.kind}>{label[e.kind] ?? e.kind}</span></td>
              <td className="num muted">
                {e.kind === "buy" && <>#{String(e.coverId ?? 0).padStart(4, "0")} · SOL {(e.direction ?? 0) === 0 ? "≤" : "≥"} {px(fromMicro(e.strike ?? 0))} · {usd(fromMicro(e.coverage ?? 0), 0)}{e.feeBps ? ` · ${t.feeShort} ${e.feeBps / 100}%` : ""}</>}
                {e.kind === "payout" && <>#{String(e.coverId ?? 0).padStart(4, "0")} · SOL {px(fromMicro(e.price ?? 0))}</>}
                {(e.kind === "deposit" || e.kind === "withdraw") && <>{(Number(e.shares ?? 0) / USDC).toLocaleString("en-US", { maximumFractionDigits: 2 })} {t.actShares}</>}
              </td>
              <td className={"num r" + (incoming(e.kind) ? " long" : "")}>{incoming(e.kind) ? "+" : "−"}{usd(fromMicro(e.usdc))}</td>
              <td className="r"><a className="muted" href={explorer(e.sig)} target="_blank" rel="noreferrer">↗</a></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
