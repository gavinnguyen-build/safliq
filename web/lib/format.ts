import { USDC } from "./program";

export const usd = (n: number, d = 2) =>
  (n < 0 ? "−$" : "$") + Math.abs(n).toLocaleString("en-US", { minimumFractionDigits: d, maximumFractionDigits: d });

/** $3,200 -> "$3.2k" */
export const usdShort = (n: number) =>
  n >= 1_000_000 ? `$${+(n / 1_000_000).toFixed(1)}M` : n >= 1_000 ? `$${+(n / 1_000).toFixed(1)}k` : usd(n, 0);

export const px = (n: number) => n.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
export const pct = (n: number, d = 1) => `${(n * 100).toFixed(d)}%`;
export const fromMicro = (v: bigint | number) => Number(v) / USDC;
/** price per $1 as cents: 0.049 -> "4.9¢" */
export const cents = (q: number) => `${(q * 100).toFixed(q < 0.1 ? 1 : 1)}¢`;
export const clock = (unix: number) =>
  new Date(unix * 1000).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
export const shortAddr = (a: string) => `${a.slice(0, 4)}…${a.slice(-4)}`;
