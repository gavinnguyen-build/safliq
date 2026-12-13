"use client";

import { useCallback, useEffect, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { PublicKey } from "@solana/web3.js";
import { COVER_STATUS, fmtPx, fmtUsd, prov, usdc, v3, type PositionRow } from "@/lib/safliq";
import { buildClose, buildSwapBack, tokenBalance } from "@/lib/tx";
import { useApp } from "./Shell";

function left(s: number) {
  if (s <= 0) return "expired";
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h > 0 ? `${h}h ${m}m left` : `${m}m left`;
}

export function Positions() {
  const wallet = useWallet();
  const app = useApp();
  const { connection } = useConnection();
  const [rows, setRows] = useState<PositionRow[]>([]);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const [priceErr, setPriceErr] = useState("");
  const [now, setNow] = useState(() => Date.now() / 1000);
  const owner = wallet.publicKey?.toBase58();

  const load = useCallback(() => {
    if (!owner) return;
    v3.positions(owner).then(
      (r) => { setRows((r.covers ?? []).sort((a, b) => b.cover.CreatedAt - a.cover.CreatedAt)); setPriceErr(r.price_error ?? ""); setErr(""); },
      (e) => setErr((e as Error).message),
    );
  }, [owner]);
  // Which DLMM positions still exist (Withdraw is offered only for those).
  useEffect(() => {
    const keys = [...new Set(rows.map((r) => r.cover.Position))];
    if (!keys.length) return;
    connection.getMultipleAccountsInfo(keys.map((k) => new PublicKey(k))).then(
      (infos) => setOpen(Object.fromEntries(keys.map((k, i) => [k, !!infos[i]]))),
      () => {},
    );
  }, [rows, connection, app.usdc]);

  const withdraw = async (r: PositionRow, renew = false) => {
    const dep = app.cfg?.deployment;
    if (!dep || !wallet.publicKey) return;
    const m = Object.values(dep.markets).find((x) => x.lb_pair === r.market.lb_pair);
    if (!m) return;
    if (r.cover.Status === 0 && !window.confirm(
      "This cover is still active. Closing the position now voids it at settlement: no payout, and the premium is not refunded. Withdraw anyway?",
    )) return;
    setBusy(r.cover.Position);
    try {
      const mint = new PublicKey(m.test_mint);
      const before = await tokenBalance(connection, mint, wallet.publicKey);
      for (const tx of await buildClose(connection, wallet.publicKey, m, new PublicKey(r.cover.Position))) {
        await app.sendTx(tx, "Liquidity removed, position closed");
      }
      const got = (await tokenBalance(connection, mint, wallet.publicKey)) - before;
      if (got > 0n) {
        const sb = await buildSwapBack(connection, dep, wallet.publicKey, m, got);
        await app.sendTx(sb.tx, `Swapped back to tUSDC (fee ${fmtUsd(Number(sb.fee) / 1e6)})`);
      }
      load();
      if (renew) window.location.hash = `#/plan/${r.market.mainnet_pool}`;
    } catch (e) {
      app.toast({ kind: "bad", title: "Withdraw failed", body: (e as Error).message });
    } finally {
      setBusy("");
    }
  };

  useEffect(() => {
    load();
    const t = setInterval(load, 15_000);
    const c = setInterval(() => setNow(Date.now() / 1000), 1000);
    return () => { clearInterval(t); clearInterval(c); };
  }, [load]);

  return (
    <>
      <div className="sf-head"><h1>Positions</h1></div>
      {!owner && <div className="sf-banner info">Connect a wallet to see your covered positions.</div>}
      {err && <div className="sf-banner bad">{err}</div>}
      {priceErr && <div className="sf-banner warn">Live price unavailable: {priceErr}</div>}
      {owner && rows.length === 0 && !err && <div className="sf-empty">No covers yet. Add LP with cover from Explore.</div>}
      <div className="sf-grid" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(360px, 1fr))" }}>
        {rows.map((r) => {
          const c = r.cover;
          const st = COVER_STATUS[c.Status];
          const entry = c.EntryPrice / 1e12;
          return (
            <article key={c.Address} className="sf-card">
              <div className="sf-card-top">
                <div>
                  <div className="sf-name">{r.market?.mirrors ?? "?"} <i>· cover #{c.ID}</i></div>
                  <div className="sf-sub">c = {(c.CBps / 100).toFixed(0)}% · {c.TenorSecs < 3600 ? `${c.TenorSecs / 60} min` : `${c.TenorSecs / 3600}h`} · entry ${fmtPx(entry)}</div>
                </div>
                <span className={"sf-pill " + (c.Status === 0 ? "ok" : c.Status === 1 ? "ok" : "na")}>{st}</span>
              </div>
              <div className="sf-kv" style={{ gridTemplateColumns: "1fr 1fr" }}>
                <div><span className="l">Position value V0</span><span className="v">{fmtUsd(usdc(c.V0))}</span></div>
                <div><span className="l">Coverage (locked)</span><span className="v" style={{ color: "#C9BEFF" }}>{fmtUsd(usdc(c.Coverage))}</span></div>
                <div><span className="l">Premium paid</span><span className="v">{fmtUsd(usdc(c.Premium))}</span>{c.Subsidy > 0 && <span className="s">incl. {fmtUsd(usdc(c.Subsidy))} rake subsidy</span>}</div>
                {c.Status === 0 ? (
                  <div title={prov(r.current_payout_usdc)}>
                    <span className="l">Payout if it ended now</span>
                    <span className="v">{r.current_payout_usdc ? fmtUsd(r.current_payout_usdc.value) : "—"}</span>
                    {r.current_price_usd && <span className="s">spot ${fmtPx(r.current_price_usd.value)} (indicative; settles on the 15-min TWAP)</span>}
                  </div>
                ) : (
                  <div><span className="l">Paid</span><span className={"v" + (c.Payout > 0 ? " good" : "")}>{fmtUsd(usdc(c.Payout))}</span></div>
                )}
              </div>
              <div className="sf-row"><span>Expiry {new Date(c.ExpiryTS * 1000).toLocaleString("en-US")}</span><b>{c.Status === 0 ? left(c.ExpiryTS - now) : st}</b></div>
              {r.settlement && (
                <div className="sf-src" title={r.settlement.evidence}>
                  Settled at {r.settlement.dead ? "0 (token had no price anywhere for 60 min)" : `$${fmtPx(r.settlement.price_usd)}`} · {r.settlement.source} · {r.settlement.evidence}
                </div>
              )}
              {c.Status === 3 && <span className="muted">Void: the LP position was closed before expiry, collateral released, no payout.</span>}
              <div className="sf-row">
                <span className="sf-src">Position {c.Position}{open[c.Position] === false ? " · closed" : ""}</span>
                {open[c.Position] && c.Status !== 0 && (
                  <button className="sf-btn sm" disabled={!!busy} onClick={() => withdraw(r, true)} title="Closes this position, swaps back, then opens a fresh plan: new quote, new V0">
                    Renew cover
                  </button>
                )}
                {open[c.Position] && (
                  <button className="sf-btn sm ghost" disabled={!!busy} onClick={() => withdraw(r)}>
                    {busy === c.Position ? "Withdrawing…" : "Withdraw"}
                  </button>
                )}
              </div>
              {open[c.Position] && c.Status !== 0 && <span className="sf-src">This position runs uncovered now. Renew = withdraw, then add again with a fresh quote and a new V0.</span>}
              {open[c.Position] && c.Status === 0 && <span className="sf-src">Withdraw = close the position and swap back to tUSDC (0.15% fee). Before expiry it voids this cover.</span>}
            </article>
          );
        })}
      </div>
    </>
  );
}
