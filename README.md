# Parachute: liquidation cover for perp traders on Solana

Getting liquidated hurts most when you were right: one wick tags your liquidation price, the position is closed, and the price bounces back. Parachute lets a perp trader buy **cover that pays out in full if price touches their liquidation level before expiry**, for a premium of a few percent of their margin.

> Example: long SOL 10x, $1,000 margin, liquidation 9% below. 24h of $1,000 cover costs about $49. If price touches the level, the trader receives $1,000 and can re-enter. If not, they lose only the premium.

Built for the Solana *Perps and Prediction Markets* hackathon.

## How it works

```
 trader ──buy_cover(strike, size, duration)──▶  Parachute program  ◀──deposit/withdraw── LPs
                                                  │  vault (USDC)
 Pyth SOL/USD account ──▶ Go keeper ──update_price┤  every cover is fully collateralised
                              └──settle_cover─────┘  (coverage locked at purchase)
```

* **One market per position.** A cover is a binary "touch" contract: pays `coverage` if SOL ≤ strike (long) or ≥ strike (short) before expiry. It is the YES side of a prediction market on "will my position be liquidated?".
* **LP vault takes the NO side.** LPs deposit USDC and receive vault shares. The vault sells every cover, earns 90–95% of premiums, and pays claims.
* **Always solvent.** Buying a cover locks the full payout in the vault. Locked funds cannot be withdrawn, and the vault refuses to lock more than 30% of NAV.
* **Priced on-chain.** Premium = probability of touching the strike (reflection principle on a log-normal walk, daily vol σ) × 1.25 + 0.4% + utilisation × 2%. It rises as the strike gets closer, the duration longer, or the vault busier. The program computes it; the trader only sets a max premium.
* **Volume-based platform fee.** The platform keeps 10% of each premium from wallets with under $10k lifetime cover, 7.5% from $10k–$100k, and 5% above $100k (tracked per wallet on-chain). The trader pays the same price; heavy traders leave more of the premium to LPs.
* **Trustless payouts from Pyth.** `settle_cover_pyth` reads Pyth's own SOL/USD `PriceUpdateV2` account and checks it on-chain: owner is the Pyth receiver program, feed id is SOL/USD, fully verified, published inside the cover window and under 120s old, confidence under 2%. Anyone can call it; the Go keeper does so within one tick (~4s). Payouts do not depend on the keeper's key or on any RPC being honest.
* **Price feed for quotes.** The keeper reads the same Pyth account (via Helius, falling back to public devnet), refuses prices older than 60s or with confidence wider than 2%, and pushes the rest on-chain for premium pricing. If Pyth goes stale, nothing is pushed and the program stops selling cover after 120s.

## Repository

| Path | What |
|---|---|
| `programs/parachute` | Anchor 1.2 program (Rust): vault, LP shares, cover purchase, pricing, settlement, expiry |
| `programs/parachute/tests` | LiteSVM tests of the full flow and the guards |
| `backend` | Go service: reads Pyth's on-chain SOL/USD account, pushes it on-chain, settles and expires covers, serves a small read API |
| `web` | Next.js 16 app: protect a position, see your covers, deposit as LP |
| `web/scripts/e2e.ts` | End-to-end check: buy cover, demo crash, verify payout |
| `web/scripts/e2e-pyth.ts` | End-to-end check of the trustless path: real Pyth price touches a strike, keeper settles with `settle_cover_pyth` |

## Run it

Prerequisites: Solana CLI, Anchor 1.2, Go 1.22+, Node 20+.

```bash
anchor build
cargo test -p parachute                 # 11 tests: pricing, Pyth parsing, LiteSVM flows
cd backend && go test ./...             # Pyth checks + instruction layouts vs the IDL
```

Deploy to devnet (the deployer needs ~2 SOL; get it from https://faucet.solana.com):

```bash
solana program deploy target/deploy/parachute.so \
  --program-id target/deploy/parachute-keypair.json -k .keys/deployer.json -u devnet
cd backend && go build -o bin/ ./cmd/... && \
  ./bin/setup -program $(solana address -k ../target/deploy/parachute-keypair.json) -seed 50000
```

Run the backend and the web app:

```bash
cd backend && PROGRAM_ID=<program id> RPC_URL=<rpc> DEMO_TOKEN=<secret> ORACLE_KEYPAIR=../.keys/deployer.json ./bin/parachute
cd web && cp .env.example .env.local && npm install && npm run dev
```

Open http://localhost:3000, connect a devnet wallet, press **Get 1,000 test USDC**, then protect a position. The demo buttons under the chart shift the keeper's pushed price ±11% for 90 seconds so you can watch a payout without waiting for the market; that path settles with `settle_cover` against the shifted price. The shock endpoint needs `X-Demo-Token` when `DEMO_TOKEN` is set, the backend refuses to start on a public address with demo mode on and no token, and `DEMO_MODE=false` removes it (the web hides the buttons).

Backend environment: `RPC_URL`, `PYTH_RPC_URL` (defaults to `RPC_URL`, then public devnet), `DEMO_MODE`, `DEMO_TOKEN`, `HISTORY_FILE` (price chart kept across restarts, default `data/price-history.json`), `LISTEN`.

Admin: `./bin/admin status`, `./bin/admin set-params -fee-bps 1000 -sigma-bps 450 -max-util-bps 3000`, `./bin/admin claim-fees`.

## Limitations and next steps

* **Two settlement paths on devnet.** `settle_cover_pyth` is trustless; `settle_cover` (keeper-pushed price) stays so the demo shock works. On mainnet, `settle_cover` and the demo endpoint would be removed. Premium quotes still use the keeper-pushed price.
* **Touch detection is discrete.** Pyth's devnet account updates every ~5-15s and the keeper checks every 4s, so a wick shorter than that can be missed. Next: settle against signed Pyth updates covering a time range, or use the exchange's own liquidation event.
* **Position is entered by hand.** The trader types their liquidation price. Next: read positions from Phoenix / Jupiter / Drift and buy cover in the same transaction as opening the position.
* **LP risk.** Payouts are correlated: a crash triggers many long covers at once. The utilisation cap and utilisation-based premium limit this, but the vault can still lose money.
* Test USDC is minted by the program's faucet; nothing here uses real funds.
