import { Suspense } from "react";
import { Providers } from "./providers";
import { App } from "@/components/App";

export default function Page() {
  return (
    <Providers>
      <Suspense fallback={<div className="boot">Parachute…</div>}>
        <App />
      </Suspense>
    </Providers>
  );
}
