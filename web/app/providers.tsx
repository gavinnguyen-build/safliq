"use client";

import { useMemo, type ReactNode } from "react";
import { ConnectionProvider, WalletProvider } from "@solana/wallet-adapter-react";
import { WalletModalProvider } from "@solana/wallet-adapter-react-ui";
import "@solana/wallet-adapter-react-ui/styles.css";
import { demoWalletFromEnv } from "@/components/demoWallet";

import { RPC_URLS, rotatingFetch } from "@/lib/rpc";
const RPC_URL = RPC_URLS[0];

export function Providers({ children }: { children: ReactNode }) {
  // Phantom, Solflare, Backpack and other Wallet Standard wallets are detected
  // automatically. The only listed adapter is the opt-in demo wallet.
  const wallets = useMemo(() => {
    const demo = demoWalletFromEnv();
    // Recording a demo: preselect the demo wallet so autoConnect picks it.
    if (demo && typeof window !== "undefined" && !window.localStorage.getItem("walletName")) {
      window.localStorage.setItem("walletName", JSON.stringify(demo.name));
    }
    return demo ? [demo] : [];
  }, []);
  return (
    <ConnectionProvider endpoint={RPC_URL} config={{ commitment: "confirmed", fetch: rotatingFetch }}>
      <WalletProvider wallets={wallets} autoConnect>
        <WalletModalProvider>{children}</WalletModalProvider>
      </WalletProvider>
    </ConnectionProvider>
  );
}
