// A wallet adapter backed by a local keypair, for recording demos on devnet.
// It is only created when NEXT_PUBLIC_DEMO_WALLET is set (see app/providers.tsx).
// NEXT_PUBLIC_ values ship to the browser: use a throwaway devnet key, never a real one.
import {
  BaseSignerWalletAdapter,
  WalletNotConnectedError,
  WalletReadyState,
  type TransactionOrVersionedTransaction,
  type WalletName,
} from "@solana/wallet-adapter-base";
import { Keypair, Transaction, VersionedTransaction, type PublicKey } from "@solana/web3.js";

export const DemoWalletName = "Demo wallet (devnet)" as WalletName<"Demo wallet (devnet)">;

const ICON =
  "data:image/svg+xml;base64," +
  btoa('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 104 104"><rect width="104" height="104" rx="22" fill="#bd3429"/><path fill="#fff" fill-rule="evenodd" transform="translate(14 14) scale(.73)" d="M8 45C8 24 25 8 48 8h16c18 0 32 13 32 30S82 68 64 68H43L28 96H12l18-35L8 45Zm19-5 14 10 14-26h-7c-10 0-17 6-21 16Zm27 12h10c9 0 16-6 16-14 0-7-4-12-10-14L54 52Z"/></svg>');

export class DemoWalletAdapter extends BaseSignerWalletAdapter {
  name = DemoWalletName;
  url = "https://solana.com/developers";
  icon = ICON;
  readonly supportedTransactionVersions = new Set(["legacy", 0] as const);
  private keypair: Keypair | null = null;

  constructor(private readonly secret: Uint8Array) {
    super();
  }

  get connecting() {
    return false;
  }
  get publicKey(): PublicKey | null {
    return this.keypair?.publicKey ?? null;
  }
  get readyState() {
    return WalletReadyState.Loadable;
  }

  async connect() {
    this.keypair = Keypair.fromSecretKey(this.secret);
    this.emit("connect", this.keypair.publicKey);
  }

  async disconnect() {
    this.keypair = null;
    this.emit("disconnect");
  }

  async signTransaction<T extends TransactionOrVersionedTransaction<this["supportedTransactionVersions"]>>(tx: T): Promise<T> {
    if (!this.keypair) throw new WalletNotConnectedError();
    if (tx instanceof VersionedTransaction) tx.sign([this.keypair]);
    else (tx as Transaction).partialSign(this.keypair);
    return tx;
  }
}

/** The demo wallet from NEXT_PUBLIC_DEMO_WALLET (a JSON secret-key array), or null. */
export function demoWalletFromEnv(): DemoWalletAdapter | null {
  const raw = process.env.NEXT_PUBLIC_DEMO_WALLET;
  if (!raw) return null;
  try {
    return new DemoWalletAdapter(Uint8Array.from(JSON.parse(raw)));
  } catch {
    return null;
  }
}
