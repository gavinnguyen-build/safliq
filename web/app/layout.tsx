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
      <head>
        {/* Satoshi from Fontshare's CDN: the font license does not allow shipping the files in the repo. */}
        <link rel="preconnect" href="https://api.fontshare.com" />
        <link rel="stylesheet" href="https://api.fontshare.com/v2/css?f[]=satoshi@300,400,500,700,900&display=swap" />
      </head>
      <body>{children}</body>
    </html>
  );
}
