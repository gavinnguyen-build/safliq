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

## 2026-12-13 — Demo replay market (SPEC 12)
- Window: cNFTs/SOL `H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj`, 2026-09-29 22:19 to 2026-09-30 00:45 UTC (`deployments/replay.json`), found in the validation sample. Playback starts at 23:19 (the hour before is history), when the 1h price change is +1.7%; the real drop starts at 23:23 and Cover paused triggers from then, exactly as live.
- The replay prices from the pool's own recorded candles (the pool is the replay source); the token-level reference pools are not replayed. Settlement uses the same 15-minute TWAP and 60-minute no-trade rules on the recording.
- The 10-minute term has no fitted model: it is priced with the 1h model (a longer tenor, higher expected loss: conservative), capped at $100 of coverage.
- Pool TVL and reserves at the replayed time are not in OHLCV, so the replay plan shows no fee or entry-cost estimate rather than today's numbers.
- Hard blocks still run on the live token (invariant 10).

## 2026-12-13 — Predict reference pool must be trading
- Choice: a round's P_ref and ranges come from the first reference pool that traded in the 15 minutes before open (not always the deepest); the round settles on that same pool first.
- Reason: checked live: JUP's deepest reference pool (JUP/SOL Meteora) had no trade for 50 minutes, so its "TWAP" was a stale close carried forward.

## 2026-12-13 — Recent empty minutes are not cached as "no trade"
- Choice: minutes newer than 10 minutes are recorded as covered only up to the newest bar CoinGecko returned; older empty minutes are cached as before.
- Reason: the 90 s candle lag assumed CoinGecko indexes every trade within 90 s; a missed bar would otherwise be cached as empty forever (a false "dead" signal). Cached ranges newer than 2h were dropped once so they refetch.

## 2026-12-13 — Renew cover = withdraw, then a fresh Plan

Choice: "Renew cover" on Positions closes the expired cover's position, swaps the token back to tUSDC (0.15% fee), then opens Plan for the same pool. The user adds again with a fresh quote, a new Spot range and a new V0 (two more signatures).

Reason: the 16-point curve is the static model of a Spot allocation centered on P0 at plan time. Renewing on the old position would need a curve for an off-center range at the new price, and the static model does not price that. A mispriced cover is worse than an extra click. This keeps SPEC 8.8 ("renewal is a new cover at a fresh quote and a new V0") with no new pricing path. It costs the entry fees again; the UI says so.

## 2026-12-13 — Devnet RPC: several endpoints in turn

Choice: `DEVNET_RPC_URL` (backend) and `NEXT_PUBLIC_RPC_URL` (web) take a comma-separated list. Each call starts at the next endpoint in turn and moves on after a rate limit (429, -32029), a 5xx, a transport error or an unreadable body. Request errors, such as a failed simulation, are returned as they are and never resent elsewhere. The web confirms transactions by polling `getSignatureStatuses` instead of a websocket.

Reason: the public devnet RPC returned 429 on the keeper's load and on websockets, which left confirmations hanging after the transaction had landed. Endpoints checked on 2026-12-13 (genesis hash, our program account, `getProgramAccounts`):
- `api.devnet.solana.com`;
- `api.devnet.sonic.game`: serves Solana devnet; same genesis hash and slot, and it sees our program;
- `solana-devnet.api.onfinality.io/public`: backend only; tight limit, and it fails browser CORS.

These are devnet transaction endpoints only. No market number comes from them (invariant 4); mainnet reads keep their own client.

## 2026-12-13 — Staging: lookup table recent slot

Choice: `stage.ts` creates the lookup table with a slot that produced a block, a few back from the finalized tip, and tries older ones if the node answers "not a recent slot".

Reason: on public devnet the RPC that answered `getSlot` was ahead of the node that simulated the transaction.

## 2026-12-13 — Devnet SOL budget for the keeper and BOT

Each Predict round's account rent is paid by the oracle, and each BOT bet's by the bot: about 1.7 SOL a day for 3 tokens (estimate, to be measured). Choice: fund both from the deployer and top them up from the faucet as needed through judging (Dec 22). The program is not changed to close accounts: no program change after the invariant tests passed.

## 2026-12-14 — UI follows `Safliq UI UX.html`; where the design's numbers do not exist, show real ones
- Calibration: the design's "Dead pools" tile becomes "Windows that paid" (we have no dead-pool count per tier/tenor), and its 0.6–0.9 target band becomes the real pass rule (overall ≤ 0.9, each age bucket ≤ 1.0). Reason: no invented targets or counts.
- Vault: "7d return" becomes "Return since launch" (sfLP price − 1); the vault is younger than 7 days. Daily in/out bars and exposure come from the devnet program accounts (`/api/vault` `daily`, `exposure`, `share_price`).
- Positions: the cover line on the chart is the entry price, because proportional cover pays from the first cent below P0.
- Predict has no screen in the design; it uses the same components (PageHead, Alert, history table).

## 2026-12-14 — UI v2 follows `Safliq UI UX (1).html`; SPEC items the design dropped are kept small
- Header controls per page exactly as the design: Explore has Get tUSDC + cluster + wallet, Predict has cluster + wallet, the other pages none. Buttons that need a wallet (Add, Place, Deposit, Positions) open the wallet modal instead.
- Plan: "Cover for" shows the tenor ladder with the tier's validated tenor selected; longer tenors are locked and shorter ones are not selectable, because SPEC 6.1 sets the tenor by tier (no user tenor choice added). The Holding period (SPEC 6.5: 1/7/30 days) stays as a small control under Net APR. The cover on/off toggle (SPEC Plan screen) is a small switch next to "Insurance". Premium rows follow the design: Expected loss covered, Safety margin (premium before subsidy − expected loss, incl. the 10% app fee), Paid by Predict (rake subsidy), You pay. The −20/−40/−60% scenario table is removed (the PnL chart carries it).
- "Within 3% of TWAP" is shown because /api/plan refuses to quote outside it (SPEC 6.7).
- Explore: no replay banner and no "Live on devnet" tab, as the design. The replay market is not in the mainnet scan, so it is the first card (flagged REPLAY with its pool and window); devnet-mirrored pools carry a "Live on devnet" chip.
- Positions: "Renew cover" opens at expiry only (renewing earlier would close the position and void the cover); "Fees earned" stays "Payout if it ended now" (devnet DLMM fees are not a mainnet number). No "Risk rising" alert (no per-position risk signal is computed).
- Vault: "Vault coverage" KPI is the SPEC 6.11 ratio; a 3-row health box (free, rake balance, subsidies, SPEC 4.8) sits under Deposit.
- Calibration: tier selector only; the cell is the tier's tenor in force (or its longest tested tenor if no cover). "Dead windows" is "Windows that paid" (no per-tier dead count exists). The bar band is the real pass rule, not a 0.6–0.9 target. The per tier and tenor table, the v1 story and the live coverage ratio (SPEC 9) stay below.
- Predict: rounds are labelled by their open time (no invented round numbers). The chart is the reference pool's last 60 one-minute closes from CoinGecko (`/api/rounds` `tokens`), multipliers use the exact parimutuel formula with the user's stake added.

## 2026-12-14 — Calibration: per tier/tenor table and v1 story removed (user decision)
User asked to remove the "Every tier and tenor tested" and "Why our first pricing failed" sections. The page keeps the tier selector, KPIs, decile chart and "Loss ratio by tier" (with v1 at 1.87). Full per tier/tenor results stay in `data/calibration_v3.json`, `docs/m2/validate-v2-token-2026-12-13.txt` and the README.

## 2026-12-14 — Predict on new tokens, as market cap (user decision)
- Choice: besides the core tokens (SOL, cbBTC, JUP; SPEC 6A thresholds unchanged), Predict opens rounds on up to 6 young tokens at once. A token qualifies when it passes the hard blocks (same rules as LP: honeypot, freeze authority, transfer fee, transfer hook, unreadable mint) and: market cap ≥ $500k (CoinGecko `market_cap_usd`, else `fdv_usd`, of its deepest SOL/USDC/USDT pool), 24h volume ≥ $250k summed over those pools, oldest such pool between 1 hour and 7 days old. The keeper picks tokens from the Explore scan every hour by volume; a user can check any symbol or mint and add a passing token while a slot is free. Every token is re-checked at each round open and dropped when it fails.
- Choice: new-token rounds are shown as market cap = price × the mainnet mint's supply at open (read-only RPC, recorded with the round). Settlement is unchanged: the 5-minute TWAP price of the reference pool from CoinGecko OHLCV, void with no candle for 1 hour. A token whose mint authority is still set is flagged in the check ("supply can grow").
- Thresholds and the 6-token cap: the defaults proposed to the user (they did not give numbers; "hard block for honeypot, anything too dangerous cannot be picked"). The cap bounds the oracle's SOL spend (~0.1 SOL/day per token).
- Reason: the user wants Predict to work on newly launched tokens and to predict their market cap. This relaxes SPEC 6A's anti-manipulation floor for new tokens only; a thin pool is easier to move, so the floor stays well above the cover floor and settlement stays a TWAP, never a tick.

## 2026-12-14 — Add LP on any unblocked pool: devnet mirror on demand (user decision)
- Choice: a pool with no devnet copy shows "Enable on devnet" on its Plan page. The API re-checks it (fresh view, hard blocks; invariant 10), appends it to `scripts/markets.dynamic.json` and runs `scripts/stage.ts` (idempotent): test mint, devnet DLMM pool at the mainnet price from CoinGecko, bin arrays, seed liquidity, `init_market` with the pool's tier and validated tenor (0 = no cover), lookup table. One job at a time, at most 12 on-demand pools, refused when the deployer holds under 0.5 SOL. The deployment file is reloaded without a restart.
- Cover on these pools is still decided per quote (eligibility, Cover paused) by `/api/plan` and `/api/submit`, as for the first four pools. No price-sync bot: the devnet pool keeps its creation price; pricing, settlement and IL use mainnet CoinGecko data only (invariant 4).
- Reason: the user wants LP on new pairs to earn fees, as LP Agent does, with only the hard blocks keeping dangerous tokens out. On devnet nobody trades the mirror, so fees shown are the expected fees from mainnet volume, labeled as such.

## 2026-12-14 — UI trims (user request)
- Predict lists only SOL, cbBTC and JUP; a new token is opened through "Check a new token" and shows as a chip while selected. The range footnote and the "Last rounds" box are removed; unclaimed winnings and refunds show as one "To claim" card with a Claim button. Explore "Load more" (21 per click). Vault header sfLP price pill removed.
- The REPLAY banner becomes a compact "REPLAY · cNFTs / SOL · 2026-09-29" tag on the replay Plan page, linking to the pool on GeckoTerminal with the pool and time range in its tooltip; replay rows in Positions keep their REPLAY tag. Reason: the user asked to remove the banner; CLAUDE.md invariant 7 requires the replay to stay labeled with its source pool and time range, so the label is kept in the smallest form.

## 2026-12-14 — Explore card trims (user request)
- The REPLAY demo card is no longer listed in Explore. The replay market still exists and keeps its REPLAY label with source pool and window on its plan page and in Positions (invariant 7); it is reached by direct link (#/plan/H3ET…).
- Pool cards no longer show the tier in the subtitle (tier stays on the plan page and in Calibration). The 24h change sits on its own row above the sparkline instead of overlapping it.

## 2026-12-15 — docs/g0, docs/m2, docs/screenshots removed (user request)
- Choice: removed the G0/v1 gate logs, the M2 validation outputs and the README screenshots; references in README, SPEC, `pricing/params.go` and `cmd/validate` now point to `GET /api/calibration` and `data/calibration_v3.json`.
- Effect: the validated result (`backend/data/calibration_v3.json`) is no longer committed. It stays on the build machine (gitignored data dir, copied into the Docker image) and in git history (commit before this one). A host built from a fresh clone needs `backend/data/` copied over; the validation is not rerun (SPEC 6.8, one shot).
- SPEC 16 lists screenshots in the README; dropped at the user's request.

## 2026-12-15 — Devnet mirrors for every unblocked pool (user request, user funded 20 SOL)
- Choice: stage a devnet mirror for every Explore pool that is not blocked (170 at the time), and set one up automatically when Plan opens a pool that still has none (no button). Cap raised from 12 to 250 on-demand mirrors; the 0.5 SOL deployer floor stays.
- How: `POST /api/lp/enable-batch` (operator only: needs `X-Admin-Token` = `ADMIN_TOKEN`, 404 when unset) stages 6 markets per `stage.ts` run; `stage.ts` takes `ONLY=` so a run touches just its markets. A lookup table holds at most 256 addresses (about 41 markets), so a market that no longer fits the shared table gets its own (`lookup_table` on the market); `buildLP` uses both.
- Keeper: `update_price` is display-only (SPEC 8.4) and unread for mirrors, so it is posted only for the staged (non-dynamic) markets; posting it every 20 s for 200 mirrors would spend oracle SOL for nothing. `TokenPrices` chunks at 30 addresses; Positions asks prices only for the owner's active covers.
- Measured: 3-pool test batch in 2 min 14 s (one RPC retry), 0.098 SOL per mirror; Add LP on the new tPunch mirror went through (`scripts/e2e.ts`, tx 3pD8KC…).

## 2026-12-15 — Public deploy has no demo wallet
Choice: the hosted build (safliq.vatanta.xyz) is built with `NEXT_PUBLIC_DEMO_WALLET` empty; visitors connect Phantom/Solflare. Reason: a `NEXT_PUBLIC_` value ships in the browser bundle, so anyone could take the demo key and drain its devnet SOL. Checked that the key string is absent from `.next/static` and `.next/standalone`.

## 2026-12-15 — Repo goes public
- Satoshi font files removed from the repo (and from history before publishing); the web loads Satoshi from Fontshare's CDN. Reason: the font license does not allow redistributing the files.
- The validated Cover v2 inputs (`calibration_v3.json`, `sample_v3.json` gzipped) are back in the repo under `backend/validated/`, byte-identical (SHA256SUMS), so a fresh clone can start the API. No value changed.
- Attribution reads "Data by CoinGecko API" (hackathon rules).
