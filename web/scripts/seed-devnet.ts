// Seeds real devnet activity so a demo shows a live vault: a few test wallets
// take test USDC from the program faucet, deposit as LPs, and buy cover.
// Everything here is an ordinary devnet transaction, the same ones the UI sends.
//
//   FUNDER=../.keys/deployer.json WALLETS=/path/to/dir RPC=<devnet rpc> npx tsx scripts/seed-devnet.ts
//
// WALLETS gets one keypair file per wallet (reused on re-runs); demo.json is the
// wallet the recording browser connects with.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { Connection, Keypair, LAMPORTS_PER_SOL, SystemProgram, Transaction, sendAndConfirmTransaction } from "@solana/web3.js";
import { DIRECTION_ABOVE, DIRECTION_BELOW, USDC, buyCoverIx, depositIx, faucetIx, loadVault } from "../lib/program";
import { liquidationPrice, yesPrice } from "../lib/pricing";

const RPC = process.env.RPC ?? "https://api.devnet.solana.com";
const DIR = process.env.WALLETS ?? "seed-wallets";
const conn = new Connection(RPC, "confirmed");
const H = 3_600, D = 86_400;

type Cover = { side: "long" | "short"; lev?: number; offset?: number; coverage: number; secs: number };
type Plan = { name: string; sol: number; faucet: number; deposit?: number; covers: Cover[] };

const PLAN: Plan[] = [
  { name: "lp-1", sol: 0.03, faucet: 10_000, deposit: 8_000, covers: [{ side: "long", lev: 10, coverage: 2_000, secs: 7 * D }] },
  { name: "lp-2", sol: 0.02, faucet: 6_000, deposit: 5_000, covers: [] },
  { name: "lp-3", sol: 0.02, faucet: 4_000, deposit: 3_000, covers: [] },
  { name: "trader-1", sol: 0.04, faucet: 1_000, covers: [{ side: "long", lev: 10, coverage: 1_000, secs: D }, { side: "long", lev: 5, coverage: 2_500, secs: 3 * D }] },
  { name: "trader-2", sol: 0.04, faucet: 1_000, covers: [{ side: "short", lev: 20, coverage: 500, secs: 4 * H }, { side: "short", lev: 10, coverage: 1_500, secs: 7 * D }] },
  { name: "trader-3", sol: 0.04, faucet: 1_000, covers: [{ side: "long", lev: 20, coverage: 750, secs: D }, { side: "short", lev: 5, coverage: 1_000, secs: 3 * D }] },
  // The recording wallet. The last cover sits 0.08% under spot for an hour, so
  // ordinary price noise is likely to touch it and the keeper pays it for real.
  {
    name: "demo", sol: 0.08, faucet: 5_000, deposit: 1_500,
    covers: [
      { side: "long", lev: 10, coverage: 1_000, secs: D },
      { side: "short", lev: 20, coverage: 500, secs: 3 * D },
      { side: "long", lev: 5, coverage: 250, secs: 7 * D },
      { side: "long", offset: -0.0008, coverage: 25, secs: H },
    ],
  },
];

function wallet(name: string): Keypair {
  const f = join(DIR, `${name}.json`);
  if (existsSync(f)) return Keypair.fromSecretKey(Uint8Array.from(JSON.parse(readFileSync(f, "utf8"))));
  const kp = Keypair.generate();
  writeFileSync(f, JSON.stringify(Array.from(kp.secretKey)), { mode: 0o600 });
  return kp;
}

async function main() {
  if (!process.env.FUNDER) throw new Error("set FUNDER to a funded devnet keypair");
  mkdirSync(DIR, { recursive: true });
  const funder = Keypair.fromSecretKey(Uint8Array.from(JSON.parse(readFileSync(process.env.FUNDER, "utf8"))));

  for (const p of PLAN) {
    const kp = wallet(p.name);
    const bal = await conn.getBalance(kp.publicKey);
    const want = Math.round(p.sol * LAMPORTS_PER_SOL);
    if (bal < want / 2) {
      await sendAndConfirmTransaction(conn, new Transaction().add(SystemProgram.transfer({ fromPubkey: funder.publicKey, toPubkey: kp.publicKey, lamports: want - bal })), [funder]);
    }
    await sendAndConfirmTransaction(conn, new Transaction().add(faucetIx(kp.publicKey, BigInt(p.faucet) * BigInt(USDC))), [kp]);
    if (p.deposit) {
      await sendAndConfirmTransaction(conn, new Transaction().add(depositIx(kp.publicKey, BigInt(p.deposit) * BigInt(USDC))), [kp]);
    }
    const bought: string[] = [];
    for (const c of p.covers) {
      const v = await loadVault(conn);
      if (!v) throw new Error("vault not initialised");
      const spot = Number(v.config.price) / USDC;
      const strike = c.lev ? liquidationPrice(c.side, spot, c.lev) : spot * (1 + (c.offset ?? 0));
      const util = Number(v.config.totalLocked) / Number(v.nav);
      const q = yesPrice(spot, strike, c.secs / D, v.config.sigmaBps / 10_000, util);
      await sendAndConfirmTransaction(
        conn,
        new Transaction().add(
          buyCoverIx(kp.publicKey, v.config.coverCount, {
            strike: BigInt(Math.round(strike * USDC)),
            direction: c.side === "long" ? DIRECTION_BELOW : DIRECTION_ABOVE,
            coverage: BigInt(c.coverage) * BigInt(USDC),
            durationSecs: c.secs,
            maxPremium: BigInt(Math.ceil(c.coverage * q * 1.05 * USDC)) + 10_000n,
          }),
        ),
        [kp],
      );
      bought.push(`#${v.config.coverCount} ${c.side} $${c.coverage} @ ${strike.toFixed(2)}`);
    }
    console.log(`${p.name.padEnd(9)} ${kp.publicKey.toBase58()}  faucet $${p.faucet}${p.deposit ? `  deposit $${p.deposit}` : ""}  ${bought.join(", ")}`);
  }
  const v = await loadVault(conn);
  if (v) console.log(`vault NAV $${(Number(v.nav) / USDC).toFixed(0)}, locked $${(Number(v.config.totalLocked) / USDC).toFixed(0)}, covers ${v.config.coverCount}`);
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
