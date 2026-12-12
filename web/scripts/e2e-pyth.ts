// Checks the trustless payout path on devnet: two tiny covers with strikes a
// hair below and above spot, then waits for the real Pyth price to touch one
// and for the keeper to pay it with settle_cover_pyth (no demo shock).
//
//   RPC=... API=http://127.0.0.1:8080 FUNDER=../.keys/deployer.json npx tsx scripts/e2e-pyth.ts
import { readFileSync } from "node:fs";
import { Connection, Keypair, LAMPORTS_PER_SOL, SystemProgram, Transaction, sendAndConfirmTransaction } from "@solana/web3.js";
import { ADDR, DIRECTION_ABOVE, DIRECTION_BELOW, USDC, ata, buyCoverIx, faucetIx, loadVault, tokenBalance } from "../lib/program";

const conn = new Connection(process.env.RPC ?? "https://api.devnet.solana.com", "confirmed");
const API = process.env.API ?? "http://127.0.0.1:8080";
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const funder = Keypair.fromSecretKey(Uint8Array.from(JSON.parse(readFileSync(process.env.FUNDER!, "utf8"))));
  const trader = Keypair.generate();
  await sendAndConfirmTransaction(
    conn,
    new Transaction().add(
      SystemProgram.transfer({ fromPubkey: funder.publicKey, toPubkey: trader.publicKey, lamports: 0.05 * LAMPORTS_PER_SOL }),
    ),
    [funder],
  );
  await sendAndConfirmTransaction(conn, new Transaction().add(faucetIx(trader.publicKey, 100n * BigInt(USDC))), [trader]);
  const usdc = ata(trader.publicKey, ADDR.usdcMint);

  const ids: bigint[] = [];
  for (const dir of [DIRECTION_BELOW, DIRECTION_ABOVE]) {
    const v = await loadVault(conn);
    if (!v) throw new Error("vault missing");
    const spot = v.config.price;
    const strike = dir === DIRECTION_BELOW ? (spot * 9997n) / 10000n : (spot * 10003n) / 10000n;
    await sendAndConfirmTransaction(
      conn,
      new Transaction().add(
        buyCoverIx(trader.publicKey, v.config.coverCount, {
          strike,
          direction: dir,
          coverage: 20n * BigInt(USDC),
          durationSecs: 3600,
          maxPremium: 20n * BigInt(USDC),
        }),
      ),
      [trader],
    );
    ids.push(v.config.coverCount);
    console.log(`cover #${v.config.coverCount} ${dir === 0 ? "≤" : "≥"} $${(Number(strike) / USDC).toFixed(4)} (spot $${(Number(spot) / USDC).toFixed(4)})`);
  }
  const before = await tokenBalance(conn, usdc);
  const health = await (await fetch(`${API}/api/price`)).json();
  if (health.shockActive) throw new Error("a demo shock is active; this test needs the real price");

  for (let i = 0; i < 90; i++) {
    await sleep(4000);
    const covers: { id: number; status: number }[] = await (await fetch(`${API}/api/covers?owner=${trader.publicKey.toBase58()}`)).json();
    const paid = covers.filter((c) => c.status === 1 && ids.includes(BigInt(c.id)));
    if (paid.length) {
      const after = await tokenBalance(conn, usdc);
      console.log(`PAID cover #${paid.map((c) => c.id).join(",")} after ~${(i + 1) * 4}s, received $${(Number(after - before) / USDC).toFixed(2)}`);
      return;
    }
  }
  throw new Error("no cover paid within 6 minutes (price may simply not have moved 0.03%)");
}

main().then(
  () => console.log("PYTH E2E OK"),
  (e) => {
    console.error("PYTH E2E FAILED:", e);
    process.exit(1);
  },
);
