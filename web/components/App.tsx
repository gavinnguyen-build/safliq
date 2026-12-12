"use client";

import { WalletMultiButton } from "@solana/wallet-adapter-react-ui";
import { span } from "@/lib/i18n";
import { pct, px, usd } from "@/lib/format";
import { CLUSTER, RPC_URL, TABS, explorer, useParachute } from "./useParachute";
import { Monogram } from "./Monogram";
import { Protect } from "./Protect";
import { Covers } from "./Covers";
import { Markets } from "./Markets";
import { Vault } from "./Vault";

export function App() {
  const s = useParachute();
  const { t } = s;
  const banner = s.vaultMissing
    ? { kind: "bad", text: t.bannerNotDeployed }
    : s.apiDown
      ? { kind: "warn", text: t.bannerApi }
      : s.oracleStale
        ? { kind: "warn", text: t.bannerOracle }
        : s.priceStatus?.shockActive
          ? { kind: "warn", text: t.bannerShock(s.priceStatus.shock.pct) }
          : null;
  const openCount = s.covers.filter((c) => c.status === 0 && (!s.now || s.now <= c.expiresAt)).length;

  return (
    <div className="shell">
      <header className="top">
        <div className="brand">
          <Monogram size={22} />
          <span>Parachute</span>
        </div>
        <nav className="nav">
          {TABS.map((k) => (
            <button key={k} className={s.tab === k ? "on" : ""} onClick={() => s.go(k)}>
              {t.tabs[k]}
              {k === "covers" && openCount > 0 && <span className="count">{openCount}</span>}
            </button>
          ))}
        </nav>
        <div className="ticker">
          <div className="sym"><span className="coin">S</span>SOL-PERP</div>
          <div className="tk"><span>{t.mark}</span><b className="num">{s.spot ? px(s.spot) : "—"}</b></div>
          {s.change !== null && s.changeWindow >= 60 && (
            <div className="tk">
              <span>{t.change(span(s.changeWindow).split(" ")[0])}</span>
              <b className={"num " + (s.change >= 0 ? "long" : "short")}>{s.change >= 0 ? "+" : ""}{pct(s.change, 2)}</b>
            </div>
          )}
          <div className="tk"><span>{t.sigma}</span><b className="num">{pct(s.sigma)}</b></div>
          <div className="tk"><span>{t.util}</span><b className="num">{pct(s.util)} <i>/ {pct(s.maxUtil, 0)}</i></b></div>
        </div>
        <div className="top-right">
          <span className={"net" + (s.oracleStale || s.apiDown ? " stale" : "")} title={RPC_URL.replace(/\?.*/, "")}>{CLUSTER}</span>
          {s.connected && (
            <button className="btn ghost sm num" onClick={s.faucet} disabled={!!s.busy} title={t.faucetTip}>
              {usd(s.usdc, 0)} <span className="plus">{s.busy === "faucet" ? "…" : "+"}</span>
            </button>
          )}
          <button className="btn ghost sm sq" onClick={s.switchLang} aria-label="Language">{s.lang === "vi" ? "EN" : "VI"}</button>
          <WalletMultiButton />
        </div>
      </header>
      {banner && <div className={"banner " + banner.kind}>{banner.text}</div>}

      <main key={s.tab} className="view">
        {s.tab === "protect" && <Protect s={s} />}
        {s.tab === "covers" && <Covers s={s} />}
        {s.tab === "markets" && <Markets s={s} />}
        {s.tab === "earn" && <Vault s={s} />}
      </main>

      <div className="toasts" aria-live="polite">
        {s.toasts.map((x) => (
          <div key={x.id} className={"toast " + (x.kind ?? "")}>
            <b>{x.title}</b>
            <span>{x.body}</span>
            {x.sig && <a href={explorer(x.sig)} target="_blank" rel="noreferrer">{t.viewTx}</a>}
          </div>
        ))}
      </div>
    </div>
  );
}
