// Mirrors programs/parachute/src/pricing.rs so the UI can show a quote before
// sending. The on-chain price is authoritative; the UI adds slippage room.

const MARKUP = 1.25;
const BASE_SPREAD = 0.004;
const UTIL_SPREAD = 0.02;

function normCdf(x: number): number {
  const k = 1 / (1 + 0.2316419 * Math.abs(x));
  const d = 0.3989423 * Math.exp((-x * x) / 2);
  const p = d * k * (0.3193815 + k * (-0.3565638 + k * (1.781478 + k * (-1.821256 + k * 1.330274))));
  return x > 0 ? 1 - p : p;
}

export function touchProbability(spot: number, strike: number, days: number, sigmaDaily: number): number {
  const sigma = sigmaDaily * Math.sqrt(days);
  if (sigma <= 0) return 0;
  return 2 * (1 - normCdf(Math.abs(Math.log(strike / spot)) / sigma));
}

export function yesPrice(spot: number, strike: number, days: number, sigmaDaily: number, util: number): number {
  const p = touchProbability(spot, strike, days, sigmaDaily) * MARKUP + BASE_SPREAD + util * UTIL_SPREAD;
  return Math.min(0.95, Math.max(0.005, p));
}

/** Liquidation price of an isolated perp position, ignoring fees and funding. */
export function liquidationPrice(side: "long" | "short", entry: number, leverage: number, maintenance = 0.01): number {
  return side === "long" ? entry * (1 - 1 / leverage + maintenance) : entry * (1 + 1 / leverage - maintenance);
}
