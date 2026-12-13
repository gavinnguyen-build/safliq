import type { Metadata, Viewport } from "next";
import "./safliq.css";

export const metadata: Metadata = {
  title: "Safliq · Protected liquidity on Meteora DLMM",
  description: "One-click LP into Meteora DLMM long-tail pools with capped loss, priced from CoinGecko onchain data.",
};

export const viewport: Viewport = { themeColor: "#0B0712" };

export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
