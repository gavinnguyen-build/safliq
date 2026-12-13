"use client";

import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { WalletMultiButton } from "@solana/wallet-adapter-react-ui";
import { Transaction, type VersionedTransaction } from "@solana/web3.js";
import { confirmByPolling } from "@/lib/rpc";
import { v3, type Config } from "@/lib/safliq";
import { faucetIx, usdcAta } from "@/lib/tx";
import { Explore } from "./Explore";
import { PlanPage } from "./Plan";
import { Predict } from "./Predict";
import { Positions } from "./Positions";
import { VaultPage } from "./VaultPage";
import { Calibration } from "./Calibration";

type Toast = { id: number; kind: "ok" | "bad" | ""; title: string; body?: string; sig?: string };

type Ctx = {
  cfg?: Config;
  cfgError?: string;
  usdc: number | null;
  refresh: () => void;
  toast: (t: Omit<Toast, "id">) => void;
  sendTx: (tx: Transaction | VersionedTransaction, label: string) => Promise<string>;
  explorer: (sig: string) => string;
};

const AppCtx = createContext<Ctx | null>(null);
export const useApp = () => useContext(AppCtx)!;

function useRoute(): string[] {
  const [h, setH] = useState("");
  useEffect(() => {
    const f = () => setH(window.location.hash.replace(/^#\/?/, ""));
    f();
    window.addEventListener("hashchange", f);
    return () => window.removeEventListener("hashchange", f);
  }, []);
  return h.split("/").filter(Boolean);
}

function Logo() {
  return (
    <svg width="30" height="32" viewBox="0 0 32 34" aria-hidden="true">
      <defs>
        <linearGradient id="sfq0" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#B9A9FF" /><stop offset=".55" stopColor="#836EF9" /><stop offset="1" stopColor="#5B3DE6" />
        </linearGradient>
      </defs>
      <path d="M16 1.6 L29.6 8.8 V25.2 L16 32.4 L2.4 25.2 V8.8 Z" fill="url(#sfq0)" stroke="url(#sfq0)" strokeWidth="2.4" strokeLinejoin="round" />
      <path d="M9.5 9.4 L33 17.6" stroke="#0B0712" strokeWidth="3.6" strokeLinecap="round" />
      <path d="M-1 16.4 L22.5 24.6" stroke="#0B0712" strokeWidth="3.6" strokeLinecap="round" />
      <path d="M5.5 8.2 L16 2.9" stroke="#fff" strokeOpacity=".4" strokeWidth="1.2" strokeLinecap="round" />
    </svg>
  );
}

const NAV: { id: string; label: string; icon: ReactNode }[] = [
  { id: "explore", label: "Explore", icon: <><circle cx="11" cy="11" r="7" /><path d="M20 20l-4-4" /></> },
  { id: "predict", label: "Predict", icon: <><path d="M4 18l5-6 4 3 7-9" /><path d="M15 6h5v5" /></> },
  { id: "positions", label: "Positions", icon: <><path d="M12 3l8 3v6c0 5-3.5 8.3-8 9.5C7.5 20.3 4 17 4 12V6z" /><path d="M9 12l2 2 4-4" /></> },
  { id: "vault", label: "Vault", icon: <><rect x="3" y="4" width="18" height="16" rx="3" /><circle cx="12" cy="12" r="3.5" /></> },
  { id: "calibration", label: "Calibration", icon: <><path d="M4 20L20 4" /><path d="M4 4v16h16" /></> },
];

export function Shell() {
  const route = useRoute();
  const page = route[0] || "explore";
  const { connection } = useConnection();
  const wallet = useWallet();
  const [cfg, setCfg] = useState<Config>();
  const [cfgError, setCfgError] = useState<string>();
  const [usdc, setUsdc] = useState<number | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    v3.config().then(setCfg, (e) => setCfgError((e as Error).message));
  }, []);

  const dep = cfg?.deployment;
  useEffect(() => {
    if (!dep || !wallet.publicKey) {
      setUsdc(null);
      return;
    }
    connection
      .getTokenAccountBalance(usdcAta(dep, wallet.publicKey))
      .then((r) => setUsdc(Number(r.value.amount) / 1e6))
      .catch(() => setUsdc(0));
  }, [dep, wallet.publicKey, connection, tick]);

  const toast = useCallback((t: Omit<Toast, "id">) => {
    const id = Date.now() + Math.random();
    setToasts((x) => [...x, { ...t, id }]);
    setTimeout(() => setToasts((x) => x.filter((y) => y.id !== id)), 9000);
  }, []);

  const cluster = dep?.cluster ?? "devnet";
  const explorer = useCallback(
    (sig: string) => `https://explorer.solana.com/tx/${sig}?cluster=${cluster === "localnet" ? "custom&customUrl=http%3A%2F%2F127.0.0.1%3A8899" : "devnet"}`,
    [cluster],
  );

  const sendTx = useCallback(
    async (tx: Transaction | VersionedTransaction, label: string) => {
      if (!wallet.publicKey || !wallet.sendTransaction) throw new Error("Connect a wallet first");
      if (tx instanceof Transaction) {
        tx.feePayer = wallet.publicKey;
        tx.recentBlockhash = (await connection.getLatestBlockhash("confirmed")).blockhash;
      }
      const sig = await wallet.sendTransaction(tx, connection);
      await confirmByPolling(connection, sig);
      toast({ kind: "ok", title: label, sig });
      setTick((t) => t + 1);
      return sig;
    },
    [wallet, connection, toast],
  );

  const faucet = async () => {
    if (!dep || !wallet.publicKey) return;
    setBusy(true);
    try {
      await sendTx(new Transaction().add(await faucetIx(connection, dep, wallet.publicKey, 1_000_000_000n)), "1,000 test USDC received");
    } catch (e) {
      toast({ kind: "bad", title: "Faucet failed", body: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const ctx: Ctx = { cfg, cfgError, usdc, refresh: () => setTick((t) => t + 1), toast, sendTx, explorer };

  return (
    <AppCtx.Provider value={ctx}>
      <div className="sf-shell">
        <aside className="sf-side">
          <a href="#/explore" className="sf-brand"><Logo />Safliq</a>
          <nav className="sf-nav">
            {NAV.map((n) => (
              <a key={n.id} className={page === n.id || (page === "plan" && n.id === "explore") ? "on" : ""} href={`#/${n.id}`}>
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke={page === n.id ? "#A897FF" : "currentColor"} strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">{n.icon}</svg>
                {n.label}
              </a>
            ))}
          </nav>
          <div className="sf-side-foot">
            <span>Devnet only. Every market number comes from mainnet pools via CoinGecko onchain data.</span>
            <a href="https://www.coingecko.com/en/api" target="_blank" rel="noreferrer">Data by CoinGecko</a>
          </div>
        </aside>
        <main className="sf-main">
          <div className="sf-top">
            <span className="sf-chip"><span className="sf-dot" />{cluster}</span>
            {wallet.publicKey && dep && (
              <button className="sf-chip btn" onClick={faucet} disabled={busy} title="Free test USDC (devnet faucet)">
                {usdc === null ? "…" : usdc.toLocaleString("en-US", { maximumFractionDigits: 2 })} tUSDC <b>{busy ? "…" : "+"}</b>
              </button>
            )}
            <WalletMultiButton />
          </div>
          {cfgError && <div className="sf-banner bad">API unreachable: {cfgError}</div>}
          {cfg?.deployment_error && <div className="sf-banner warn">{cfg.deployment_error}</div>}
          {cfg?.replay && (page === "positions" || (page === "plan" && route[1] === cfg.replay.pool)) && (
            <div className="sf-banner warn">
              <b>REPLAY</b>: real data from pool {cfg.replay.pool} ({cfg.replay.name}), {cfg.replay.start.replace("T", " ").slice(0, 16)} to {cfg.replay.end.replace("T", " ").slice(0, 16)} UTC,
              {" "}played back in real time{cfg.replay.started ? ` since ${new Date(cfg.replay.started_at!).toLocaleTimeString("en-US")}` : " (not started)"}. Only the replay market uses it; every other market is live.
              {" "}<a href={`https://www.geckoterminal.com/solana/pools/${cfg.replay.pool}`} target="_blank" rel="noreferrer">Check on GeckoTerminal</a>
            </div>
          )}
          {page === "explore" && cfg?.replay && (
            <div className="sf-banner info">
              Demo mode: the replay market plays back a real crash of {cfg.replay.name} with a 10-minute cover term.{" "}
              <a href={`#/plan/${cfg.replay.pool}`}>Open the replay market</a>
            </div>
          )}
          {page === "explore" && <Explore />}
          {page === "plan" && route[1] && <PlanPage key={route[1]} pool={route[1]} />}
          {page === "predict" && <Predict />}
          {page === "positions" && <Positions />}
          {page === "vault" && <VaultPage />}
          {page === "calibration" && <Calibration />}
        </main>
      </div>
      <div className="sf-toasts" aria-live="polite">
        {toasts.map((x) => (
          <div key={x.id} className={"sf-toast " + x.kind}>
            <b>{x.title}</b>
            {x.body && <span>{x.body}</span>}
            {x.sig && <a href={explorer(x.sig)} target="_blank" rel="noreferrer">View transaction</a>}
          </div>
        ))}
      </div>
    </AppCtx.Provider>
  );
}
