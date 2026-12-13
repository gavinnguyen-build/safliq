# Decisions log

Autonomous decisions taken under the CLAUDE.md autonomy rule (user decision 2026-12-13). Each entry: date, choice, reason.

| Date (UTC) | Choice | Reason |
| --- | --- | --- |
| 2026-12-13 | Dead-pool rule replaced by token-level settlement (user decision, option 2): `P_settle` = 15-min TWAP of the token's CoinGecko token OHLCV; full payout only when the token has no candle in the 60 min before expiry; TVL-collapse trigger deleted. One more validation run with the same split. | User instruction. The v2 run showed ~91% of Emerging loss came from emptied SOL/USDC and cbBTC/SOL pools whose tokens did not crash. |
| 2026-12-13 | Token price source: the OHLCV of the token's **reference pools** (pools paired with wSOL/USDC/USDT, other than the token itself, highest reported reserve first, at most 2) plus the cover's own pool, not CoinGecko's `/tokens/{mint}/ohlcv/minute`. Dead = no trade in any of these for the 60 minutes before expiry. Ratio = TWAP15 on the first live source. | Checked live: the token OHLCV endpoint for SOL aggregates a fake "MONERO / SOL" pool reporting $1.7B reserve and returns no candle before Dec 9, so it cannot price history and its pool choice can be gamed. The reference-pool rule is the same idea (the token's top pool's OHLCV) with a choice a fake token cannot win. Conservative: an attacker would need real SOL/USDC/USDT depth to move the reference. |
| 2026-12-13 | Outcome known at expiry (`KnownAt` = start + tenor, no 24h lookahead) for the split and the experience factor. | Direct consequence of the 60-minute lookback rule; the 24h lookahead belonged to the deleted label. |
| 2026-12-13 | Core sample: tokens = SOL + CoinGecko "liquid-staking-tokens" category + top 200 by market cap, mapped to Solana mints via `/coins/list?include_platform=true`; up to 2 Meteora pools per token against a major with reserve ≥ $250k (by `RefPools`), DLMM owner-checked; history from 90 days before the run (same dates as the cohort). | "Main pools" made concrete; the 90-day start bounds the CoinGecko cost (~130 calls per pool). |
| 2026-12-13 | New devnet keys in `.keys/` (gitignored): deployer/admin `HbPyAfnN3WzFLMHa4hVqspFa2U4UyR4bCHZJEtpfFtEE`, oracle `FfPCrXRP…`, quoter `EG1UhQw2…`, bot `EZJRGYs1…`. Parachute's keys are not used. | No deployer key existed; Parachute keys are off limits. |
| 2026-12-13 | Devnet RPC faucet answers 410 "The RPC faucet is closed on this cluster". Staging scripts are tested on a local `solana-test-validator` with the DLMM program cloned from devnet; devnet deploy runs as soon as the deployer holds ~8 SOL (requested from the user, faucet.solana.com needs a login). Commands in `docs/DEPLOY.md`. | Never block on a credential; the local run proves the scripts against the real DLMM program. |

## 2026-12-13 — Add LP is two transactions
- Choice: tx 1 = DLMM swap of the quoted half (user signs, min-out 1% below the SDK quote); tx 2 (v0 over the deployment's lookup table) = 0.15% fee to the treasury + new Spot position + add liquidity + buy_cover, co-signed by the quoter in `/api/submit`.
- Reason: one legacy transaction with all of it is 1,354 bytes (> 1,232). With the swap split out and the ALT, tx 2 is 1,038 bytes (checked on a local validator, `scripts/e2e.ts`). The backend checks min-out only when a swap is in the submitted transaction; the swap tx is user-only, so its slippage protection is the client's 1% min-out. The fee transfer is checked against the quoted swap amount.

## 2026-12-13 — Quotes fetch token info fresh
- Choice: `/api/plan` and `/api/submit` fetch token info (holders, honeypot) past the 10-minute cache (`market.WithFresh`).
- Reason: the 60 s freshness rule (SPEC 6.7) was refusing quotes on cached holder data; fetching fresh keeps the rule rather than relaxing it.

## 2026-12-13 — Staging script reads one CoinGecko price directly
- Choice: `scripts/stage.ts` calls CoinGecko `/onchain/simple/networks/solana/token_price` once per run, with the key read from `backend/.env` (never printed or written), to set each devnet pool's creation price. The price, endpoint and time are recorded in `deployments/<cluster>.json`.
- Reason: CLAUDE.md says one Go client for CoinGecko; this is a one-off staging read, not a pricing path. The devnet pool price is never used for pricing, settlement or IL (invariant 4).

## 2026-12-13 — Devnet markets
- Choice: tSOL, tJUP, tcbBTC (Core, Predict on; cover 24h capped at $100 per market on-chain too) and tTWO (TWO/SOL, Emerging, cover 6h). Established gets no cover.
- Reason: Predict on SOL + 2 tokens (cut order floor); one Emerging pool so the validated 6h cover can be shown; Core caps follow SPEC 6.8 run 2.
