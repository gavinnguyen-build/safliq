// End-to-end check of Add LP with cover through the API (SPEC 6.7):
// /api/plan -> swap -> fee + position + buy_cover signed by the user ->
// /api/submit (quoter co-signs). Run against a local validator or devnet.
//   API=http://127.0.0.1:8080 RPC_URL=http://127.0.0.1:8899 CLUSTER=localnet POOL=<mainnet pool> npx tsx e2e.ts
import { Connection, Keypair, PublicKey, LAMPORTS_PER_SOL, SystemProgram, Transaction, sendAndConfirmTransaction } from "@solana/web3.js";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { buildLP, buildSwap, faucetIx, tokenBalance, type Deployment } from "../web/lib/tx";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "..");
const API = process.env.API ?? "http://127.0.0.1:8080";
const RPC = process.env.RPC_URL ?? "http://127.0.0.1:8899";
const CLUSTER = process.env.CLUSTER ?? "localnet";
const POOL = process.env.POOL ?? "5rCf1DM8LjKTw4YqhnoLcngyZYeNnQqztScTogYHAS6";
const AMOUNT = Number(process.env.AMOUNT ?? 300);
const C_BPS = Number(process.env.C_BPS ?? 3000);

async function main() {
  const conn = new Connection(RPC, "confirmed");
  const dep: Deployment = JSON.parse(fs.readFileSync(path.join(root, "deployments", `${CLUSTER}.json`), "utf8"));
  const admin = Keypair.fromSecretKey(Uint8Array.from(JSON.parse(fs.readFileSync(path.join(root, ".keys", "deployer.json"), "utf8"))));
  const user = Keypair.generate();
  await sendAndConfirmTransaction(conn, new Transaction().add(SystemProgram.transfer({ fromPubkey: admin.publicKey, toPubkey: user.publicKey, lamports: Number(process.env.USER_SOL ?? 0.2) * LAMPORTS_PER_SOL })), [admin]);
  await sendAndConfirmTransaction(conn, new Transaction().add(await faucetIx(conn, dep, user.publicKey, BigInt(AMOUNT + 50) * 1_000_000n)), [user]);
  console.log("user", user.publicKey.toBase58());

  const plan: any = await fetch(`${API}/api/plan`, { method: "POST", body: JSON.stringify({ pool: POOL, amount: AMOUNT, c_bps: C_BPS, hold_days: 7 }) }).then((r) => r.json());
  if (plan.error) throw new Error(plan.error);
  console.log("plan", plan.eval.status, plan.eval.tier, plan.eval.tenor, "premium", plan.buy_cover?.Premium, "cover_error", plan.cover_error ?? "-");
  const sym = plan.devnet_market.symbol;
  const m = dep.markets[sym];
  const usdc = BigInt(AMOUNT) * 1_000_000n;
  const sw = await buildSwap(conn, dep, user.publicKey, m, BigInt(plan.swap_usdc));
  const before = await tokenBalance(conn, new PublicKey(m.test_mint), user.publicKey);
  console.log("swap", await sendAndConfirmTransaction(conn, sw.tx, [user]), "min out", sw.minOut);
  const got = (await tokenBalance(conn, new PublicKey(m.test_mint), user.publicKey)) - before;
  const fee = BigInt(plan.safliq_swap_fee_usdc);
  const lp = await buildLP(conn, dep, user.publicKey, m, got, usdc - BigInt(plan.swap_usdc) - fee, fee, plan.eval.plan.bins, plan.buy_cover);
  lp.tx.sign([user]);
  const wire = Buffer.from(lp.tx.serialize()).toString("base64");
  console.log("lp tx bytes", lp.tx.serialize().length);
  if (!plan.quote_id) {
    // No cover: the user's own transaction, no quoter co-signature.
    const sig = await conn.sendRawTransaction(lp.tx.serialize());
    await conn.confirmTransaction(sig, "confirmed");
    console.log("lp (no cover)", sig, "position", lp.position.publicKey.toBase58());
    return;
  }
  const res: any = await fetch(`${API}/api/submit`, { method: "POST", body: JSON.stringify({ quote_id: plan.quote_id, tx: wire }) }).then((r) => r.json());
  if (res.error) throw new Error("submit: " + res.error);
  console.log("submit", res.signature, "position", lp.position.publicKey.toBase58());
  const pos: any = await fetch(`${API}/api/positions?owner=${user.publicKey.toBase58()}`).then((r) => r.json());
  console.log("positions", JSON.stringify(pos.covers?.map((c: any) => ({ status: c.cover.Status, coverage: c.cover.Coverage, payout_now: c.current_payout_usdc })), null, 0));
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
