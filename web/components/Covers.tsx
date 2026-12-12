"use client";

import { useState } from "react";
import type { P } from "./useParachute";
import { CoverTable, coverStatus } from "./CoverTable";
import { ActivityTable } from "./ActivityTable";
import { fromMicro, px, usd, usdShort } from "@/lib/format";
import { FEE_TIER_2 } from "@/lib/program";

type Filter = "all" | "active" | "paid" | "expired";

export function Covers({ s }: { s: P }) {
  const { t } = s;
  const [filter, setFilter] = useState<Filter>("all");
  const rows = s.covers.filter((c) => {
    const st = coverStatus(c, s.spot, s.now);
    return filter === "all" || (filter === "active" ? st === "active" || st === "near" : st === filter);
  });
  const sum = (xs: typeof s.covers, f: (c: (typeof s.covers)[number]) => number) => xs.reduce((a, c) => a + f(c), 0);
  const active = sum(s.covers.filter((c) => c.status === 0 && (!s.now || s.now <= c.expiresAt)), (c) => fromMicro(c.coverage));
  const premiums = sum(s.covers, (c) => fromMicro(c.premium));
  const paid = s.covers.filter((c) => c.status === 1);
  const paidOut = sum(paid, (c) => fromMicro(c.coverage));
  const lastPaid = paid[0];
  const tierTarget = s.nextTier?.at ?? FEE_TIER_2;
  const filters: [Filter, string][] = [["all", t.fAll], ["active", t.stActive], ["paid", t.stPaid], ["expired", t.stExpired]];

  return (
    <div className="page">
      <header className="page-head">
        <h1>{t.coversTitle}</h1>
        <div className="seg-sm">
          {filters.map(([k, l]) => (
            <button key={k} className={filter === k ? "on" : ""} onClick={() => setFilter(k)}>{l}</button>
          ))}
        </div>
      </header>

      <div className="kpis">
        <div><span>{t.activeCover}</span><b className="num">{usd(active, 0)}</b></div>
        <div><span>{t.premiumsPaid}</span><b className="num">{usd(premiums)}</b></div>
        <div><span>{t.paidOut}</span><b className={"num" + (paidOut > 0 ? " acc" : "")}>{usd(paidOut, 0)}</b></div>
        <div>
          <span className="split">{t.feeTier}<em className="num">{usdShort(s.volume)} / {usdShort(tierTarget)}</em></span>
          <b className="num">{s.feeBps / 100}%</b>
          <span className="meter"><i style={{ width: `${Math.min(100, (s.volume / tierTarget) * 100)}%` }} /></span>
        </div>
      </div>

      <CoverTable
        covers={rows}
        spot={s.spot}
        now={s.now}
        t={t}
        full
        empty={s.connected ? t.noCovers : t.eConnect}
        action={s.connected ? { label: t.goProtect, onClick: () => s.go("protect") } : { label: t.connect, onClick: s.openWallet }}
      />

      {lastPaid && (
        <div className="notice">
          <span className="dot acc" />
          <span>
            <span className="num">#{String(lastPaid.id).padStart(4, "0")}</span> {t.paidWord}{" "}
            <b className="num acc">{usd(fromMicro(lastPaid.coverage), 0)}</b>
            <span className="muted"> · {t.touched} {px(fromMicro(lastPaid.strike))}</span>
          </span>
          <button className="btn ghost sm" onClick={() => s.reenter(lastPaid.direction)}>{t.reenter} →</button>
        </div>
      )}

      {s.connected && (
        <section className="activity">
          <div className="expo-head"><h2>{t.actTitle}</h2></div>
          <ActivityTable events={s.activity?.events ?? []} t={t} />
        </section>
      )}
    </div>
  );
}
