"use client";
// Token logos from CoinGecko (/api/logos -> /onchain/networks/solana/tokens/multi).
// Requests from every card on the page are batched into one call; a token
// with no logo, or one that fails to load, keeps its letter.
import { useSyncExternalStore, useState } from "react";
import { API_URL } from "@/lib/safliq";

// Mainnet mints of common quote tokens, so "X / SOL" gets both logos.
export const QUOTE_MINTS: Record<string, string> = {
  SOL: "So11111111111111111111111111111111111111112",
  USDC: "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v",
  USDT: "Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB",
  JUP: "JUPyiwrYJFskUPiHa7hkeR8VUtAeFoSYbKedZNsDvCN",
  cbBTC: "cbbtcf3aa214zXHbiAZQwf4122FBYbraNdFqgw4iMij",
};

const logos = new Map<string, string | null>(); // null: asked, no logo
const pending = new Set<string>();
const subs = new Set<() => void>();
let timer: ReturnType<typeof setTimeout> | null = null;
let version = 0;

function flush() {
  timer = null;
  const batch = [...pending].slice(0, 200);
  batch.forEach((m) => pending.delete(m));
  if (pending.size) timer = setTimeout(flush, 0);
  fetch(`${API_URL}/api/logos?mints=${batch.join(",")}`)
    .then((r) => (r.ok ? r.json() : { logos: {} }))
    .catch(() => ({ logos: {} }))
    .then((d: { logos?: Record<string, string> }) => {
      for (const m of batch) logos.set(m, d.logos?.[m] ?? null);
      version++;
      subs.forEach((f) => f());
    });
}

function want(mint: string) {
  if (logos.has(mint) || pending.has(mint)) return;
  pending.add(mint);
  if (!timer) timer = setTimeout(flush, 30);
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => subs.delete(f);
}

export function useLogo(mint?: string): string | undefined {
  useSyncExternalStore(subscribe, () => version, () => 0);
  if (!mint) return undefined;
  if (!logos.has(mint)) want(mint);
  return logos.get(mint) ?? undefined;
}

/** The logo for a token, or its first letter (or "$" for USDC) as before. */
export function TokenGlyph({ symbol, mint }: { symbol: string; mint?: string }) {
  const src = useLogo(mint ?? QUOTE_MINTS[symbol]);
  const [bad, setBad] = useState<string>();
  const [loaded, setLoaded] = useState<string>();
  const letter = symbol === "USDC" ? "$" : symbol.slice(0, 1);
  if (src && bad !== src)
    // The letter stays visible until the image has loaded (the logo CDN can be slow).
    return (
      <>
        {letter}
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src={src} alt={symbol} onLoad={() => setLoaded(src)} onError={() => setBad(src)} style={{ position: "absolute", inset: 0, width: "100%", height: "100%", borderRadius: "50%", objectFit: "cover", background: "#0B0712", opacity: loaded === src ? 1 : 0, transition: "opacity .2s" }} />
      </>
    );
  return <>{letter}</>;
}
