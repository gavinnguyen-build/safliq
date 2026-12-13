import type { Connection } from "@solana/web3.js";

/**
 * Devnet RPC endpoints, used in turn. NEXT_PUBLIC_RPC_URL may list several,
 * comma-separated; a call that is rate-limited (HTTP 429) or fails to reach
 * one endpoint is sent to the next. Devnet only (CLAUDE.md invariant 9).
 */
export const RPC_URLS = (process.env.NEXT_PUBLIC_RPC_URL ?? "https://api.devnet.solana.com")
  .split(",").map((s) => s.trim()).filter(Boolean);

let turn = 0;

export const rotatingFetch: typeof fetch = async (input, init) => {
  const start = turn++;
  let last: Response | undefined;
  let err: unknown;
  for (let i = 0; i < RPC_URLS.length; i++) {
    const url = RPC_URLS[(start + i) % RPC_URLS.length];
    try {
      const res = await fetch(url, init);
      if (res.status !== 429 && res.status < 500) return res;
      last = res;
    } catch (e) {
      err = e;
    }
  }
  if (last) return last;
  throw err;
};

/**
 * Waits for a signature by polling getSignatureStatuses over the rotating
 * RPC list. Public devnet websockets rate-limit (429), which leaves a
 * websocket confirmation hanging after the transaction has landed.
 */
export async function confirmByPolling(connection: Connection, sig: string, timeoutMs = 90_000) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    const st = (await connection.getSignatureStatuses([sig]).catch(() => null))?.value[0];
    if (st?.err) throw new Error(`Transaction failed: ${JSON.stringify(st.err)} (${sig})`);
    if (st && (st.confirmationStatus === "confirmed" || st.confirmationStatus === "finalized")) return;
    await new Promise((r) => setTimeout(r, 1500));
  }
  throw new Error(`Not confirmed after ${timeoutMs / 1000}s: ${sig}`);
}

