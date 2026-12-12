import {
  Connection,
  PublicKey,
  SystemProgram,
  TransactionInstruction,
} from "@solana/web3.js";
import {
  ASSOCIATED_TOKEN_PROGRAM_ID,
  TOKEN_PROGRAM_ID,
  getAssociatedTokenAddressSync,
} from "@solana/spl-token";
import { Buffer } from "buffer";
import idl from "./idl.json";

export const PROGRAM_ID = new PublicKey(process.env.NEXT_PUBLIC_PROGRAM_ID ?? idl.address);
export const USDC = 1_000_000;
export const DIRECTION_BELOW = 0;
export const DIRECTION_ABOVE = 1;
export const MAX_PRICE_AGE_SECS = 120;

const pda = (...seeds: (Buffer | Uint8Array)[]) => PublicKey.findProgramAddressSync(seeds, PROGRAM_ID)[0];

export const ADDR = {
  config: pda(Buffer.from("config")),
  usdcMint: pda(Buffer.from("usdc_mint")),
  shareMint: pda(Buffer.from("share_mint")),
  vault: pda(Buffer.from("vault")),
};

export const ata = (owner: PublicKey, mint: PublicKey) => getAssociatedTokenAddressSync(mint, owner);

export function coverAddress(id: bigint): PublicKey {
  return pda(Buffer.from("cover"), u64(id));
}

export function traderStatsAddress(owner: PublicKey): PublicKey {
  return pda(Buffer.from("trader"), owner.toBuffer());
}

// Platform fee tiers by lifetime cover volume, mirroring fee_bps_for_volume in the program.
export const FEE_TIER_1 = 10_000;
export const FEE_TIER_2 = 100_000;
export function feeBpsForVolume(maxFeeBps: number, volumeUsd: number): number {
  if (volumeUsd >= FEE_TIER_2) return Math.floor(maxFeeBps / 2);
  if (volumeUsd >= FEE_TIER_1) return Math.floor((maxFeeBps * 3) / 4);
  return maxFeeBps;
}

/** Lifetime cover volume of a wallet in USDC (0 if it never bought cover). */
export async function traderVolume(conn: Connection, owner: PublicKey): Promise<number> {
  const acc = await conn.getAccountInfo(traderStatsAddress(owner), "confirmed");
  if (!acc) return 0;
  return Number(Buffer.from(acc.data).readBigUInt64LE(8 + 32)) / USDC;
}

function disc(name: string): Buffer {
  const ix = idl.instructions.find((i) => i.name === name);
  if (!ix) throw new Error(`unknown instruction ${name}`);
  return Buffer.from(ix.discriminator);
}

function u64(v: bigint | number): Buffer {
  const b = Buffer.alloc(8);
  b.writeBigUInt64LE(BigInt(v));
  return b;
}
function i64(v: bigint | number): Buffer {
  const b = Buffer.alloc(8);
  b.writeBigInt64LE(BigInt(v));
  return b;
}

type Meta = { pubkey: PublicKey; isSigner: boolean; isWritable: boolean };
const m = (pubkey: PublicKey, isWritable = false, isSigner = false): Meta => ({ pubkey, isSigner, isWritable });

export function faucetIx(user: PublicKey, amount: bigint) {
  return new TransactionInstruction({
    programId: PROGRAM_ID,
    keys: [
      m(user, true, true),
      m(ADDR.config),
      m(ADDR.usdcMint, true),
      m(ata(user, ADDR.usdcMint), true),
      m(TOKEN_PROGRAM_ID),
      m(ASSOCIATED_TOKEN_PROGRAM_ID),
      m(SystemProgram.programId),
    ],
    data: Buffer.concat([disc("faucet"), u64(amount)]),
  });
}

export function depositIx(user: PublicKey, amount: bigint) {
  return new TransactionInstruction({
    programId: PROGRAM_ID,
    keys: [
      m(user, true, true),
      m(ADDR.config),
      m(ADDR.usdcMint),
      m(ADDR.shareMint, true),
      m(ADDR.vault, true),
      m(ata(user, ADDR.usdcMint), true),
      m(ata(user, ADDR.shareMint), true),
      m(TOKEN_PROGRAM_ID),
      m(ASSOCIATED_TOKEN_PROGRAM_ID),
      m(SystemProgram.programId),
    ],
    data: Buffer.concat([disc("deposit"), u64(amount)]),
  });
}

export function withdrawIx(user: PublicKey, shares: bigint) {
  return new TransactionInstruction({
    programId: PROGRAM_ID,
    keys: [
      m(user, false, true),
      m(ADDR.config),
      m(ADDR.usdcMint),
      m(ADDR.shareMint, true),
      m(ADDR.vault, true),
      m(ata(user, ADDR.usdcMint), true),
      m(ata(user, ADDR.shareMint), true),
      m(TOKEN_PROGRAM_ID),
    ],
    data: Buffer.concat([disc("withdraw"), u64(shares)]),
  });
}

export function buyCoverIx(
  user: PublicKey,
  coverId: bigint,
  args: { strike: bigint; direction: number; coverage: bigint; durationSecs: number; maxPremium: bigint },
) {
  return new TransactionInstruction({
    programId: PROGRAM_ID,
    keys: [
      m(user, true, true),
      m(ADDR.config, true),
      m(ADDR.usdcMint),
      m(ADDR.vault, true),
      m(ata(user, ADDR.usdcMint), true),
      m(coverAddress(coverId), true),
      m(traderStatsAddress(user), true),
      m(TOKEN_PROGRAM_ID),
      m(SystemProgram.programId),
    ],
    data: Buffer.concat([
      disc("buy_cover"),
      u64(args.strike),
      Buffer.from([args.direction]),
      u64(args.coverage),
      i64(args.durationSecs),
      u64(args.maxPremium),
    ]),
  });
}

// ------------------------------------------------------------------ state

export type Config = {
  feeBps: number;
  sigmaBps: number;
  maxUtilBps: number;
  price: bigint;
  priceUpdatedAt: number;
  totalLocked: bigint;
  platformFees: bigint;
  coverCount: bigint;
};

export function decodeConfig(data: Buffer): Config {
  let o = 8 + 32 * 5;
  const u16 = () => { const v = data.readUInt16LE(o); o += 2; return v; };
  const r64 = () => { const v = data.readBigUInt64LE(o); o += 8; return v; };
  const s64 = () => { const v = data.readBigInt64LE(o); o += 8; return v; };
  return {
    feeBps: u16(),
    sigmaBps: u16(),
    maxUtilBps: u16(),
    price: r64(),
    priceUpdatedAt: Number(s64()),
    totalLocked: r64(),
    platformFees: r64(),
    coverCount: r64(),
  };
}

export type VaultState = {
  config: Config;
  vaultBalance: bigint;
  nav: bigint;
  shareSupply: bigint;
};

export async function loadVault(conn: Connection): Promise<VaultState | null> {
  const [cfgAcc, vaultBal, supply] = await Promise.all([
    conn.getAccountInfo(ADDR.config, "confirmed"),
    conn.getTokenAccountBalance(ADDR.vault, "confirmed").catch(() => null),
    conn.getTokenSupply(ADDR.shareMint, "confirmed").catch(() => null),
  ]);
  if (!cfgAcc || !vaultBal) return null;
  const config = decodeConfig(Buffer.from(cfgAcc.data));
  const vaultBalance = BigInt(vaultBal.value.amount);
  const nav = vaultBalance > config.platformFees ? vaultBalance - config.platformFees : 0n;
  return { config, vaultBalance, nav, shareSupply: BigInt(supply?.value.amount ?? "0") };
}

export async function tokenBalance(conn: Connection, account: PublicKey): Promise<bigint> {
  try {
    const b = await conn.getTokenAccountBalance(account, "confirmed");
    return BigInt(b.value.amount);
  } catch {
    return 0n;
  }
}

/** Pulls the Anchor error message out of a failed transaction, if any. */
export function explainError(e: unknown): string {
  const err = e as { message?: string; logs?: string[]; transactionLogs?: string[] };
  const logs = err.logs ?? err.transactionLogs ?? [];
  const hit = [...logs, err.message ?? ""].map((l) => /Error Message: (.*?)\.?$/.exec(l)).find(Boolean);
  if (hit) return hit[1];
  if (err.message?.includes("User rejected")) return "Transaction rejected in wallet";
  return err.message ?? String(e);
}
