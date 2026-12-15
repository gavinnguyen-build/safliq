"use client";

import { useCallback, useEffect, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { useWalletModal } from "@solana/wallet-adapter-react-ui";
import { PublicKey } from "@solana/web3.js";
import { COVER_STATUS, fmtPx, fmtUsd, prov, usdc, v3, type PositionRow } from "@/lib/safliq";
import { buildClose, buildSwapBack, tokenBalance } from "@/lib/tx";
import { Alert, PageHead, useApp } from "./Shell";
import { TokenGlyph } from "./TokenLogo";

// Position value share at P/P0 = r from the quoter's 16-point curve (SPEC 5.2).
function vAt(curve: number[], r: number): number {
  if (r >= 1) return 1;
  if (r <= 0) return 0;
  const x = r * 15;
  const j = Math.floor(x);
  return (curve[j] + (curve[j + 1] - curve[j]) * (x - j)) / 1e6;
}

const tenorLabel = (s: number) => (s < 3600 ? `${s / 60} min` : `${s / 3600}h`);
const pairName = (r: PositionRow) => (r.market?.mirrors ?? "?").replace(" (REPLAY)", "");
const isReplay = (r: PositionRow) => (r.market?.mirrors ?? "").includes("REPLAY");

function left(s: number) {
  if (s <= 0) return "0m";
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return h > 0 ? `${h}h ${m}m` : `${m}m ${Math.floor(s % 60)}s`;
}

function PriceChart({ r }: { r: PositionRow }) {
  const s = r.series;
  const entry = r.cover.EntryPrice / 1e12;
  if (!s || s.close.length < 2) {
    return <div className="sf-pos-nochart">Price history unavailable{s ? "" : " (no candles yet)"}</div>;
  }
  const pts = s.close;
  const lo = Math.min(...pts, entry) * 0.995, hi = Math.max(...pts, entry) * 1.005;
  const Y = (p: number) => 10 + (1 - (p - lo) / (hi - lo || 1)) * 170;
  const X = (i: number) => (i / (pts.length - 1)) * 620;
  const path = pts.map((p, i) => (i ? "L" : "M") + X(i).toFixed(1) + " " + Y(p).toFixed(1)).join(" ");
  const last = pts[pts.length - 1];
  return (
    <svg viewBox="0 0 640 200" style={{ width: "100%", height: "auto", display: "block" }} role="img" aria-label={`${pairName(r)} price since the cover was bought, against the entry price`}>
      <title>{`${s.source} · as of ${new Date(s.as_of).toLocaleTimeString("en-US")}`}</title>
      <defs><linearGradient id="pg" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="#836EF9" stopOpacity=".35" /><stop offset="1" stopColor="#836EF9" stopOpacity="0" /></linearGradient></defs>
      <rect x="0" y={Y(entry)} width="640" height={200 - Y(entry)} fill="#FF8A9B" opacity=".04" />
      <path d={path + ` L${X(pts.length - 1)} 200 L0 200 Z`} fill="url(#pg)" />
      <path d={path} fill="none" stroke="#B6A8FF" strokeWidth="2.2" strokeLinejoin="round" />
      <line x1="0" x2="640" y1={Y(entry)} y2={Y(entry)} stroke="#7E7898" strokeDasharray="3 5" />
      <text x="6" y={Y(entry) - 8} fill="#A9A4C2" fontSize="12">Entry<title>{`Entry $${fmtPx(entry)} · cover pays ${(r.cover.CBps / 100).toFixed(0)}% of any loss below entry`}</title></text>
      <circle cx={X(pts.length - 1)} cy={Y(last)} r="9" fill="#836EF9" opacity=".25" />
      <circle cx={X(pts.length - 1)} cy={Y(last)} r="4.5" fill="#DDD7FE" />
    </svg>
  );
}

function Ring({ start, end, now, tenor }: { start: number; end: number; now: number; tenor: string }) {
  const C = 2 * Math.PI * 84;
  const frac = Math.min(1, Math.max(0, (end - now) / Math.max(1, end - start)));
  const d = new Date(end * 1000);
  return (
    <div className="sf-ring">
      <svg width="200" height="200" viewBox="0 0 200 200" aria-hidden="true">
        <circle cx="100" cy="100" r="84" fill="none" stroke="#1E1733" strokeWidth="10" />
        <circle cx="100" cy="100" r="84" fill="none" stroke="#836EF9" strokeWidth="10" strokeLinecap="round" strokeDasharray={`${(C * frac).toFixed(1)} ${C.toFixed(1)}`} transform="rotate(-90 100 100)" />
      </svg>
      <div>
        <span className="l">{now >= end ? "Settling" : "Cover ends in"}</span>
        <span className="v">{left(end - now)}</span>
        <span className="s" title={`Expiry ${d.toISOString().slice(0, 16).replace("T", " ")} UTC: the ${tenor} term, rounded up to the 5-minute expiry grid`}>of {left(end - start)}</span>
      </div>
    </div>
  );
}

// Hash-router navigation (kept outside components for the hooks lint rules).
function goHash(h: string) {
  window.location.hash = h;
}

export function Positions() {
  const wallet = useWallet();
  const walletModal = useWalletModal();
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

  useEffect(() => {
    load();
    const t = setInterval(load, 30_000);
    const c = setInterval(() => setNow(Date.now() / 1000), 1000);
    return () => { clearInterval(t); clearInterval(c); };
  }, [load]);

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
      if (renew) goHash(`#/plan/${r.market.mainnet_pool}`);
    } catch (e) {
      app.toast({ kind: "bad", title: "Withdraw failed", body: (e as Error).message });
    } finally {
      setBusy("");
    }
  };

  // Live covers first, newest first; covers whose LP position was closed (void at expiry) go last.
  const active = rows.filter((r) => r.cover.Status === 0)
    .sort((x, y) => Number(open[x.cover.Position] === false) - Number(open[y.cover.Position] === false) || y.cover.CreatedAt - x.cover.CreatedAt);
  const past = rows.filter((r) => r.cover.Status !== 0).sort((a, b) => b.cover.ExpiryTS - a.cover.ExpiryTS);

  return (
    <>
      <PageHead title="Positions" />
      {!owner && <Alert tone="info" title="Connect a wallet" action={<button className="sf-chip btn" onClick={() => walletModal.setVisible(true)}>Connect wallet</button>}>Your covered positions show here.</Alert>}
      {err && <Alert tone="bad" title="Could not load positions">{err}</Alert>}
      {priceErr && <Alert tone="warn" title="Live price unavailable">{priceErr}</Alert>}
      {owner && rows.length === 0 && !err && <div className="sf-empty">No covers yet. Add LP with cover from Explore.</div>}

      {active.map((r) => {
        const c = r.cover;
        const entry = c.EntryPrice / 1e12;
        const spot = r.current_price_usd?.value;
        const move = spot ? spot / entry - 1 : undefined;
        const value = spot ? usdc(c.V0) * vAt(c.Curve, spot / entry) : undefined;
        const [a] = pairName(r).split("/");
        const closed = open[c.Position] === false; // withdrawn: the cover settles Void
        return (
          <section key={c.Address} className="sf-hero">
            <div className="main">
              <div className="top">
                <div className="who">
                  <span className="coin"><TokenGlyph symbol={(a ?? "?").trim()} mint={r.market.mainnet_mint} /></span>
                  <div>
                    <span className="n">{pairName(r)}{isReplay(r) && <span className="sf-tag">REPLAY</span>}</span>
                    <span className="s">{fmtUsd(usdc(c.V0), 0)} · insurance {(c.CBps / 100).toFixed(0)}% · {tenorLabel(c.TenorSecs)} cover</span>
                  </div>
                </div>
                {closed
                  ? <span className="sf-status bad" title="The LP position was closed before expiry: this cover settles Void (SPEC 8)">Position closed · void at expiry</span>
                  : <span className="sf-status ok"><span className="sf-dot" />Covered</span>}
              </div>
              <PriceChart r={r} />
              <div className="tiles">
                <div title={prov(r.current_price_usd)}><span className="l">Token move</span><span className="v" style={{ color: move === undefined ? undefined : move < 0 ? "#FF9EAD" : "#7EF0BE" }}>{move === undefined ? "—" : (move >= 0 ? "+" : "−") + Math.abs(move * 100).toFixed(1) + "%"}</span></div>
                <div title="Model value of your Spot range at the mainnet price (16-point curve)"><span className="l">Position value</span><span className="v">{value === undefined || closed ? "—" : fmtUsd(value)}</span></div>
                <div title={`${prov(r.current_payout_usdc)}\nIndicative: settles on the 15-minute TWAP at expiry`}><span className="l">Payout if it ended now</span><span className="v" style={{ color: closed ? undefined : "#6EE7B0" }}>{closed ? "$0 (void)" : r.current_payout_usdc ? fmtUsd(r.current_payout_usdc.value) : "—"}</span></div>
                <div title={`Locked in the vault at purchase · premium paid ${fmtUsd(usdc(c.Premium))}`}><span className="l">Max payout</span><span className="v" style={{ color: "#C9BEFF" }}>{fmtUsd(usdc(c.Coverage))}</span></div>
              </div>
            </div>
            <div className="side">
              <Ring start={c.CreatedAt} end={c.ExpiryTS} now={now} tenor={tenorLabel(c.TenorSecs)} />
              <div style={{ display: "flex", flexDirection: "column", gap: 20, width: "100%" }}>
                <button className="sf-btn" style={{ height: 48, borderRadius: 14, fontSize: 15 }} disabled={now < c.ExpiryTS || !open[c.Position] || !!busy} onClick={() => withdraw(r, true)}
                  title={now < c.ExpiryTS ? "Opens at expiry: renewal is a new cover at a fresh quote and a new V0 (SPEC 8). Renewing earlier would void this cover." : "Close this position, swap back, then add again with a fresh quote"}>
                  Renew cover
                </button>
                {open[c.Position] ? (
                  <button className="sf-btn2" disabled={!!busy} onClick={() => withdraw(r)} title="Withdrawing before expiry voids the cover. Exit swap fee 0.15%.">{busy === c.Position ? "Withdrawing…" : "Withdraw"}</button>
                ) : (
                  <span className="sf-src" style={{ textAlign: "center" }}>Position {open[c.Position] === false ? "closed: this cover will be void" : "…"}</span>
                )}
              </div>
            </div>
          </section>
        );
      })}

      {past.length > 0 && (
        <section className="sf-box" style={{ overflowX: "auto" }}>
          <table className="sf-hist">
            <thead><tr><th>Settled</th><th>Pool</th><th className="r">Premium</th><th className="r">Payout</th><th className="r">Status</th></tr></thead>
            <tbody>
              {past.map((r) => {
                const c = r.cover;
                const st = COVER_STATUS[c.Status];
                const s = r.settlement;
                const detail = s ? `Settled at ${s.dead ? "0 (no trade anywhere for 60 min)" : "$" + fmtPx(s.price_usd)} · ${s.evidence}\n${s.source}` : "";
                const pill = c.Status === 1 ? (c.Payout > 0 ? "ok" : "na") : c.Status === 3 ? "bad" : "na";
                return (
                  <tr key={c.Address} title={detail}>
                    <td className="d">{new Date(c.ExpiryTS * 1000).toLocaleString("en-US", { month: "short", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false })}</td>
                    <td><b>{pairName(r)}</b>{isReplay(r) && <span className="sf-tag">REPLAY</span>}</td>
                    <td className="r d">{fmtUsd(usdc(c.Premium))}</td>
                    <td className="r" style={{ color: c.Payout > 0 ? "#6EE7B0" : "#7E7898" }}>{c.Status === 3 ? "—" : (c.Payout > 0 ? "+" : "") + fmtUsd(usdc(c.Payout))}</td>
                    <td className="r">
                      {open[c.Position] && (
                        <button className="sf-mini" disabled={!!busy} onClick={() => withdraw(r, true)} title="Close this position, swap back, then add again with a fresh quote and a new V0">
                          {busy === c.Position ? "…" : "Renew"}
                        </button>
                      )}
                      <span className={"sf-status " + pill}>{c.Status === 3 ? "Void · withdrawn" : s?.dead ? "Paid · rug" : st}</span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </section>
      )}
    </>
  );
}
