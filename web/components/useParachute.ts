"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useConnection, useWallet } from "@solana/wallet-adapter-react";
import { useWalletModal } from "@solana/wallet-adapter-react-ui";
import { Transaction, type TransactionInstruction } from "@solana/web3.js";
import { api, type Activity, type CoverRow, type PriceStatus, type VenuePosition } from "@/lib/api";
import {
  ADDR,
  DIRECTION_ABOVE,
  DIRECTION_BELOW,
  MAX_PRICE_AGE_SECS,
  USDC,
  ata,
  buyCoverIx,
  depositIx,
  explainError,
  faucetIx,
  loadVault,
  tokenBalance,
  withdrawIx,
  feeBpsForVolume,
  traderVolume,
  FEE_TIER_1,
  FEE_TIER_2,
  type VaultState,
} from "@/lib/program";
import { liquidationPrice, touchProbability, yesPrice } from "@/lib/pricing";
import { T, type Lang } from "@/lib/i18n";
import { fromMicro, usd } from "@/lib/format";

export type Tab = "protect" | "covers" | "markets" | "earn";
export const TABS: Tab[] = ["protect", "covers", "markets", "earn"];
export type Toast = { id: number; title: string; body: string; kind?: "g" | "b"; sig?: string };
export type Market = { key: string; direction: 0 | 1; movePct: number; strike: number; durationSecs: number };

export const DURATIONS = [
  { secs: 4 * 3_600, label: "4h" },
  { secs: 86_400, label: "24h" },
  { secs: 3 * 86_400, label: "3d" },
  { secs: 7 * 86_400, label: "7d" },
];
export const LEVERAGES = [2, 5, 10, 20, 50];
export const COVER_AMOUNTS = [250, 500, 1_000, 2_500];
/** maxPremium sent with buy_cover: the quote plus this, plus one cent. */
export const MAX_SLIPPAGE = 0.05;

export const RPC_URL = process.env.NEXT_PUBLIC_RPC_URL ?? "https://api.devnet.solana.com";
export const CLUSTER = /127\.0\.0\.1|localhost/.test(RPC_URL) ? "Localnet" : /devnet/.test(RPC_URL) ? "Devnet" : "Mainnet";
export const explorer = (sig: string) => `https://explorer.solana.com/tx/${sig}?cluster=devnet`;

export function useParachute() {
  const { connection } = useConnection();
  const wallet = useWallet();
  const { setVisible: openWallet } = useWalletModal();
  const [lang, setLang] = useState<Lang>("en");
  const t = T[lang];
  const [tab, setTab] = useState<Tab>("protect");
  const [now, setNow] = useState(0);
  const [vault, setVault] = useState<VaultState | null>(null);
  const [vaultMissing, setVaultMissing] = useState(false);
  const [priceStatus, setPriceStatus] = useState<PriceStatus | null>(null);
  const [apiDown, setApiDown] = useState(false);
  const [covers, setCovers] = useState<CoverRow[]>([]);
  const [allCovers, setAllCovers] = useState<CoverRow[]>([]);
  const [usdcBal, setUsdcBal] = useState(0n);
  const [shareBal, setShareBal] = useState(0n);
  const [volume, setVolume] = useState(0);
  const [activity, setActivity] = useState<Activity | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [demoMode, setDemoMode] = useState(false);

  // Position form.
  const [side, setSide] = useState<"long" | "short">("long");
  const [entryInput, setEntryInput] = useState("");
  const [lev, setLev] = useState(10);
  const [liqInput, setLiqInput] = useState("");
  const [coverage, setCoverage] = useState(1_000);
  const [duration, setDuration] = useState(86_400);

  const toast = useCallback((x: Omit<Toast, "id">) => {
    const id = Math.random();
    setToasts((ts) => [...ts, { ...x, id }]);
    setTimeout(() => setToasts((ts) => ts.filter((y) => y.id !== id)), 7000);
  }, []);

  const seenPaid = useRef<{ owner: string; ids: Set<number> }>({ owner: "?", ids: new Set() });
  const tRef = useRef(t);
  useEffect(() => {
    tRef.current = t;
  }, [t]);

  useEffect(() => {
    const tick = () => setNow(Math.floor(Date.now() / 1000));
    const first = setTimeout(() => {
      try {
        const saved = localStorage.getItem("parachute-lang");
        if (saved === "en" || saved === "vi") setLang(saved);
      } catch {}
      const h = window.location.hash.slice(1);
      if (TABS.includes(h as Tab)) setTab(h as Tab);
      tick();
    }, 0);
    const i = setInterval(tick, 1000);
    // Back/forward between tabs: each tab switch is a history entry.
    const onPop = () => {
      const h = window.location.hash.slice(1);
      setTab(TABS.includes(h as Tab) ? (h as Tab) : "protect");
    };
    window.addEventListener("popstate", onPop);
    api.health().then((h) => setDemoMode(h.demoMode), () => setDemoMode(false));
    return () => {
      clearTimeout(first);
      clearInterval(i);
      window.removeEventListener("popstate", onPop);
    };
  }, []);

  const refresh = useCallback(async () => {
    const [v, p, c, all] = await Promise.allSettled([
      loadVault(connection),
      api.price(),
      wallet.publicKey ? api.covers(wallet.publicKey.toBase58()) : Promise.resolve([] as CoverRow[]),
      api.covers(),
    ]);
    if (v.status === "fulfilled") {
      setVault(v.value);
      setVaultMissing(v.value === null);
    }
    if (p.status === "fulfilled") {
      setPriceStatus(p.value);
      setApiDown(false);
    } else setApiDown(true);
    if (all.status === "fulfilled") setAllCovers(all.value);
    if (c.status === "fulfilled") {
      // Payout notifications: when one of my covers flips to paid, say so.
      const paid = new Set(c.value.filter((x) => x.status === 1).map((x) => x.id));
      const owner = wallet.publicKey?.toBase58() ?? "";
      if (seenPaid.current.owner === owner) {
        for (const x of c.value) {
          if (x.status === 1 && !seenPaid.current.ids.has(x.id)) {
            toast({ title: tRef.current.tPaid, body: tRef.current.tPaidBody(usd(fromMicro(x.coverage), 0)), kind: "g" });
          }
        }
      }
      seenPaid.current = { owner, ids: paid };
      setCovers([...c.value].sort((a, b) => b.id - a.id));
    }
    if (wallet.publicKey) {
      const [u, s, vol, act] = await Promise.all([
        tokenBalance(connection, ata(wallet.publicKey, ADDR.usdcMint)),
        tokenBalance(connection, ata(wallet.publicKey, ADDR.shareMint)),
        traderVolume(connection, wallet.publicKey).catch(() => 0),
        api.activity(wallet.publicKey.toBase58()).catch(() => null),
      ]);
      setUsdcBal(u);
      setShareBal(s);
      setVolume(vol);
      if (act) setActivity(act);
    } else {
      setUsdcBal(0n);
      setShareBal(0n);
      setVolume(0);
      setActivity(null);
    }
  }, [connection, wallet.publicKey, toast]);

  useEffect(() => {
    const first = setTimeout(refresh, 0);
    const i = setInterval(refresh, 3000);
    return () => {
      clearTimeout(first);
      clearInterval(i);
    };
  }, [refresh]);

  // ------------------------------------------------------------- derived
  const connected = !!wallet.publicKey;
  const spot = vault ? fromMicro(vault.config.price) : 0;
  const priceAge = vault && now ? Math.max(0, now - vault.config.priceUpdatedAt) : 0;
  const oracleStale = !!vault && (vault.config.price === 0n || priceAge > MAX_PRICE_AGE_SECS);
  const entry = entryInput === "" ? spot : Number(entryInput);
  const computedLiq = entry > 0 ? liquidationPrice(side, entry, lev) : 0;
  const liq = liqInput === "" ? computedLiq : Number(liqInput);
  const nav = vault ? fromMicro(vault.nav) : 0;
  const locked = vault ? fromMicro(vault.config.totalLocked) : 0;
  const util = nav > 0 ? locked / nav : 0;
  const maxUtil = vault ? vault.config.maxUtilBps / 10_000 : 0.3;
  const sigma = vault ? vault.config.sigmaBps / 10_000 : 0.045;
  const capacity = vault ? nav * maxUtil - locked : 0;
  const q = spot > 0 && liq > 0 ? yesPrice(spot, liq, duration / 86_400, sigma, util) : 0;
  const premium = coverage * q;
  const prob = spot > 0 && liq > 0 ? touchProbability(spot, liq, duration / 86_400, sigma) : 0;
  const strikeOk = side === "long" ? liq < spot && liq >= spot / 2 : liq > spot && liq <= spot * 2;
  const maxFeeBps = vault ? vault.config.feeBps : 1_000;
  const feeBps = feeBpsForVolume(maxFeeBps, volume);
  const nextTier =
    volume < FEE_TIER_1
      ? { at: FEE_TIER_1, bps: feeBpsForVolume(maxFeeBps, FEE_TIER_1) }
      : volume < FEE_TIER_2
        ? { at: FEE_TIER_2, bps: feeBpsForVolume(maxFeeBps, FEE_TIER_2) }
        : null;
  const usdc = fromMicro(usdcBal);
  const sharePrice = vault && vault.shareSupply > 0n ? Number(vault.nav) / Number(vault.shareSupply) : 1;
  const shareValue = (Number(shareBal) * sharePrice) / USDC;
  // The program refuses a withdrawal that would leave less than total_locked in the vault.
  const withdrawable = Math.max(0, Math.min(shareValue, nav - locked));
  // LP profit = what the shares are worth now + what was taken out − what was put in.
  const lpPnl = activity && activity.summary.deposited > 0
    ? shareValue + fromMicro(activity.summary.withdrawn) - fromMicro(activity.summary.deposited)
    : null;
  const history = priceStatus?.history ?? [];
  const changeWindow = history.length > 1 ? history[history.length - 1].t - history[0].t : 0;
  const change = history.length > 1 ? history[history.length - 1].price / history[0].price - 1 : null;

  let formError = "";
  if (!connected) formError = t.eConnect;
  else if (vaultMissing) formError = t.eNotDeployed;
  else if (oracleStale) formError = t.eOracle;
  else if (!(coverage >= 1)) formError = t.eMinCover;
  else if (!strikeOk) formError = side === "long" ? t.eStrikeLong : t.eStrikeShort;
  else if (coverage > capacity) formError = t.eCapacity(usd(Math.max(0, capacity), 0));
  else if (premium > usdc) formError = t.eBalance;

  // ------------------------------------------------------------- actions
  async function send(label: string, ixs: TransactionInstruction[]): Promise<string | null> {
    if (!wallet.publicKey) return null;
    setBusy(label);
    try {
      const tx = new Transaction().add(...ixs);
      const bh = await connection.getLatestBlockhash("confirmed");
      tx.recentBlockhash = bh.blockhash;
      tx.feePayer = wallet.publicKey;
      const sig = await wallet.sendTransaction(tx, connection);
      const res = await connection.confirmTransaction({ signature: sig, ...bh }, "confirmed");
      if (res.value.err) throw new Error(JSON.stringify(res.value.err));
      await refresh();
      return sig;
    } catch (e) {
      toast({ title: t.tFailed, body: explainError(e), kind: "b" });
      return null;
    } finally {
      setBusy(null);
    }
  }

  async function buy() {
    if (!wallet.publicKey || !vault) return;
    const fresh = await loadVault(connection);
    if (!fresh) return;
    const sig = await send("buy", [
      buyCoverIx(wallet.publicKey, fresh.config.coverCount, {
        strike: BigInt(Math.round(liq * USDC)),
        direction: side === "long" ? DIRECTION_BELOW : DIRECTION_ABOVE,
        coverage: BigInt(Math.round(coverage * USDC)),
        durationSecs: duration,
        maxPremium: BigInt(Math.ceil(premium * (1 + MAX_SLIPPAGE) * USDC)) + 10_000n,
      }),
    ]);
    if (sig) toast({ title: t.tBought, body: t.tBoughtBody(usd(coverage, 0), usd(liq)), kind: "g", sig });
  }

  async function faucet() {
    if (!wallet.publicKey) return;
    const sig = await send("faucet", [faucetIx(wallet.publicKey, 1_000n * BigInt(USDC))]);
    if (sig) toast({ title: t.tFaucet, body: "+1,000 USDC", kind: "g", sig });
  }

  async function betYes(m: Market, stake: number, cov: number, prem: number) {
    if (!wallet.publicKey) return;
    const fresh = await loadVault(connection);
    if (!fresh) return;
    const sig = await send("yes-" + m.key, [
      buyCoverIx(wallet.publicKey, fresh.config.coverCount, {
        strike: BigInt(Math.round(m.strike * USDC)),
        direction: m.direction,
        coverage: BigInt(Math.round(cov * USDC)),
        durationSecs: m.durationSecs,
        maxPremium: BigInt(Math.ceil(Math.max(prem, stake) * (1 + MAX_SLIPPAGE) * USDC)) + 10_000n,
      }),
    ]);
    if (sig) toast({ title: t.tBetYes, body: t.tBetYesBody(usd(prem), usd(cov)), kind: "g", sig });
  }

  async function betNo(stake: number) {
    if (!wallet.publicKey) return;
    const sig = await send("deposit", [depositIx(wallet.publicKey, BigInt(Math.round(stake * USDC)))]);
    if (sig) toast({ title: t.tBetNo, body: t.tBetNoBody(usd(stake)), kind: "g", sig });
  }

  async function deposit(amt: number) {
    if (!wallet.publicKey) return;
    if (!(amt > 0) || amt > usdc) return toast({ title: t.tFailed, body: t.eBalance, kind: "b" });
    const sig = await send("deposit", [depositIx(wallet.publicKey, BigInt(Math.round(amt * USDC)))]);
    if (sig) toast({ title: t.tDeposit, body: usd(amt, 0), kind: "g", sig });
  }

  async function withdraw(amt: number) {
    if (!wallet.publicKey || shareBal === 0n || !vault || vault.nav === 0n) return;
    if (!(amt > 0)) return toast({ title: t.tFailed, body: t.eAmount, kind: "b" });
    // Shares to burn for `amt` USDC, rounded up; withdrawing (almost) all burns every share.
    const want = BigInt(Math.round(amt * USDC));
    let shares = (want * vault.shareSupply + vault.nav - 1n) / vault.nav;
    if (shares >= shareBal || amt >= shareValue - 0.01) shares = shareBal;
    const value = (Number(shares) * Number(vault.nav)) / Number(vault.shareSupply) / USDC;
    const sig = await send("withdraw", [withdrawIx(wallet.publicKey, shares)]);
    if (sig) toast({ title: t.tWithdraw, body: usd(value, 2), kind: "g", sig });
  }

  async function shock(p: number) {
    try {
      await api.shock(p, p === 0 ? 0 : 90);
      toast({ title: t.tShock, body: p === 0 ? t.shockReset : t.shockBody(p) });
    } catch (e) {
      toast({ title: t.tFailed, body: explainError(e), kind: "b" });
    }
  }

  function reenter(dir: number) {
    setSide(dir === 0 ? "long" : "short");
    setEntryInput("");
    setLiqInput("");
    go("protect");
  }

  /** Fills the ticket from a real Jupiter / Phoenix position; cover defaults to the chip nearest its margin. */
  function pickPosition(p: VenuePosition) {
    setSide(p.side);
    setEntryInput(p.entry > 0 ? p.entry.toFixed(2) : "");
    if (p.leverage > 0) setLev(LEVERAGES.reduce((a, b) => (Math.abs(b - p.leverage) < Math.abs(a - p.leverage) ? b : a)));
    setLiqInput(p.liquidation > 0 ? p.liquidation.toFixed(2) : "");
    if (p.collateralUsd > 0) setCoverage(COVER_AMOUNTS.reduce((a, b) => (Math.abs(b - p.collateralUsd) < Math.abs(a - p.collateralUsd) ? b : a)));
  }

  function go(k: Tab) {
    if (k === tab) return;
    setTab(k);
    history_push(k);
  }

  function switchLang() {
    const next = lang === "en" ? "vi" : "en";
    setLang(next);
    try {
      localStorage.setItem("parachute-lang", next);
    } catch {}
  }

  return {
    t, lang, switchLang, tab, go, now, toasts,
    connected, walletKey: wallet.publicKey?.toBase58() ?? "", openWallet: () => openWallet(true),
    vault, vaultMissing, apiDown, oracleStale, priceAge, priceStatus, history, change, changeWindow, demoMode,
    spot, sigma, nav, locked, util, maxUtil, capacity, sharePrice, shareValue, withdrawable, shareBal, activity, lpPnl,
    covers, allCovers, usdc, volume, feeBps, maxFeeBps, nextTier, busy,
    side, setSide, entryInput, setEntryInput, lev, setLev, liqInput, setLiqInput, coverage, setCoverage, duration, setDuration,
    entry, computedLiq, liq, q, premium, prob, strikeOk, formError,
    buy, faucet, betYes, betNo, deposit, withdraw, shock, reenter, pickPosition,
  };
}

function history_push(k: Tab) {
  window.history.pushState(null, "", k === "protect" ? window.location.pathname : "#" + k);
}

export type P = ReturnType<typeof useParachute>;
