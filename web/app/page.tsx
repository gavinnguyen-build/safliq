"use client";

import { useEffect, useState } from "react";
import { Providers } from "./providers";
import { Shell } from "@/components/Shell";

export default function Page() {
  // Wallet state lives only in the browser: render after mount (no SSR mismatch).
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  if (!mounted) return null;
  return (
    <Providers>
      <Shell />
    </Providers>
  );
}
