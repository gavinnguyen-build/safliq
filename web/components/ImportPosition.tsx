"use client";

import { useState } from "react";
import { api, type VenuePosition } from "@/lib/api";
import type { T } from "@/lib/i18n";

const usd = (n: number) => "$" + n.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const VENUE: Record<string, string> = { jupiter: "Jupiter", phoenix: "Phoenix" };

/** Reads a wallet's real SOL perp positions (Jupiter Perps, Phoenix; mainnet, read-only) and fills the cover form. */
export function ImportPosition({ t, connected, onPick }: {
  t: (typeof T)["en"];
  connected?: string;
  onPick: (p: VenuePosition) => void;
}) {
  const [wallet, setWallet] = useState("");
  const [busy, setBusy] = useState(false);
  const [list, setList] = useState<VenuePosition[] | null>(null);
  const [err, setErr] = useState("");
  const [picked, setPicked] = useState("");

  async function look(w: string) {
    if (!w) return;
    setBusy(true);
    setErr("");
    try {
      const r = await api.positions(w);
      setList(r.positions);
      const failed = Object.keys(r.errors ?? {});
      if (failed.length) setErr(t.impPartial(failed.map((v) => VENUE[v] ?? v).join(", ")));
    } catch (e) {
      setList(null);
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <details className="import">
      <summary>{t.impTitle}</summary>
      <p className="imp-desc">{t.impDesc}</p>
      <div className="imp-search">
        <input placeholder={t.impPlaceholder} value={wallet} onChange={(e) => setWallet(e.target.value.trim())} spellCheck={false} />
        {connected && !wallet && <button className="btn ghost sm" onClick={() => { setWallet(connected); look(connected); }}>{t.impMine}</button>}
        <button className="btn ghost sm" onClick={() => look(wallet)} disabled={!wallet || busy}>{busy ? "…" : t.impFind}</button>
      </div>
      {err && <div className="imp-note err">{err}</div>}
      {list && list.length === 0 && !err && <div className="imp-note">{t.impNone}</div>}
      {list && list.length > 0 && (
        <div className="imp-list">
          {list.map((p) => (
            <button key={p.venue + p.id} className={"imp-row" + (picked === p.id ? " on" : "")} onClick={() => { setPicked(p.id); onPick(p); }}>
              <span className="badge">{VENUE[p.venue] ?? p.venue}</span>
              <span className={p.side === "long" ? "long" : "short"}>{p.side === "long" ? "Long" : "Short"}</span>
              <span className="num">{p.leverage ? p.leverage.toFixed(1) + "x" : ""}</span>
              <span className="num muted">{usd(p.sizeUsd)}</span>
              <span className="num">{p.liquidation > 0 ? t.impLiq(usd(p.liquidation)) : t.impNoLiq}</span>
            </button>
          ))}
        </div>
      )}
    </details>
  );
}
