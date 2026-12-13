// Proportional cover payout (SPEC 5.2, CLAUDE.md invariant 2) and the
// Predict split (SPEC 6A), the same integer formulas as programs/safliq
// (math.rs) and backend/pricing (cover.go). Tested against vectors/cover.json.
export const PPM = 1_000_000n;

export function curveValid(c: readonly (number | bigint)[]): boolean {
  if (c.length !== 16 || BigInt(c[0]) !== 0n || BigInt(c[15]) !== PPM) return false;
  for (let i = 1; i < 16; i++) if (BigInt(c[i]) < BigInt(c[i - 1])) return false;
  return true;
}

/** payout = coverage · (1e6 − v(P)) / 1e6 for P < P0, else 0; v is the linear
 * interpolation of the 16-point curve at x = 15·P/P0; integer, round down. */
export function proportionalPayout(coverage: bigint, entry: bigint, price: bigint, curve: readonly (number | bigint)[]): bigint {
  if (entry === 0n) throw new Error("entry price is zero");
  if (!curveValid(curve)) throw new Error("invalid curve");
  if (price >= entry) return 0n;
  const x = price * 15n;
  const j = x / entry;
  const rem = x - j * entry;
  const cj = BigInt(curve[Number(j)]);
  const v = cj + ((BigInt(curve[Number(j) + 1]) - cj) * rem) / entry;
  return (coverage * (PPM - v)) / PPM;
}

/** Winner's claim: stake + floor(0.8 · L · stake / W). */
export function winnerPayout(stake: bigint, losing: bigint, winning: bigint): bigint {
  if (winning === 0n) return stake;
  return stake + (8n * losing * stake) / (10n * winning);
}

/** The vault's rake at settlement: floor(0.2 · L); claim dust also goes to the vault. */
export function rakeAtSettle(losing: bigint): bigint {
  return (2n * losing) / 10n;
}
