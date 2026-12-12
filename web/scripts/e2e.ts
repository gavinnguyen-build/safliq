// End-to-end check against a running chain + Go backend.
//
//   RPC=http://127.0.0.1:8899 API=http://127.0.0.1:8080 npx tsx scripts/e2e.ts
//
// A fresh trader gets test USDC, buys liquidation cover for a 10x long, the
// demo shock crashes the oracle price, and the Go keeper must pay the cover.
import { readFileSync } from "node:fs";
import { Connection, Keypair, LAMPORTS_PER_SOL, SystemProgram, Transaction, sendAndConfirmTransaction } from "@solana/web3.js";
import { ADDR, DIRECTION_BELOW, USDC, ata, buyCoverIx, faucetIx, loadVault, tokenBalance } from "../lib/program";
import { liquidationPrice, yesPrice } from "../lib/pricing";

const RPC = process.env.RPC ?? "http://127.0.0.1:8899";
const API = process.env.API ?? "http://127.0.0.1:8080";
const conn = new Connection(RPC, "confirmed");
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const fmt = (v: bigint | number) => `$${(Number(v) / USDC).toFixed(2)}`;

async function main() {
  const trader = Keypair.generate();
  if (process.env.FUNDER) {
    // Devnet airdrops are rate-limited: fund the trader from a local keypair.
    const funder = Keypair.fromSecretKey(Uint8Array.from(JSON.parse(readFileSync(process.env.FUNDER, "utf8"))));
    await sendAndConfirmTransaction(
      conn,
      new Transaction().add(SystemProgram.transfer({ fromPubkey: funder.publicKey, toPubkey: trader.publicKey, lamports: 0.05 * LAMPORTS_PER_SOL })),
      [funder],
    );
  } else {
    const sig = await conn.requestAirdrop(trader.publicKey, 2 * LAMPORTS_PER_SOL);
    await conn.confirmTransaction(sig, "confirmed");
  }

  await sendAndConfirmTransaction(conn, new Transaction().add(faucetIx(trader.publicKey, 1_000n * BigInt(USDC))), [trader]);
  const usdc = ata(trader.publicKey, ADDR.usdcMint);
  const start = await tokenBalance(conn, usdc);
  console.log("trader", trader.publicKey.toBase58(), "USDC", fmt(start));

  const v = await loadVault(conn);
  if (!v) throw new Error("vault not initialised");
  const spot = Number(v.config.price) / USDC;
  const liq = liquidationPrice("long", spot, 10);
  const coverage = 1_000;
  const util = Number(v.config.totalLocked) / Number(v.nav);
  const quote = coverage * yesPrice(spot, liq, 1, v.config.sigmaBps / 10_000, util);
  console.log(`spot $${spot.toFixed(2)}, 10x long liq $${liq.toFixed(2)}, quote ${quote.toFixed(2)} for $${coverage} / 24h`);

  const id = v.config.coverCount;
  await sendAndConfirmTransaction(
    conn,
    new Transaction().add(
      buyCoverIx(trader.publicKey, id, {
        strike: BigInt(Math.round(liq * USDC)),
        direction: DIRECTION_BELOW,
        coverage: BigInt(coverage * USDC),
        durationSecs: 86_400,
        maxPremium: BigInt(Math.ceil(quote * 1.05 * USDC)) + 10_000n,
      }),
    ),
    [trader],
  );
  const afterBuy = await tokenBalance(conn, usdc);
  console.log(`cover #${id} bought, premium paid ${fmt(start - afterBuy)}`);

  const demoHeaders = process.env.DEMO_TOKEN ? { "X-Demo-Token": process.env.DEMO_TOKEN } : undefined;
  const res = await fetch(`${API}/api/demo/shock?pct=-11&seconds=120`, { method: "POST", headers: demoHeaders });
  if (!res.ok) throw new Error("shock failed: " + (await res.text()));
  console.log("demo shock -11% sent, waiting for keeper…");

  for (let i = 0; i < 60; i++) {
    await sleep(2000);
    const covers: { id: number; status: number }[] = await (await fetch(`${API}/api/covers?owner=${trader.publicKey.toBase58()}`)).json();
    const c = covers.find((x) => BigInt(x.id) === id);
    if (c?.status === 1) {
      const end = await tokenBalance(conn, usdc);
      console.log(`PAID after ~${(i + 1) * 2}s: trader USDC ${fmt(end)} (received ${fmt(end - afterBuy)})`);
      await fetch(`${API}/api/demo/shock?pct=0&seconds=0`, { method: "POST", headers: demoHeaders });
      if (end - afterBuy !== BigInt(coverage * USDC)) throw new Error("payout amount mismatch");
      return;
    }
  }
  throw new Error("cover was not paid within 120s");
}

main().then(
  () => console.log("E2E OK"),
  (e) => {
    console.error("E2E FAILED:", e);
    process.exit(1);
  },
);
