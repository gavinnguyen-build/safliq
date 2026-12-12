"use client";

import { useMemo, type ReactNode } from "react";
import { ConnectionProvider, WalletProvider } from "@solana/wallet-adapter-react";
import { WalletModalProvider } from "@solana/wallet-adapter-react-ui";
import "@solana/wallet-adapter-react-ui/styles.css";
import { demoWalletFromEnv } from "@/components/demoWallet";

const RPC_URL = process.env.NEXT_PUBLIC_RPC_URL ?? "https://api.devnet.solana.com";

export function Providers({ children }: { children: ReactNode }) {
  // Phantom, Solflare, Backpack and other Wallet Standard wallets are detected
  // automatically. The only listed adapter is the opt-in demo wallet.
  const wallets = useMemo(() => {
    const demo = demoWalletFromEnv();
    return demo ? [demo] : [];
  }, []);
  return (
    <ConnectionProvider endpoint={RPC_URL} config={{ commitment: "confirmed" }}>
      <WalletProvider wallets={wallets} autoConnect>
        <WalletModalProvider>{children}</WalletModalProvider>
      </WalletProvider>
    </ConnectionProvider>
  );
}
