"use client";

import { useSyncExternalStore } from "react";
import { Providers } from "./providers";
import { Shell } from "@/components/Shell";

const noop = () => () => {};

export default function Page() {
  // Wallet state lives only in the browser: render after mount (no SSR mismatch).
  const mounted = useSyncExternalStore(noop, () => true, () => false);
  if (!mounted) return null;
  return (
    <Providers>
      <Shell />
    </Providers>
  );
}
