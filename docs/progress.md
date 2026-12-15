# Progress log

One entry per step (what shipped, what was cut, test results, links).

## 2026-12-13 — Cover v2 first validation (pool-level dead rule)

- Shipped: Cover v2 pricing (`backend/pricing/cover.go`, `state.go`, `predict.go`), shared vectors (`vectors/cover.json`), one-shot validation `cmd/validate`. Commits 960daf1, f734855.
- Result: only Established passed (12h, LR 0.36, 4 pools). Emerging failed (LR 10.4 / 5.9), New failed (1.03), Core had no test windows.
- Superseded by the token-level rerun (user decision, option 2).

## 2026-12-13 — Step 1: token-level settlement and validation run 2 (done)

- Shipped: token-level settlement (`market/token.go`, `pricing.SettleOutcome`), reference-pool rule (`market.RefPools`, fake-pair proof test), Core sample, run 2 of `cmd/validate`. Commit 96c5e9b; results `docs/m2/validate-v2-token-2026-12-13.txt`, `docs/m2/calibration_v3.json`.
- Sample: 2,083 pools (18 Core pools added), 120,547 windows; build 21 min, 7,160 CoinGecko calls.
- Result applied automatically: **Core 24h** (LR 0.60, 7 pools → $100 coverage cap per market), **Established no cover** (LR 0.94 at 12h, LP stays open), **Emerging 6h** (LR 0.47, 16 pools), **New 1h** (LR 0.89, 42 pools). Recorded in `pricing/params.go` (`ValidatedTenor`) and SPEC 6.8.
- Deviation logged: CoinGecko token OHLCV for SOL follows a fake MONERO/SOL pool with no history before Dec 9, so the token price comes from reference pools chosen by `RefPools` (decisions.md).
- Tests: `go test ./...` pass.

## 2026-12-13 — Step 2 (program, staging, keeper) and Step 3 (API, web): done on a local validator; devnet deploy waits for SOL

- **Program v3**: Predict (rounds, bets, 80/20 split, refund, void), proportional cover with the 16-point curve, tier tenor caps, the replay tenor on the replay market only, rake kept apart from principal, 10% fee to the treasury. `cargo test -p safliq`: 3 unit and 6 LiteSVM tests pass.
- **Staging** (`scripts/stage.ts`): ran in full on `solana-test-validator`, with the DLMM program cloned from devnet and Safliq loaded. It created 5 markets (tSOL, tJUP, tcbBTC for Predict; tTWO Emerging; tcNFTs replay), the vault (50k tUSDC), the lookup table (40 addresses) and BOT funding. Devnet itself is blocked: the deployer has 0 SOL and the RPC faucet is closed (see decisions.md). Commands are in `docs/DEPLOY.md`.
- **SPEC 13 "done when" on localnet**:
  - One Add LP with cover. `scripts/e2e.ts` ran: swap, then a 1,038-byte v0 tx with fee + position + buy_cover, co-signed in `/api/submit`. The same flow ran in Chrome through the wallet adapter (puppeteer).
  - Rounds settled. The keeper settled the 14:30 UTC rounds: JUP Settled (BOT winner owed $9, rake $1 to the vault); SOL and cbBTC No winner, refunded.
  - A cover settled. The replay cover paid **$5.18 on $90 coverage**. Entry 0.0001704, settlement 15-min TWAP 0.0001548 from the recorded candles. The payout matches `web/lib/payout.ts` to the micro-USDC.
- **API**: `/api/config`, `/api/plan`, `/api/submit`, `/api/rounds`, `/api/positions`, `/api/vault`, `/api/route`, `/api/calibration` (v3) and `/api/demo/replay`. The keeper runs in the API process.
- **Web**: Explore, Predict, Plan, Positions, Vault and Calibration, following `Safliq UI UX.html`, with a hash router. `npx next build` passes. Screenshots are in `docs/screenshots/`.
- **Tests**: `go test ./...` passes (keeper idempotency and retry tests included); `npx tsx --test lib/payout.test.ts` gives 2 passing; `cargo test -p safliq` passes.
- **Fixed after checking live data**:
  - Round ranges now come from a reference pool that is actually trading (JUP's deepest pool had been silent for 50 minutes).
  - Recent empty minutes are no longer cached as "no trade".
- **Cut**: nothing yet. The minimal router (`/api/route`) exists, but Plan uses the clicked pool.
- **Added** (15:10 UTC):
  - Positions now has Withdraw (close + swap back + 0.15% fee, with a warning before it voids an active cover) and Renew cover (withdraw, then a fresh Plan; see decisions.md).
  - Tested in Chrome on localnet. Cover #2, bought through the UI on the replay market, paid $11.73 on $90 coverage: entry $0.0001704, settlement TWAP $0.0001400. Renew closed its position, swapped back (fee $0.23) and opened Plan.
- **Blocked**:
  - Devnet deploy: the deployer `HbPy…FtEE` has 0 SOL, and `solana airdrop` is rate-limited. About 8 SOL from faucet.solana.com is needed; then follow `docs/DEPLOY.md`.
  - Hosting: no Vercel or Fly credential on this machine. The Dockerfile is built and tested.

## 2026-12-13 — Devnet live

- **Program**: deployed to devnet, `a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs`, slot 532665271. `cargo test -p safliq` passed right before the deploy.
- **Staging**: `CLUSTER=devnet stage.ts` created 5 markets, the vault (50k tUSDC), lookup table `HTeq83A1ukSmj6kcdfuurb7Ee5gFZEq34yaSNvczXz8o` and BOT funding (`deployments/devnet.json`).
- **Verified on devnet** (Chrome, wallet adapter, demo wallet `3eQg…vrmP`):
  - Faucet works.
  - Add LP with cover on SOL: 24h tenor, $90 coverage, premium $1.08.
  - Add LP with cover on the replay market. That cover settled Paid at **$3.48**: entry $0.0001704, recorded 15-min TWAP $0.0001591.
  - A $10 Predict bet. The SOL round settled with a winner: $25 losing, $5 rake to the vault.
  - Rounds with no winner refunded. The BOT stakes $5 on each of the two central ranges.
- **Fixes found on devnet**:
  - The public devnet RPC returns 429s. Calls now rotate across several endpoints (`backend/rpcpool`, `web/lib/rpc.ts`).
  - Websocket confirmations hung, so the web now confirms by polling.
  - A stalled endpoint held the keeper for minutes (the HTTP default timeout is 5 min). Each attempt now has a 20 s limit, with a test.
  - `stage.ts` now handles the lookup table's recent-slot check.
- **Open**:
  - Hosting: no credential here. Until it is hosted, the keeper runs on this Mac and stops when the Mac sleeps or loses its network; a 20-minute network gap on Dec 13 delayed settlements by up to an hour.
  - SOL budget: about 1.7 SOL a day (estimate) for round and BOT bet rent.

## 2026-12-14 — UI redone to match the design file
Explore, Plan, Positions, Vault, Calibration rebuilt against `Safliq UI UX.html` (layout, sizes, colours taken from the file); Predict restyled in the same system. The wallet button is on every page. API adds a price series to active covers and daily flows / exposure / sfLP price to the vault. Checked: `tsc` clean, `go vet` + build OK, each page screenshotted against the design PNGs with no page errors; README screenshots refreshed.

## 2026-12-14 — UI v2 from the updated design file
Rebuilt all six screens against `Safliq UI UX (1).html` (adds a Predict screen). New API: `/api/rounds` returns per-token 60-minute price series and 24h change from CoinGecko. Checked: `tsc` clean, `go vet` + build OK, API restarted, every page screenshotted with no page errors; README screenshots refreshed. Deviations from the design are logged in decisions.md.

## 2026-12-14 — New-token Predict
- Backend: `market.CheckNewToken` (hard blocks + floor, every number sourced), keeper new-token set (hourly pick from the scan, user add, re-check at each open), `GET /api/predict/check`, `POST /api/predict/add`, `/api/rounds` returns `new_tokens` and the supply of new-token rounds.
- Web: Predict shows majors then "New tokens", new-token rounds in market cap, and a "Check a new token" box.
- Ran: go build/vet/test (keeper, market, chain, pricing ok); `/api/predict/check` live: BROK eligible (mcap $1.12M fdv, vol $1.75M), CALYPSO eligible ($673k), BEAT not ($331k < $500k), a fake BROK not. The keeper picked TWO, BROK, CALYPSO and opened their 08:30 UTC rounds on devnet next to SOL and cbBTC (BROK ranges $848K–$1.52M).

## 2026-12-14 — Explore paging, on-demand devnet mirrors
- Explore: 60 cards first, then 21 per "Load more" (no auto-load on scroll; user request). `/api/pools` takes `offset`/`limit` (limit ≤ 60).
- LP on any unblocked pool: `POST /api/lp/enable` stages a devnet mirror with `scripts/stage.ts` (retries the next devnet RPC on 429), reloads the deployment. Plan shows "Enable on devnet" instead of "Quote only".
- Ran: BROK/SOL (APARbQ…) mirrored as tBROK (pool 2r2ARq…, market HeeGdg…) in 65 s after one 429 retry; deployer spent 0.116 SOL. Add LP on tBROK: being verified.
- Verified Add LP on the on-demand tBROK pool: `scripts/e2e.ts` (swap 6dQqQ6…, LP 2FLn99…, position 6vbd1e…) and the same flow in Chrome with the demo wallet ("Swapped half into BROK", "Position added (no cover)"). BROK was "Cover paused" (1h drop > 10%), so no cover was quoted, as designed.
- Fixed: a single-pool quote no longer stops at the scan's cheap eligibility check, so pools below the cover floor get an LP-only plan (CALYPSO/SOL CGYimo…: fee APR 64%, TVL $31k < $50k, no cover). Add shows "Not enough tUSDC" above the wallet balance.

## 2026-12-14 — Demo video
- Demo video v1 (2:39, 1440x900, H.264 + AAC): recorded from the live app on devnet with puppeteer screencasts, narration by macOS `say` (Evan), captions and a cursor drawn by an injected overlay. Video and recording scripts are kept outside the repo (user request), in a separate local media folder.
- Real devnet transactions on camera: a $10 SOL bet; Enable on devnet for CALYPSO/SOL (CGYimo…, 0.116 SOL); LP-only Add on it; Add with 30% cover on the replay market. The Positions shot shows the earlier replay cover Paid $3.48.
- Found while recording: a second replay cover inside the 10-minute window is refused by the program with MarketCapacity (0x177b), as designed: the replay market caps coverage at $100 and one $90 cover was still active.

## 2026-12-15 — Audit fixes and token logos
- **Claim bug** (user report): the Claim button sent every claim at once with no busy state, and the next `/api/rounds` read could come from an RPC node a few slots behind, so a claimed bet showed again and a second click failed with `AlreadyClaimed` (6024, 0x1788). Claims now run one at a time; the button disables while claiming; claimed bets hide at once; `AlreadyClaimed` counts as done.
- **Token logos**: `GET /api/logos?mints=…` returns logo URLs from CoinGecko `/onchain/networks/solana/tokens/multi` (10-minute cache, batched per page). Explore cards, Plan header, Positions and Predict chips show them; a token without a logo keeps its letter.
- **Audit** (headless Chrome over all pages, every GET endpoint): no page errors, no NaN/undefined, no horizontal overflow. Fixed:
  - Explore showed a red error during the first scan after an API restart; it now says it is scanning and retries every 10 s.
  - The replay Plan page dead-ended on "replay window finished"; it now has a Restart the replay button (DEMO_MODE only).
  - Plan said "Net APR after cover" with cover off; it now says "Net APR, LP only".
- Ran: `go test ./api/... ./coingecko/...` ok, `tsc` clean, eslint shows only the 3 errors that predate this change. 112 of 112 logos loaded on the first Explore page.
- Seen, not changed: CoinGecko usage projects about 485k calls a month, over the 400k warning line (fine for the judging window); devnet RPC 429s are absorbed by endpoint rotation.

## 2026-12-15 — Repo cleanup
Removed files nothing references: Parachute-era mockups and logos, the M0 fork map, the v1 video script (the video lives outside the repo), 7 old screenshots, create-next-app boilerplate (default SVGs, web/README.md) and 11 unused Satoshi weights (the CSS loads only the variable font). Kept: validation outputs in docs/g0 and docs/m2 (evidence for SPEC 6.8/6.9), localnet configs (used by stage.ts and e2e.ts), web/AGENTS.md (Next 16 notes for coding agents). `tsc` and `next build` pass after the removal.

## 2026-12-15 — Every unblocked pool on devnet
- 175 new mirrors staged by `POST /api/lp/enable-batch` (08:42–11:31 UTC): 186 devnet markets in all, 142 with their own lookup table. Every unblocked pool in the scan (177) has a devnet copy; Plan sets one up on its own for pools that appear later.
- Cost: about 17.3 SOL of devnet SOL (≈0.098 per mirror); deployer left with 1.25 SOL.
- Checked: Add LP on tPunch (shared lookup table) and tbaton (own lookup table, 777-byte v0 tx) with `scripts/e2e.ts`; Plan for DOOMSDAY/SOL reports `devnet_enabled`; headless audit of Explore, Predict, Positions and that Plan: no errors.
- One RPC change: devnet endpoints are tried sonic → onfinality → api.devnet.solana.com (the public one returned 429s for minutes at a time).

## 2026-12-15 — Click-through audit (every flow, real devnet transactions)
Drove every flow in headless Chrome with the demo wallet: faucet, Explore tabs/search/Load more/card to Plan, Plan (amount, cover switch, tenor, hold, Not enough tUSDC, under $10), Add with 30% cover, Positions Withdraw and Renew, Predict bet and token checks, Vault deposit/withdraw, Calibration tabs, a blocked pool, and 390 px phone layouts. Fixed what failed:
- Turning cover off locked the cover switch: `/api/plan` with `c_bps=0` returned "Cover unavailable", so Plan disabled the switch and said "No cover for the Emerging tier". Status now follows the LP-only APR when cover is off (`market/v2.go`); Plan names the real reason when a pool has no cover (e.g. TVL below the floor).
- "Net APR after cover" showed when the pool had no cover; it now needs cover on and available.
- Positions kept a green "Covered" pill and a position value after Withdraw; it now says "Position closed · void at expiry" and shows the payout as $0 (void).
- The ring said "6h 1m of 6h" (expiry rounds up to the 5-minute grid); it now shows the real window ("of 6h 2m").
- Phones: the Plan/Predict/Vault side column was 380-400 px wide and scrolled sideways; it now takes the full width.
Not testable locally: the no-wallet state, because `NEXT_PUBLIC_DEMO_WALLET` auto-connects the demo wallet.
- Follow-up the same day, the flows left over:
  - Claim: placed $1 on all 8 ranges of one SOL round through the UI. Range 7 won ($1 winning, $18 losing), and Claim paid $15.40 = 1 + 0.8 · 18, matching SPEC. The button then disappears.
  - Replay cover: Restart the replay, then Add $300 with cover. It settled Paid +$5.18, and Positions shows it.
  - No wallet: production build without `NEXT_PUBLIC_DEMO_WALLET` (the key is absent from `.next/static`). All 6 pages render with no errors, and every action opens the wallet picker.

## 2026-12-15 — Hosted: https://safliq.vercel.app
- Web on Vercel (project `safliq`); `/api/*` is proxied server-side to the API on the VPS, so the VPS address is not in the browser bundle (checked the bundle and the response headers).
- API and keeper run in the `safliq-api` container on the VPS with the full CoinGecko cache (4.7 GB, uploaded zstd-compressed). The local API was stopped first, so only one keeper runs.
- Public build has no demo wallet (see decisions.md). A headless browser opened all six pages on the public URL: data loads and there are no errors. The keeper on the VPS opens and settles rounds.
- Known: `/api/rounds` takes up to ~18 s from the VPS (devnet getProgramAccounts latency).
