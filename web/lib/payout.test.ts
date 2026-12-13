// Run: npx tsx --test lib/payout.test.ts
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { proportionalPayout, rakeAtSettle, winnerPayout } from "./payout";

const v = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "..", "vectors", "cover.json"), "utf8"));

test("proportional payout matches the shared vectors", () => {
  for (const c of v.cases) {
    assert.equal(proportionalPayout(BigInt(v.coverage), BigInt(v.entry), BigInt(c.price), v.curve), BigInt(c.payout), `price ${c.price}`);
  }
  assert.equal(proportionalPayout(BigInt(v.c1pct.coverage), BigInt(v.entry), BigInt(v.c1pct.price), v.curve), BigInt(v.c1pct.payout));
});

test("predict split matches the shared vectors", () => {
  const s = v.predict_split;
  const W = s.winning.reduce((a: bigint, x: number) => a + BigInt(x), 0n);
  const L = BigInt(s.losing);
  let paid = 0n;
  s.winning.forEach((w: number, i: number) => {
    const p = winnerPayout(BigInt(w), L, W);
    assert.equal(p, BigInt(s.winner_payouts[i]));
    paid += p - BigInt(w);
  });
  assert.equal(L - paid, BigInt(s.rake));
  assert.ok(rakeAtSettle(L) <= BigInt(s.rake));
});
