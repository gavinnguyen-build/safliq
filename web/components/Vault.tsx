"use client";

import { useState } from "react";
import type { P } from "./useParachute";
import { fromMicro, pct, usd } from "@/lib/format";

const BIN = 0.04; // 4% of spot per bar
const BINS = 5; // bars on each side of spot

export function Vault({ s }: { s: P }) {
  const { t } = s;
  const [mode, setMode] = useState<"deposit" | "withdraw">("deposit");
  const [amount, setAmount] = useState("1000");
  const amt = Number(amount) || 0;

  // Locked cover by distance from spot: long covers below, short covers above.
  const below = Array(BINS).fill(0), above = Array(BINS).fill(0);
  if (s.spot > 0) {
    for (const c of s.allCovers) {
      if (c.status !== 0) continue;
      const d = (fromMicro(c.strike) - s.spot) / s.spot;
      const i = Math.min(BINS - 1, Math.floor(Math.abs(d) / BIN));
      (d < 0 ? below : above)[i] += fromMicro(c.coverage);
    }
  }
  const bars = [...below.slice().reverse().map((v) => ({ v, long: true })), ...above.map((v) => ({ v, long: false }))];
  const peak = Math.max(1, ...bars.map((b) => b.v));
  const hasExposure = bars.some((b) => b.v > 0);

  const presets = mode === "deposit" ? [250, 500, 1000, 2000] : [0.25, 0.5, 0.75, 1].map((f) => Math.floor(s.withdrawable * f * 100) / 100);
  const lpTake = `${100 - s.maxFeeBps / 100}–${100 - s.maxFeeBps / 200}%`;
  const capPos = Math.min(100, s.maxUtil * 100);
  const err = !s.connected ? "" : !(amt > 0) ? t.eAmount : mode === "deposit" ? (amt > s.usdc ? t.eBalance : "") : amt > s.withdrawable + 0.01 ? t.eWithdrawLocked : "";

  return (
    <div className="page vault">
      <section className="vault-main">
        <header className="hero">
          <h1>{t.vaultTitle}</h1>
          <p>{t.vaultSub}</p>
        </header>

        <div className="kpis c3">
          <div><span>{t.nav}</span><b className="num">{usd(s.nav, 0)}</b></div>
          <div><span>{t.sharePrice}</span><b className="num">{s.sharePrice.toFixed(4)}</b></div>
          <div>
            <span>{t.yourPosition}</span>
            <b className="num">{usd(s.shareValue)}</b>
            {s.lpPnl !== null && (
              <small className={"num " + (s.lpPnl >= 0 ? "long" : "short")} title={t.pnlTip}>{t.pnl} {s.lpPnl >= 0 ? "+" : "−"}{usd(Math.abs(s.lpPnl))}</small>
            )}
          </div>
        </div>

        <div className="lock">
          <div className="lock-head">
            <span>{t.lockedForPayouts}</span>
            <span className="num"><b>{usd(s.locked, 0)}</b> <span className="muted">· {t.ofCap(pct(s.util, 0), pct(s.maxUtil, 0))}</span></span>
          </div>
          <div className="lock-track">
            <i style={{ width: `${Math.min(100, s.util * 100)}%` }} />
            <em style={{ left: `${capPos}%` }} />
          </div>
          <div className="lock-scale num">
            <span>0%</span>
            <span className="acc" style={{ left: `${capPos}%` }}>{t.cap.toUpperCase()}</span>
            <span>100%</span>
          </div>
        </div>

        <div className="expo">
          <div className="expo-head"><h2>{t.exposure}</h2><span className="muted">{t.exposureSub}</span></div>
          {hasExposure ? (
            <>
              <div className="bars">
                {bars.map((b, i) => (
                  <div key={i} className={"bar-col" + (i === BINS ? " spot-gap" : "")}>
                    <i className={b.long ? "long-c" : "short-c"} style={{ height: `${(b.v / peak) * 100}%` }} title={usd(b.v, 0)} />
                  </div>
                ))}
              </div>
              <div className="bars-axis num">
                <span>−{BIN * BINS * 100}%</span><span>−{(BIN * BINS * 50).toFixed(0)}%</span><span>spot</span><span>+{(BIN * BINS * 50).toFixed(0)}%</span><span>+{BIN * BINS * 100}%</span>
              </div>
              <div className="legend"><span><i className="long-c" />{t.longCovers}</span><span><i className="short-c" />{t.shortCovers}</span></div>
            </>
          ) : (
            <div className="empty">{t.noExposure}</div>
          )}
        </div>
      </section>

      <aside className="panel">
        <div className="seg">
          <button className={mode === "deposit" ? "on" : ""} onClick={() => { setMode("deposit"); setAmount("1000"); }}>{t.deposit}</button>
          <button className={mode === "withdraw" ? "on" : ""} onClick={() => { setMode("withdraw"); setAmount((Math.floor(s.withdrawable * 100) / 100).toFixed(2)); }}>{t.withdraw}</button>
        </div>
        <div className="field-head">
          <span>{t.amount}</span>
          <span className="num muted">{mode === "deposit" ? `${t.wallet} ${usd(s.usdc, 0).slice(1)}` : `${t.available} ${usd(s.withdrawable).slice(1)}`}</span>
        </div>
        <label className="amount">
          <input className="num" inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} />
          <span>USDC</span>
        </label>
        <div className="chips c4">
          {presets.map((p, i) => (
            <button key={i} className={"num" + (Number(amount) === p ? " on" : "")} onClick={() => setAmount(String(p))} disabled={mode === "withdraw" && !(s.withdrawable > 0)}>
              {mode === "deposit" ? p.toLocaleString("en-US") : `${(i + 1) * 25}%`}
            </button>
          ))}
        </div>
        <dl className="facts">
          <div>
            <dt>{t.youReceive}</dt>
            <dd className="num">{mode === "deposit" ? `${(amt / (s.sharePrice || 1)).toFixed(2)} pSHARE` : `${usd(amt)} USDC`.replace("$", "")}</dd>
          </div>
          <div><dt>{t.yourShare}</dt><dd className="num">{usd(s.shareValue).slice(1)} USDC</dd></div>
          <div><dt>{t.lpTake}</dt><dd className="num">{lpTake}</dd></div>
        </dl>
        {s.connected ? (
          <button
            className="btn light block"
            disabled={!!err || !!s.busy}
            onClick={() => (mode === "deposit" ? s.deposit(amt) : s.withdraw(amt))}
          >
            {s.busy === mode ? t.sending : mode === "deposit" ? t.deposit : t.withdraw}
          </button>
        ) : (
          <button className="btn light block" onClick={s.openWallet}>{t.connect}</button>
        )}
        {err && <p className="form-err">{err}</p>}
        <p className="note">{t.vaultNote}</p>
      </aside>
    </div>
  );
}
