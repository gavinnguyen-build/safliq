import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Self-contained server bundle for the VPS deploy (.next/standalone).
  output: "standalone",
  cacheComponents: true,
  partialPrefetching: true,
  // Hosted web (Vercel): /api/* is proxied server-side to the API, whose origin
  // comes from the API_ORIGIN env var at build time (never NEXT_PUBLIC_, never committed).
  async rewrites() {
    const o = process.env.API_ORIGIN;
    return o ? [{ source: "/api/:path*", destination: `${o.replace(/\/$/, "")}/api/:path*` }] : [];
  },
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
