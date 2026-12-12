"use client";

import { useState } from "react";
import { ImportPosition } from "./ImportPosition";
import { COVER_AMOUNTS, DURATIONS, LEVERAGES, MAX_SLIPPAGE, type P } from "./useParachute";
import { PriceChart } from "./Chart";
import { CoverTable } from "./CoverTable";
import { pct, usd, usdShort } from "@/lib/format";

const BUCKETS = [
  { secs: 60, label: "1m" },
  { secs: 300, label: "5m" },
];

export function Protect({ s }: { s: P }) {
  const { t } = s;
  const [bucket, setBucket] = useState(60);
  const [list, setList] = useState<"open" | "history">("open");
  const live = (c: (typeof s.covers)[number]) => c.status === 0 && (!s.now || s.now <= c.expiresAt);
  const open = s.covers.filter(live);
  const past = s.covers.filter((c) => !live(c));

  const cta = !s.connected
    ? { label: t.connect, onClick: s.openWallet, disabled: false }
    : { label: s.busy === "buy" ? t.sending : t.buy(usd(s.premium)), onClick: s.buy, disabled: !!s.formError || !!s.busy };

  return (
    <div className="trade">
      <section className="trade-main">
        <div className="chart-bar">
          <div className="seg-sm">
            {BUCKETS.map((b) => (
              <button key={b.secs} className={bucket === b.secs ? "on" : ""} onClick={() => setBucket(b.secs)}>{b.label}</button>
            ))}
          </div>
          {s.demoMode && (
            <div className="demo">
              <span className="eyebrow">{t.demo}</span>
              <button className="btn ghost xs num" onClick={() => s.shock(-11)}>−11%</button>
              <button className="btn ghost xs" onClick={() => s.shock(0)}>{t.demoReset}</button>
              <button className="btn ghost xs num" onClick={() => s.shock(11)}>+11%</button>
            </div>
          )}
        </div>
        <PriceChart
          history={s.history}
          bucket={bucket}
          spot={s.spot}
          covers={open}
          liq={s.strikeOk ? s.liq : 0}
          liqLabel={`${t.liquidation} · ${s.spot > 0 ? pct(Math.abs(s.liq - s.spot) / s.spot) : ""}`}
          coverLabel={t.coverLine}
          waiting={t.waiting}
        />

        <div className="subtabs">
          <button className={list === "open" ? "on" : ""} onClick={() => setList("open")}>
            {t.openCovers} {open.length > 0 && <span className="count">{open.length}</span>}
          </button>
          <button className={list === "history" ? "on" : ""} onClick={() => setList("history")}>{t.history}</button>
        </div>
        <div className="cover-list">
        <CoverTable
          covers={list === "open" ? open : past}
          spot={s.spot}
          now={s.now}
          t={t}
          empty={s.connected ? t.noCovers : t.eConnect}
          action={s.connected ? undefined : { label: t.connect, onClick: s.openWallet }}
        />
        </div>
      </section>

      <aside className="ticket">
        <ImportPosition t={t} connected={s.walletKey || undefined} onPick={s.pickPosition} />
        <div className="seg side">
          <button className={"l" + (s.side === "long" ? " on" : "")} onClick={() => { s.setSide("long"); s.setLiqInput(""); }}>Long</button>
          <button className={"s" + (s.side === "short" ? " on" : "")} onClick={() => { s.setSide("short"); s.setLiqInput(""); }}>Short</button>
        </div>

        <div className="field">
          <div className="field-head"><span>{t.leverage}</span><b className="num">{s.lev}×</b></div>
          <div className="chips c5">
            {LEVERAGES.map((l) => (
              <button key={l} className={"num" + (s.lev === l ? " on" : "")} onClick={() => { s.setLev(l); s.setLiqInput(""); }}>{l}×</button>
            ))}
          </div>
        </div>

        <label className="row-input">
          <span>{t.entry}</span>
          <input
            className="num"
            inputMode="decimal"
            value={s.entryInput === "" ? (s.spot ? s.spot.toFixed(2) : "") : s.entryInput}
            onChange={(e) => { s.setEntryInput(e.target.value); s.setLiqInput(""); }}
          />
        </label>
        <label className={"row-input liq" + (s.strikeOk || !s.spot ? "" : " bad")} title={t.liqHint}>
          <span>
            {t.liqPx}
            {s.liqInput === ""
              ? <em className="badge">{t.auto}</em>
              : <button type="button" className="badge btnlike" onClick={() => s.setLiqInput("")}>{t.auto} ↺</button>}
          </span>
          <input
            className="num"
            inputMode="decimal"
            value={s.liqInput === "" ? (s.computedLiq ? s.computedLiq.toFixed(2) : "") : s.liqInput}
            onChange={(e) => s.setLiqInput(e.target.value)}
          />
        </label>

        <div className="field">
          <div className="field-head"><span>{t.cover}</span></div>
          <div className="chips c4">
            {COVER_AMOUNTS.map((a) => (
              <button key={a} className={"num" + (s.coverage === a ? " on" : "")} onClick={() => s.setCoverage(a)}>{usd(a, 0)}</button>
            ))}
          </div>
        </div>

        <div className="field">
          <div className="field-head"><span>{t.expires}</span></div>
          <div className="chips c4">
            {DURATIONS.map((d) => (
              <button key={d.secs} className={s.duration === d.secs ? "on" : ""} onClick={() => s.setDuration(d.secs)}>{d.label}</button>
            ))}
          </div>
        </div>

        <dl className="facts">
          <div><dt>{t.touchProb}</dt><dd className="num">{pct(s.prob, 2)}</dd></div>
          <div><dt>{t.premiumRate}</dt><dd className="num">{pct(s.q, 2)}</dd></div>
          <div title={t.slippageHint}><dt>{t.maxSlippage}</dt><dd className="num">{pct(MAX_SLIPPAGE, 0)}</dd></div>
          <div title={s.nextTier ? t.nextTier(usdShort(s.nextTier.at - s.volume), s.nextTier.bps / 100) : undefined}>
            <dt>{t.platformFee}</dt><dd className="num">{s.feeBps / 100}% <span className="muted">{t.ofPremium}</span></dd>
          </div>
        </dl>

        <div className="quote">
          <div><span>{t.youPay}</span><b className="num">{usd(s.premium)}</b></div>
          <div><span>{t.payoutOnTouch}</span><b className="num acc">{usd(s.coverage, 0)}</b></div>
        </div>

        <button className="btn primary block" onClick={cta.onClick} disabled={cta.disabled}>{cta.label}</button>
        {s.connected && s.formError && (
          <p className="form-err">
            {s.formError}
            {s.formError === t.eBalance && <button className="link" onClick={s.faucet}>{t.getUsdc}</button>}
          </p>
        )}
        <div className="ticket-foot num"><span>{t.collat}</span><span>{t.settles}</span></div>
      </aside>
    </div>
  );
}
