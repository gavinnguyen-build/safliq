"use client";

import { useState } from "react";
import { touchProbability, yesPrice } from "@/lib/pricing";
import { USDC } from "@/lib/program";
import { span } from "@/lib/i18n";
import { cents, clock, pct, px, usd } from "@/lib/format";
import { DURATIONS, type Market, type P } from "./useParachute";

const MOVES = [5, 10, 15];

export function standardMarkets(spot: number, durationSecs: number): Market[] {
  if (!(spot > 0)) return [];
  const mk = (direction: 0 | 1, m: number): Market => ({
    key: `${direction ? "u" : "d"}${m}-${durationSecs}`,
    direction,
    movePct: m,
    strike: +(spot * (1 + (direction ? m : -m) / 100)).toFixed(2),
    durationSecs,
  });
  return [...MOVES.map((m) => mk(0, m)), ...MOVES.map((m) => mk(1, m))];
}

export function Markets({ s }: { s: P }) {
  const { t } = s;
  const [duration, setDuration] = useState(86_400);
  const [selected, setSelected] = useState("d5");
  const [stakeInput, setStakeInput] = useState("10");
  const stake = Number(stakeInput) || 0;
  const dLabel = DURATIONS.find((d) => d.secs === duration)?.label ?? "";
  const days = duration / 86_400;
  const markets = standardMarkets(s.spot, duration).map((m) => ({
    ...m,
    q: yesPrice(s.spot, m.strike, days, s.sigma, s.util),
    prob: touchProbability(s.spot, m.strike, days, s.sigma),
  }));
  const m = markets.find((x) => x.key.startsWith(selected + "-")) ?? markets[0];

  const coverage = m ? Math.floor((stake / m.q) * 100) / 100 : 0;
  const premium = m ? coverage * m.q : 0;
  const disabledReason = s.vaultMissing ? t.eNotDeployed : s.oracleStale ? t.eOracle : "";
  const err = !s.connected ? "" : disabledReason || (!(stake >= 1) ? t.eMinCover : stake > s.usdc ? t.eBalance : coverage > s.capacity ? t.eCapacity(usd(Math.max(0, s.capacity), 0)) : "");
  const log = s.history.slice(-4).reverse();
  const lastTick = s.history.length ? s.now - s.history[s.history.length - 1].t : null;

  return (
    <div className="page market">
      <section className="mk-list">
        <header className="page-head tight">
          <div>
            <h1>{t.mkTitle}</h1>
            <p className="muted">{t.mkSub}</p>
          </div>
        </header>
        <div className="seg-sm stretch">
          {DURATIONS.map((d) => (
            <button key={d.secs} className={duration === d.secs ? "on" : ""} onClick={() => setDuration(d.secs)}>{d.label}</button>
          ))}
        </div>
        <div className="mk-rows">
          <div className="mk-rows-head"><span>{t.position}</span><span>YES</span></div>
          {markets.map((x) => {
            const id = x.key.split("-")[0];
            return (
              <button key={x.key} className={"mk-row" + (m && x.key === m.key ? " on" : "")} onClick={() => setSelected(id)}>
                <span>
                  <b className="num">SOL {x.direction ? "≥" : "≤"} {px(x.strike)}</b>
                  <small className="num">{x.direction ? "+" : "−"}{x.movePct}% · {dLabel}</small>
                </span>
                <span className={"num" + (x.q >= 0.2 ? " acc" : "")}>{cents(x.q)}</span>
              </button>
            );
          })}
        </div>
      </section>

      {m ? (
        <section className="mk-detail">
          <div className="eyebrow num">TOUCH · PYTH SOL/USD · {dLabel.toUpperCase()}</div>
          <h2 className="question num">{t.mkQ(m.direction ? "≥" : "≤", px(m.strike), dLabel)}</h2>

          <div className="yesno">
            <div><span className="split">YES<em>{t.trader}</em></span><b className="num acc">{cents(m.q)}</b></div>
            <div><span className="split">NO<em>{t.lpVault}</em></span><b className="num">{cents(1 - m.q)}</b></div>
          </div>
          <div className="prob-track"><i style={{ width: `${Math.min(100, m.q * 100)}%` }} /></div>

          <div className="kpis c4 flat">
            <div><span>{t.spot}</span><b className="num">{px(s.spot)}</b></div>
            <div><span>{t.distance}</span><b className="num">{m.direction ? "+" : "−"}{m.movePct.toFixed(1)}%</b></div>
            <div><span>{t.chance}</span><b className="num">{pct(m.prob)}</b></div>
            <div><span>{t.winsIfHit}</span><b className="num">{stake >= 1 ? usd(coverage, 0) : "—"}</b></div>
          </div>

          <div className="bet">
            <label className="amount sm">
              <span className="pre">{t.stake}</span>
              <input className="num" inputMode="decimal" value={stakeInput} onChange={(e) => setStakeInput(e.target.value)} />
              <span>USDC</span>
            </label>
            {s.connected ? (
              <>
                <button className="btn primary" disabled={!!err || !!s.busy} onClick={() => s.betYes(m, stake, coverage, premium)}>
                  {s.busy === "yes-" + m.key ? t.sending : t.buyYes(cents(m.q))}
                </button>
                <button className="btn ghost" disabled={!!err || !!s.busy} onClick={() => s.betNo(stake)}>
                  {s.busy === "deposit" ? t.sending : t.backNo}
                </button>
              </>
            ) : (
              <button className="btn primary" onClick={s.openWallet}>{t.connect}</button>
            )}
          </div>
          {err ? <p className="form-err left">{err}</p> : <p className="note">{t.mkNote}</p>}

          <div className="keeper">
            <div className="keeper-head">
              <span>{t.keeper}</span>
              <span className={"live num" + (s.oracleStale ? " stale" : "")}>{t.live}{lastTick !== null ? ` · ${span(lastTick)}` : ""}</span>
            </div>
            {log.map((p) => (
              <div key={p.t} className="keeper-row num">
                <span className="muted">{clock(p.t)}</span>
                <span className="muted">update_price</span>
                <span>{px(p.price / USDC)}</span>
              </div>
            ))}
          </div>
        </section>
      ) : (
        <section className="mk-detail"><div className="empty">{t.waiting}</div></section>
      )}
    </div>
  );
}
