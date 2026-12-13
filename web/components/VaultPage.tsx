"use client";

import { useCallback, useEffect, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { PublicKey, Transaction } from "@solana/web3.js";
import { getAssociatedTokenAddressSync } from "@solana/spl-token";
import { fmtUsd, v3, type Num, type VaultResp } from "@/lib/safliq";
import { depositIx, withdrawIx } from "@/lib/tx";
import { useApp } from "./Shell";

function K({ l, n, s, cls }: { l: string; n?: Num; s?: string; cls?: string }) {
  return (
    <div title={n ? `${n.source}\nas of ${new Date(n.as_of).toLocaleString("en-US")}` : undefined}>
      <span className="l">{l}</span>
      <span className={"v " + (cls ?? "")}>{n ? fmtUsd(n.value, Math.abs(n.value) >= 1000 ? 0 : 2) : "—"}</span>
      {s && <span className="s">{s}</span>}
    </div>
  );
}

export function VaultPage() {
  const app = useApp();
  const { connection } = useConnection();
  const wallet = useWallet();
  const [v, setV] = useState<VaultResp>();
  const [err, setErr] = useState("");
  const [amt, setAmt] = useState(100);
  const [mode, setMode] = useState<"deposit" | "withdraw">("deposit");
  const [shares, setShares] = useState<{ bal: bigint; supply: bigint } | null>(null);
  const dep = app.cfg?.deployment;

  const load = useCallback(() => {
    v3.vault().then((x) => { setV(x); setErr(""); }, (e) => setErr((e as Error).message));
    if (dep && wallet.publicKey) {
      const sm = new PublicKey(dep.share_mint);
      Promise.all([
        connection.getTokenAccountBalance(getAssociatedTokenAddressSync(sm, wallet.publicKey)).then((r) => BigInt(r.value.amount)).catch(() => 0n),
        connection.getTokenSupply(sm).then((r) => BigInt(r.value.amount)),
      ]).then(([bal, supply]) => setShares({ bal, supply }), () => setShares(null));
    }
  }, [dep, wallet.publicKey, connection]);
  useEffect(() => {
    load();
    const t = setInterval(load, 15_000);
    return () => clearInterval(t);
  }, [load]);

  const nav = v?.nav_usdc?.value ?? 0;
  const myValue = shares && shares.supply > 0n ? (Number(shares.bal) / Number(shares.supply)) * nav : 0;

  const go = async () => {
    if (!dep || !wallet.publicKey) return;
    try {
      if (mode === "deposit") {
        await app.sendTx(new Transaction().add(await depositIx(connection, dep, wallet.publicKey, BigInt(Math.round(amt * 1e6)))), `Deposited ${fmtUsd(amt)}`);
      } else {
        if (!shares || shares.supply === 0n) return;
        const sh = BigInt(Math.floor((amt / nav) * Number(shares.supply)));
        await app.sendTx(new Transaction().add(await withdrawIx(connection, dep, wallet.publicKey, sh > shares.bal ? shares.bal : sh)), `Withdrew ${fmtUsd(amt)}`);
      }
      load();
    } catch (e) {
      app.toast({ kind: "bad", title: mode === "deposit" ? "Deposit failed" : "Withdraw failed", body: (e as Error).message });
    }
  };

  const ratio = v?.coverage_ratio;
  return (
    <>
      <div className="sf-head"><h1>Underwriter vault</h1></div>
      <p className="muted" style={{ margin: "-12px 0 0", maxWidth: 820 }}>
        The vault backs every cover in full: each cover&apos;s coverage c · V0 is locked at purchase, at most 30% of NAV in total. It earns cover premiums
        (net of the 10% app fee) and 20% of every Predict round&apos;s losing stakes. Seeded with 50,000 tUSDC by the team (see Limits).
      </p>
      {err && <div className="sf-banner bad">{err}</div>}
      {v && (
        <div className="sf-kv">
          <K l="NAV" n={v.nav_usdc} s="balance − rake held for subsidies" />
          <K l="Locked for open covers" n={v.locked_usdc} s={`cap ${(v.lock_cap_share * 100).toFixed(0)}% of NAV`} />
          <K l="Rake balance" n={v.rake_balance_usdc} s="funds subsidies only, never principal" />
          <K l="Premiums earned" n={v.premiums_total_usdc} />
          <K l="Predict rake earned" n={v.rake_total_usdc} cls="good" />
          <K l="Payouts" n={v.payouts_total_usdc} cls="bad" />
          <K l="Subsidies paid" n={v.subsidies_total_usdc} />
          <K l="App fees (treasury)" n={v.fees_total_usdc} />
          <div>
            <span className="l">Coverage ratio</span>
            <span className={"v " + (ratio == null ? "" : ratio >= 1 ? "good" : "bad")}>{ratio == null ? "—" : ratio.toFixed(2) + "×"}</span>
            <span className="s">3 days of inflows{v.bootstrap_allowance_per_day > 0 ? " + bootstrap allowance" : ""} ÷ expected payout of open covers ({fmtUsd(v.expected_payout_open)})</span>
          </div>
          <div><span className="l">Covers sold</span><span className="v">{v.covers}</span><span className="s">since {v.staged_at ? new Date(v.staged_at).toLocaleDateString("en-US") : "launch"}</span></div>
        </div>
      )}
      <div className="sf-cols">
        <section className="sf-panel" style={{ flex: "1 1 320px", maxWidth: 420 }}>
          <span className="sf-seg">
            <button className={mode === "deposit" ? "on" : ""} onClick={() => setMode("deposit")}>Deposit</button>
            <button className={mode === "withdraw" ? "on" : ""} onClick={() => setMode("withdraw")}>Withdraw</button>
          </span>
          <div className="sf-amt">
            <input type="number" min={1} value={amt} onChange={(e) => setAmt(Math.max(0, Number(e.target.value) || 0))} aria-label="Amount" />
            <span className="sf-token"><i>$</i>tUSDC</span>
          </div>
          <div className="sf-row"><span>Your share</span><b>{fmtUsd(myValue)}</b></div>
          <button className="sf-btn" onClick={go} disabled={!wallet.publicKey || amt <= 0}>{!wallet.publicKey ? "Connect wallet" : mode === "deposit" ? "Deposit" : "Withdraw"}</button>
          <span className="sf-src">Withdrawals cannot take NAV below what open covers have locked.</span>
        </section>
      </div>
    </>
  );
}
