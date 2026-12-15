// Client-side transaction builders (SPEC 6.7, 8). Shared by the web app and
// scripts/e2e.ts. The user's wallet signs first; a cover transaction then
// goes to /api/submit for the quoter's signature.
import * as anchor from "@coral-xyz/anchor";
import * as DLMMmod from "@meteora-ag/dlmm";
import {
  ComputeBudgetProgram,
  Connection,
  Keypair,
  PublicKey,
  SystemProgram,
  Transaction,
  TransactionInstruction,
  TransactionMessage,
  VersionedTransaction,
  AddressLookupTableAccount,
} from "@solana/web3.js";
import {
  ASSOCIATED_TOKEN_PROGRAM_ID,
  TOKEN_PROGRAM_ID,
  createAssociatedTokenAccountIdempotentInstruction,
  createTransferInstruction,
  getAssociatedTokenAddressSync,
} from "@solana/spl-token";
import BN from "bn.js";
import idl from "./idl/safliq.json";

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const DLMM: any = (DLMMmod as any).default ?? DLMMmod;
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const { StrategyType } = DLMMmod as any;

export type Deployment = {
  cluster: string;
  program_id: string;
  vault_state: string;
  usdc_mint: string;
  share_mint: string;
  vault: string;
  escrow: string;
  treasury: string;
  quoter: string;
  markets: Record<string, DeployedMarket>;
};

export type DeployedMarket = {
  lookup_table?: string; // own table when the shared one is full (stage.ts)
  mirrors: string;
  mainnet_pool: string;
  mainnet_mint: string;
  decimals: number;
  tier: number;
  predict: boolean;
  replay: boolean;
  test_mint: string;
  lb_pair: string;
  market: string;
};

export type BuyCoverArgs = {
  CBps: number;
  TenorSecs: number;
  V0: number;
  Curve: number[];
  EntryPrice: number;
  ExpiryTS: number;
  Premium: number;
  Subsidy: number;
};

// A read-only wallet stand-in for building instructions with Anchor.
function program(conn: Connection, dep: Deployment, user: PublicKey) {
  const wallet = { publicKey: user, signTransaction: async (t: unknown) => t, signAllTransactions: async (t: unknown) => t };
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const provider = new anchor.AnchorProvider(conn, wallet as any, { commitment: "confirmed" });
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  return new anchor.Program({ ...(idl as any), address: dep.program_id }, provider) as any;
}

const pk = (s: string) => new PublicKey(s);

export function usdcAta(dep: Deployment, owner: PublicKey) {
  return getAssociatedTokenAddressSync(pk(dep.usdc_mint), owner);
}

/** faucet: free tUSDC on devnet (SPEC 3). */
export async function faucetIx(conn: Connection, dep: Deployment, user: PublicKey, amount: bigint) {
  const p = program(conn, dep, user);
  return p.methods
    .faucet(new BN(amount.toString()))
    .accountsStrict({
      user, vaultState: pk(dep.vault_state), usdcMint: pk(dep.usdc_mint), userUsdc: usdcAta(dep, user),
      tokenProgram: TOKEN_PROGRAM_ID, associatedTokenProgram: ASSOCIATED_TOKEN_PROGRAM_ID, systemProgram: SystemProgram.programId,
    })
    .instruction();
}

export async function depositIx(conn: Connection, dep: Deployment, user: PublicKey, amount: bigint) {
  const p = program(conn, dep, user);
  return p.methods
    .deposit(new BN(amount.toString()))
    .accountsStrict({
      user, vaultState: pk(dep.vault_state), usdcMint: pk(dep.usdc_mint), shareMint: pk(dep.share_mint), vault: pk(dep.vault),
      userUsdc: usdcAta(dep, user), userShares: getAssociatedTokenAddressSync(pk(dep.share_mint), user),
      tokenProgram: TOKEN_PROGRAM_ID, associatedTokenProgram: ASSOCIATED_TOKEN_PROGRAM_ID, systemProgram: SystemProgram.programId,
    })
    .instruction();
}

export async function withdrawIx(conn: Connection, dep: Deployment, user: PublicKey, shares: bigint) {
  const p = program(conn, dep, user);
  return p.methods
    .withdraw(new BN(shares.toString()))
    .accountsStrict({
      user, vaultState: pk(dep.vault_state), usdcMint: pk(dep.usdc_mint), shareMint: pk(dep.share_mint), vault: pk(dep.vault),
      userUsdc: usdcAta(dep, user), userShares: getAssociatedTokenAddressSync(pk(dep.share_mint), user), tokenProgram: TOKEN_PROGRAM_ID,
    })
    .instruction();
}

export function betPda(dep: Deployment, round: PublicKey, owner: PublicKey, range: number) {
  return PublicKey.findProgramAddressSync([Buffer.from("bet"), round.toBuffer(), owner.toBuffer(), Buffer.from([range])], pk(dep.program_id))[0];
}

export async function placeBetIx(conn: Connection, dep: Deployment, user: PublicKey, round: PublicKey, range: number, amount: bigint) {
  const p = program(conn, dep, user);
  return p.methods
    .placeBet(range, new BN(amount.toString()))
    .accountsStrict({
      user, vaultState: pk(dep.vault_state), round, bet: betPda(dep, round, user, range), escrow: pk(dep.escrow),
      userUsdc: usdcAta(dep, user), tokenProgram: TOKEN_PROGRAM_ID, systemProgram: SystemProgram.programId,
    })
    .instruction();
}

export async function claimIx(conn: Connection, dep: Deployment, owner: PublicKey, round: PublicKey, bet: PublicKey) {
  const p = program(conn, dep, owner);
  return p.methods
    .claim()
    .accountsStrict({
      owner, vaultState: pk(dep.vault_state), round, bet, escrow: pk(dep.escrow), vault: pk(dep.vault),
      ownerUsdc: usdcAta(dep, owner), tokenProgram: TOKEN_PROGRAM_ID,
    })
    .instruction();
}

/**
 * Add LP step 1 (SPEC 6.7): swap the quoted half of the deposit into the
 * token on the devnet pool, min-out 1% below the SDK quote. The user signs
 * alone. One transaction cannot hold the swap, the position and the cover,
 * so Add LP is two transactions (decisions.md).
 */
export async function buildSwap(conn: Connection, dep: Deployment, user: PublicKey, m: DeployedMarket, swapUSDC: bigint) {
  const pool = await DLMM.create(conn, pk(m.lb_pair), { cluster: "devnet" });
  const usdcMint = pk(dep.usdc_mint);
  const tokenMint = pk(m.test_mint);
  // Pools are created as (test mint, tUSDC): tUSDC is token Y, so tUSDC -> token is Y -> X.
  if (!pool.tokenX.publicKey.equals(tokenMint) || !pool.tokenY.publicKey.equals(usdcMint)) throw new Error("pool is not (token, tUSDC)");
  const swapForY = false;
  const binArrays = await pool.getBinArrayForSwap(swapForY, 5);
  const q = pool.swapQuote(new BN(swapUSDC.toString()), swapForY, new BN(100), binArrays);
  const tx: Transaction = await pool.swap({
    inToken: usdcMint, outToken: tokenMint, inAmount: new BN(swapUSDC.toString()), minOutAmount: q.minOutAmount,
    lbPair: pool.pubkey, user, binArraysPubkey: q.binArraysPubkey,
  });
  tx.feePayer = user;
  return { tx, minOut: BigInt(q.minOutAmount.toString()), expectedOut: BigInt(q.outAmount.toString()) };
}

export async function tokenBalance(conn: Connection, mint: PublicKey, owner: PublicKey): Promise<bigint> {
  const r = await conn.getTokenAccountBalance(getAssociatedTokenAddressSync(mint, owner)).catch(() => null);
  return r ? BigInt(r.value.amount) : 0n;
}

/**
 * Add LP step 2: the 0.15% Safliq swap fee to the treasury, a new Spot
 * position of `bins` bins around the devnet active bin, and with cover the
 * buy_cover instruction with the quoted arguments. A v0 transaction over the
 * deployment's lookup table (a legacy one is 1,354 bytes, over the limit).
 * The user and the position key sign here; the quoter signs in /api/submit.
 */
export async function buildLP(
  conn: Connection,
  dep: Deployment & { lookup_table?: string },
  user: PublicKey,
  m: DeployedMarket,
  tokenAmount: bigint,
  usdcAmount: bigint,
  feeUSDC: bigint,
  bins: number,
  cover?: BuyCoverArgs,
) {
  const pool = await DLMM.create(conn, pk(m.lb_pair), { cluster: "devnet" });
  const position = Keypair.generate();
  const active = pool.lbPair.activeId;
  const half = Math.floor(bins / 2);
  const lp: Transaction = await pool.initializePositionAndAddLiquidityByStrategy({
    positionPubKey: position.publicKey,
    totalXAmount: new BN(tokenAmount.toString()),
    totalYAmount: new BN(usdcAmount.toString()),
    strategy: { minBinId: active - half, maxBinId: active - half + bins - 1, strategyType: StrategyType.Spot },
    user,
    slippage: 1,
  });
  const ixs: TransactionInstruction[] = [ComputeBudgetProgram.setComputeUnitLimit({ units: 1_000_000 })];
  ixs.push(createTransferInstruction(usdcAta(dep, user), pk(dep.treasury), user, feeUSDC));
  ixs.push(...lp.instructions.filter((ix) => !ix.programId.equals(ComputeBudgetProgram.programId)));
  if (cover) {
    const p = program(conn, dep, user);
    const vs = await p.account.vaultState.fetch(pk(dep.vault_state));
    const id = new BN(vs.coverCount.toString());
    const coverPda = PublicKey.findProgramAddressSync([Buffer.from("cover"), id.toArrayLike(Buffer, "le", 8)], pk(dep.program_id))[0];
    ixs.push(
      await p.methods
        .buyCover(cover.CBps, cover.TenorSecs, new BN(cover.V0.toString()), cover.Curve, new BN(cover.EntryPrice.toString()), new BN(cover.ExpiryTS.toString()), new BN(cover.Premium.toString()), new BN(cover.Subsidy.toString()))
        .accountsStrict({
          user, quoter: pk(dep.quoter), vaultState: pk(dep.vault_state), market: pk(m.market), position: position.publicKey,
          vault: pk(dep.vault), treasury: pk(dep.treasury), userUsdc: usdcAta(dep, user), cover: coverPda,
          tokenProgram: TOKEN_PROGRAM_ID, systemProgram: SystemProgram.programId,
        })
        .instruction(),
    );
  }
  const alts: AddressLookupTableAccount[] = [];
  for (const t of [dep.lookup_table, m.lookup_table]) {
    if (!t) continue;
    const a = await conn.getAddressLookupTable(pk(t));
    if (a.value) alts.push(a.value);
  }
  const { blockhash } = await conn.getLatestBlockhash("confirmed");
  const msg = new TransactionMessage({ payerKey: user, recentBlockhash: blockhash, instructions: ixs }).compileToV0Message(alts);
  const tx = new VersionedTransaction(msg);
  tx.sign([position]);
  return { tx, position };
}

export { createAssociatedTokenAccountIdempotentInstruction };

/**
 * Withdraw step 1: remove all liquidity from the position, claim its fees and
 * close it. A cover on this position is then voided at settlement (SPEC 4.6).
 */
export async function buildClose(conn: Connection, user: PublicKey, m: DeployedMarket, position: PublicKey) {
  const pool = await DLMM.create(conn, pk(m.lb_pair), { cluster: "devnet" });
  const pos = await pool.getPosition(position);
  const d = pos.positionData;
  const txs: Transaction[] = await pool.removeLiquidity({
    user, position, fromBinId: d.lowerBinId, toBinId: d.upperBinId, bps: new BN(10_000), shouldClaimAndClose: true,
  });
  for (const t of txs) t.feePayer = user;
  return txs;
}

/** The Safliq swap fee, 0.15%, rounded up (the backend checks the same rule). */
export function swapFee(amountUSDC: bigint) {
  return (amountUSDC * 15n + 9_999n) / 10_000n;
}

/**
 * Withdraw step 2: swap the token back to tUSDC through the devnet pool
 * (1% min-out) and pay the 0.15% Safliq exit fee on the expected tUSDC out.
 * Built by the Safliq UI only: the program cannot force it elsewhere (README, Limits).
 */
export async function buildSwapBack(conn: Connection, dep: Deployment, user: PublicKey, m: DeployedMarket, tokenAmount: bigint) {
  const pool = await DLMM.create(conn, pk(m.lb_pair), { cluster: "devnet" });
  const usdcMint = pk(dep.usdc_mint);
  const tokenMint = pk(m.test_mint);
  if (!pool.tokenX.publicKey.equals(tokenMint) || !pool.tokenY.publicKey.equals(usdcMint)) throw new Error("pool is not (token, tUSDC)");
  const swapForY = true; // token X -> tUSDC Y
  const binArrays = await pool.getBinArrayForSwap(swapForY, 5);
  const q = pool.swapQuote(new BN(tokenAmount.toString()), swapForY, new BN(100), binArrays);
  const tx: Transaction = await pool.swap({
    inToken: tokenMint, outToken: usdcMint, inAmount: new BN(tokenAmount.toString()), minOutAmount: q.minOutAmount,
    lbPair: pool.pubkey, user, binArraysPubkey: q.binArraysPubkey,
  });
  const expected = BigInt(q.outAmount.toString());
  const fee = swapFee(expected);
  tx.add(createTransferInstruction(usdcAta(dep, user), pk(dep.treasury), user, fee));
  tx.feePayer = user;
  return { tx, expectedOut: expected, fee };
}
