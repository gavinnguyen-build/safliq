// Devnet staging (SPEC 11). Idempotent: every step checks what exists and
// records addresses in deployments/<cluster>.json as it goes.
//
//   cd scripts && RPC_URL=https://api.devnet.solana.com npx tsx stage.ts
//
// Env: RPC_URL (default devnet), CLUSTER (devnet|localnet, names the output
// file), MARKETS (default markets.json). Mainnet prices come from CoinGecko
// (COINGECKO_API_KEY from backend/.env); nothing is hand-set.
import * as anchor from "@coral-xyz/anchor";
import * as DLMMmod from "@meteora-ag/dlmm";
import {
  AddressLookupTableProgram,
  ComputeBudgetProgram,
  Connection,
  Keypair,
  PublicKey,
  SystemProgram,
  Transaction,
  TransactionInstruction,
  sendAndConfirmTransaction,
} from "@solana/web3.js";
import {
  TOKEN_PROGRAM_ID,
  createMint,
  getOrCreateAssociatedTokenAccount,
  mintTo,
  getAssociatedTokenAddressSync,
} from "@solana/spl-token";
import BN from "bn.js";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

// The SDK ships CJS with a default export object.
const DLMM: any = (DLMMmod as any).default ?? DLMMmod;
const { StrategyType, ActivationType } = DLMMmod as any;

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "..");
const RPC = process.env.RPC_URL ?? "https://api.devnet.solana.com";
const CLUSTER = process.env.CLUSTER ?? "devnet";
const OUT = path.join(root, "deployments", `${CLUSTER}.json`);
const USDC = 1_000_000n;

type MarketCfg = {
  symbol: string; // test token symbol, e.g. "tSOL"
  mirrors: string; // mainnet token symbol
  mainnet_pool: string; // mainnet DLMM pool the market follows
  mainnet_mint: string;
  decimals: number;
  tier: number; // 0 New, 1 Emerging, 2 Established, 3 Core
  max_tenor_secs: number; // validated tenor (0 = no cover)
  max_coverage_usd: number; // 0 = none
  replay?: boolean;
  predict?: boolean;
};

function key(name: string): Keypair {
  const p = path.join(root, ".keys", `${name}.json`);
  return Keypair.fromSecretKey(Uint8Array.from(JSON.parse(fs.readFileSync(p, "utf8"))));
}

function envKey(name: string): string {
  const env = fs.readFileSync(path.join(root, "backend", ".env"), "utf8");
  const line = env.split("\n").find((l) => l.startsWith(name + "="));
  if (!line) throw new Error(`${name} missing in backend/.env`);
  return line.slice(name.length + 1).trim().replace(/^"|"$/g, "");
}

async function mainnetPrices(all: string[]): Promise<Record<string, { price: number; asOf: string; source: string }>> {
  const out: Record<string, { price: number; asOf: string; source: string }> = {};
  const uniq = [...new Set(all)];
  for (let i = 0; i < uniq.length; i += 30) Object.assign(out, await pricesChunk(uniq.slice(i, i + 30)));
  return out;
}

async function pricesChunk(mints: string[]): Promise<Record<string, { price: number; asOf: string; source: string }>> {
  const src = `/onchain/simple/networks/solana/token_price/${mints.join(",")}`;
  const res = await fetch("https://pro-api.coingecko.com/api/v3" + src, {
    headers: { "x-cg-pro-api-key": envKey("COINGECKO_API_KEY") },
  });
  if (!res.ok) throw new Error(`CoinGecko ${src}: HTTP ${res.status}`);
  const body: any = await res.json();
  const out: Record<string, { price: number; asOf: string; source: string }> = {};
  for (const m of mints) {
    const v = body?.data?.attributes?.token_prices?.[m];
    if (!v) throw new Error(`CoinGecko returned no price for ${m}`);
    out[m] = { price: Number(v), asOf: new Date().toISOString(), source: src };
  }
  return out;
}

// The replay market (SPEC 12) is created at the recorded price where the
// playback starts: the close of the minute candle ending one hour into the
// window (deployments/replay.json), from CoinGecko pool OHLCV.
async function replayPrice(): Promise<{ price: number; asOf: string; source: string }> {
  const w = JSON.parse(fs.readFileSync(path.join(root, "deployments", "replay.json"), "utf8"));
  const at = w.start + 3600;
  const src = `/onchain/networks/solana/pools/${w.pool}/ohlcv/minute?aggregate=1&before_timestamp=${at}&limit=1&currency=usd&token=${w.side}`;
  const res = await fetch("https://pro-api.coingecko.com/api/v3" + src, { headers: { "x-cg-pro-api-key": envKey("COINGECKO_API_KEY") } });
  if (!res.ok) throw new Error(`CoinGecko ${src}: HTTP ${res.status}`);
  const body: any = await res.json();
  const c = body?.data?.attributes?.ohlcv_list?.[0];
  if (!c) throw new Error("no replay candle");
  return { price: Number(c[4]), asOf: new Date(c[0] * 1000).toISOString(), source: src };
}

function load(): any {
  try {
    return JSON.parse(fs.readFileSync(OUT, "utf8"));
  } catch {
    return {};
  }
}
function save(d: any) {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  fs.writeFileSync(OUT, JSON.stringify(d, null, 2) + "\n");
}

async function main() {
  const conn = new Connection(RPC, "confirmed");
  const admin = key("deployer");
  const oracle = key("oracle");
  const quoter = key("quoter");
  const bot = key("bot");
  const idl = JSON.parse(fs.readFileSync(path.join(here, "idl", "safliq.json"), "utf8"));
  const provider = new anchor.AnchorProvider(conn, new anchor.Wallet(admin), { commitment: "confirmed" });
  const program = new anchor.Program(idl, provider) as any;
  const pid = program.programId as PublicKey;
  const pda = (...seeds: (Buffer | Uint8Array)[]) => PublicKey.findProgramAddressSync(seeds, pid)[0];
  const vaultState = pda(Buffer.from("vault_state"));
  const usdcMint = pda(Buffer.from("usdc_mint"));
  const shareMint = pda(Buffer.from("share_mint"));
  const vault = pda(Buffer.from("vault"));
  const escrow = pda(Buffer.from("escrow"));
  const treasury = pda(Buffer.from("treasury"));
  const markets: MarketCfg[] = JSON.parse(fs.readFileSync(path.join(here, process.env.MARKETS ?? "markets.json"), "utf8"));
  // On-demand mirrors added by the API's "Enable on devnet" (decisions.md 2026-12-14).
  const dynFile = path.join(here, "markets.dynamic.json");
  if (!process.env.MARKETS && fs.existsSync(dynFile)) markets.push(...JSON.parse(fs.readFileSync(dynFile, "utf8")));

  // ONLY=tA,tB stages just those markets (the API's on-demand mirrors), so a
  // run does not walk every market already staged.
  const only = process.env.ONLY ? new Set(process.env.ONLY.split(",").map((x) => x.trim()).filter(Boolean)) : null;
  const todo = only ? markets.filter((m) => only.has(m.symbol)) : markets;

  const d = load();
  d.cluster = CLUSTER;
  d.rpc = RPC.includes("api-key") ? "(redacted)" : RPC;
  d.program_id = pid.toBase58();
  d.staged_at = d.staged_at ?? new Date().toISOString(); // vault launch: start of the coverage-ratio window (SPEC 6.11)
  d.dlmm_program = "LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo";
  Object.assign(d, {
    admin: admin.publicKey.toBase58(),
    oracle: oracle.publicKey.toBase58(),
    quoter: quoter.publicKey.toBase58(),
    bot: bot.publicKey.toBase58(),
    vault_state: vaultState.toBase58(),
    usdc_mint: usdcMint.toBase58(),
    share_mint: shareMint.toBase58(),
    vault: vault.toBase58(),
    escrow: escrow.toBase58(),
    treasury: treasury.toBase58(),
  });
  save(d);

  // Fund the role wallets with a little SOL for fees.
  for (const k of [oracle, quoter, bot]) {
    const bal = await conn.getBalance(k.publicKey);
    if (bal < 200_000_000) {
      await sendAndConfirmTransaction(conn, new Transaction().add(SystemProgram.transfer({ fromPubkey: admin.publicKey, toPubkey: k.publicKey, lamports: 300_000_000 })), [admin]);
    }
  }

  // 1. Vault (also creates the tUSDC mint with its faucet) — SPEC 11 step 1, 3.
  if (!(await conn.getAccountInfo(vaultState))) {
    await program.methods
      .initialize(oracle.publicKey, quoter.publicKey, bot.publicKey, 1000)
      .accounts({ admin: admin.publicKey, vaultState, usdcMint, shareMint, vault, escrow, treasury, tokenProgram: TOKEN_PROGRAM_ID, systemProgram: SystemProgram.programId, rent: anchor.web3.SYSVAR_RENT_PUBKEY })
      .rpc();
    console.log("vault initialized");
  }
  const faucet = async (who: Keypair, amount: bigint) => {
    let left = amount;
    while (left > 0n) {
      const n = left > 10_000n * USDC ? 10_000n * USDC : left;
      await program.methods
        .faucet(new BN(n.toString()))
        .accounts({ user: who.publicKey, vaultState, usdcMint, userUsdc: getAssociatedTokenAddressSync(usdcMint, who.publicKey) })
        .signers([who])
        .rpc();
      left -= n;
    }
  };
  // 50,000 tUSDC of team underwriter capital (README "Limits").
  const vsAcc = await program.account.vaultState.fetch(vaultState);
  const vaultBal = BigInt((await conn.getTokenAccountBalance(vault)).value.amount);
  if (vaultBal === 0n) {
    await faucet(admin, 50_000n * USDC);
    await program.methods
      .deposit(new BN((50_000n * USDC).toString()))
      .accounts({ user: admin.publicKey, vaultState, usdcMint, shareMint, vault, userUsdc: getAssociatedTokenAddressSync(usdcMint, admin.publicKey), userShares: getAssociatedTokenAddressSync(shareMint, admin.publicKey) })
      .rpc();
    console.log("vault seeded with 50,000 tUSDC");
  }
  void vsAcc;

  // 2. Markets: test mint, DLMM pool at the mainnet price, liquidity, bin arrays.
  const prices = await mainnetPrices(todo.filter((m) => !m.replay && !d.markets?.[m.symbol]?.created_price_usd).map((m) => m.mainnet_mint));
  for (const m of todo) if (m.replay) prices[m.mainnet_mint] = await replayPrice();
  d.markets = d.markets ?? {};
  for (const m of todo) {
    const rec = (d.markets[m.symbol] = d.markets[m.symbol] ?? {});
    Object.assign(rec, { mirrors: m.mirrors, mainnet_pool: m.mainnet_pool, mainnet_mint: m.mainnet_mint, decimals: m.decimals, tier: m.tier, max_tenor_secs: m.max_tenor_secs, max_coverage_usd: m.max_coverage_usd, replay: !!m.replay, predict: !!m.predict, dynamic: !!(m as any).dynamic });
    if (!rec.test_mint) {
      const mint = await createMint(conn, admin, admin.publicKey, null, m.decimals);
      rec.test_mint = mint.toBase58();
      save(d);
    }
    const mint = new PublicKey(rec.test_mint);
    const px = prices[m.mainnet_mint];
    if (rec.created_price_usd === undefined && !px) throw new Error(`${m.symbol}: no mainnet price for ${m.mainnet_mint}`);
    rec.created_price_usd = rec.created_price_usd ?? px.price;
    rec.created_price_source = rec.created_price_source ?? px.source;
    rec.created_price_as_of = rec.created_price_as_of ?? px.asOf;
    const binStep = 80;
    // The creator must hold token X (DLMM "token launch proof"); mint the
    // seed supply first: $40k at the creation price.
    const seedTokens = BigInt(Math.floor((20_000 / rec.created_price_usd) * 10 ** m.decimals));
    if (!rec.minted) {
      const ata = await getOrCreateAssociatedTokenAccount(conn, admin, mint, admin.publicKey);
      await mintTo(conn, admin, mint, ata.address, admin, seedTokens * 2n);
      await faucet(admin, 20_000n * USDC); // also token Y for the launch proof
      rec.minted = true;
      save(d);
    }
    if (!rec.lb_pair) {
      const pricePerLamport = DLMM.getPricePerLamport(m.decimals, 6, rec.created_price_usd);
      const activeId = DLMM.getBinIdFromPrice(pricePerLamport, binStep, true);
      const tx: Transaction = await DLMM.createCustomizablePermissionlessLbPair(
        conn, new BN(binStep), mint, usdcMint, new BN(activeId), new BN(30), ActivationType.Timestamp, false, admin.publicKey, undefined, false, undefined, undefined, { cluster: "devnet" },
      );
      await sendAndConfirmTransaction(conn, tx, [admin]);
      // The pair address is derived from the two mints and the bin step.
      const lb = (DLMMmod as any).deriveCustomizablePermissionlessLbPair(mint, usdcMint, new PublicKey(d.dlmm_program))[0];
      rec.lb_pair = lb.toBase58();
      rec.active_id = activeId;
      save(d);
      console.log(`${m.symbol}: pool ${rec.lb_pair} at $${rec.created_price_usd}`);
    }
    const pool = await DLMM.create(conn, new PublicKey(rec.lb_pair), { cluster: "devnet" });
    // Pre-initialize bin arrays across +-40% (SPEC 11).
    if (!rec.bin_arrays) {
      const lo = Math.floor(Math.log(0.6) / Math.log(1 + binStep / 10_000));
      const hi = Math.ceil(Math.log(1.4) / Math.log(1 + binStep / 10_000));
      const active = pool.lbPair.activeId;
      const idx = new Set<number>();
      for (let b = active + lo; b <= active + hi; b++) idx.add(Math.floor(b / 70));
      const ixs: TransactionInstruction[] = await pool.initializeBinArrays([...idx].map((i) => new BN(i)), admin.publicKey);
      // The SDK prepends its own compute-budget instruction: keep it once.
      const cb = ixs.filter((ix) => ix.programId.equals(ComputeBudgetProgram.programId)).slice(0, 1);
      const work = ixs.filter((ix) => !ix.programId.equals(ComputeBudgetProgram.programId));
      for (let i = 0; i < work.length; i += 3) {
        const tx = new Transaction().add(...cb, ...work.slice(i, i + 3));
        await sendAndConfirmTransaction(conn, tx, [admin]);
      }
      rec.bin_arrays = [...idx];
      save(d);
    }
    // Seed liquidity around the price: one Spot position of 69 bins, worth
    // $20k each side at the creation price.
    if (!rec.seed_position) {
      const pos = Keypair.generate();
      const tokens = seedTokens;
      const active = pool.lbPair.activeId;
      const tx: Transaction = await pool.initializePositionAndAddLiquidityByStrategy({
        positionPubKey: pos.publicKey,
        totalXAmount: new BN(tokens.toString()),
        totalYAmount: new BN((20_000n * USDC).toString()),
        strategy: { minBinId: active - 34, maxBinId: active + 34, strategyType: StrategyType.Spot },
        user: admin.publicKey,
        slippage: 1,
      });
      await sendAndConfirmTransaction(conn, tx, [admin, pos]);
      rec.seed_position = pos.publicKey.toBase58();
      save(d);
      console.log(`${m.symbol}: seeded`);
    }
    // 4. init_market for the (mainnet pool, devnet pool) pair.
    const market = pda(Buffer.from("market"), new PublicKey(m.mainnet_pool).toBuffer());
    rec.market = market.toBase58();
    if (!(await conn.getAccountInfo(market))) {
      await program.methods
        .initMarket(new PublicKey(m.mainnet_pool), new PublicKey(rec.lb_pair), mint, m.tier, m.max_tenor_secs, new BN(Math.round(m.max_coverage_usd * 1e6)), !!m.replay)
        .accounts({ admin: admin.publicKey, vaultState, market })
        .rpc();
      console.log(`${m.symbol}: market ${market.toBase58()}`);
    }
    save(d);
  }

  // 5. Address lookup tables for the Add LP transaction. A table holds at
  // most 256 addresses: the shared table takes the common accounts and the
  // first markets; a market that no longer fits gets its own table with the
  // common accounts and its 6 (rec.lookup_table).
  const createAlt = async (): Promise<PublicKey> => {
    // recentSlot must be in the SlotHashes sysvar of the node that runs the
    // transaction: take a slot that produced a block (skipped slots are not
    // there), a few back from the tip so a lagging RPC node has it, and try
    // older ones if it is still refused.
    const tip = await conn.getSlot("finalized");
    const blocks = (await conn.getBlocks(tip - 60, tip, "finalized")).reverse();
    let lastErr: unknown;
    for (const slot of blocks.filter((_, i) => i >= 3).slice(0, 6)) {
      const [ix, alt] = AddressLookupTableProgram.createLookupTable({ authority: admin.publicKey, payer: admin.publicKey, recentSlot: slot });
      try {
        await sendAndConfirmTransaction(conn, new Transaction().add(ix), [admin]);
        return alt;
      } catch (e) {
        lastErr = e;
        if (!String(e).includes("not a recent slot")) throw e;
      }
    }
    throw lastErr ?? new Error("no recent slot accepted");
  };
  const extendAlt = async (alt: PublicKey, addrs: PublicKey[]) => {
    const have = new Set(((await conn.getAddressLookupTable(alt)).value?.state.addresses ?? []).map((a) => a.toBase58()));
    const missing = addrs.filter((a, i) => !have.has(a.toBase58()) && addrs.findIndex((b) => b.equals(a)) === i);
    for (let i = 0; i < missing.length; i += 20) {
      const ix = AddressLookupTableProgram.extendLookupTable({ lookupTable: alt, authority: admin.publicKey, payer: admin.publicKey, addresses: missing.slice(i, i + 20) });
      await sendAndConfirmTransaction(conn, new Transaction().add(ix), [admin]);
    }
    return have.size + missing.length;
  };
  const common: PublicKey[] = [pid, vaultState, usdcMint, vault, treasury, escrow, TOKEN_PROGRAM_ID, SystemProgram.programId, ComputeBudgetProgram.programId, new PublicKey(d.dlmm_program)];
  if (!d.lookup_table) {
    d.lookup_table = (await createAlt()).toBase58();
    save(d);
  }
  {
    const shared = new PublicKey(d.lookup_table);
    let inShared = new Set(((await conn.getAddressLookupTable(shared)).value?.state.addresses ?? []).map((a) => a.toBase58()));
    if (common.some((a) => !inShared.has(a.toBase58()))) {
      d.lookup_table_extended = await extendAlt(shared, common);
      inShared = new Set(((await conn.getAddressLookupTable(shared)).value?.state.addresses ?? []).map((a) => a.toBase58()));
    }
    for (const m of todo) {
      const rec = d.markets[m.symbol];
      if (rec.lookup_table) continue;
      const pool = await DLMM.create(conn, new PublicKey(rec.lb_pair), { cluster: "devnet" });
      const own = [new PublicKey(rec.lb_pair), new PublicKey(rec.market), new PublicKey(rec.test_mint), pool.lbPair.reserveX, pool.lbPair.reserveY, pool.lbPair.oracle];
      const need = own.filter((a) => !inShared.has(a.toBase58()));
      if (need.length === 0) continue;
      if (inShared.size + need.length <= 256) {
        d.lookup_table_extended = await extendAlt(shared, need);
        need.forEach((a) => inShared.add(a.toBase58()));
      } else {
        const alt = await createAlt();
        rec.lookup_table = alt.toBase58();
        save(d);
        await extendAlt(alt, [...common, ...own]);
        console.log(`${m.symbol}: own lookup table ${alt.toBase58()}`);
      }
      save(d);
    }
  }

  // 6. BOT wallet with tUSDC (its bets are tagged BOT on-chain).
  const botAta = getAssociatedTokenAddressSync(usdcMint, bot.publicKey);
  const botBal = await conn.getTokenAccountBalance(botAta).then((r) => BigInt(r.value.amount)).catch(() => 0n);
  if (botBal < 1_000n * USDC) {
    await faucet(bot, 5_000n * USDC);
  }
  save(d);
  console.log(`wrote ${OUT}`);
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
