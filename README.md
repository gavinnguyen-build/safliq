# Safliq: Predict, LP and Cover on Meteora DLMM

**Earn LP fees on long-tail Solana tokens without taking the whole crash.**
Safliq is one app with three products that feed one vault: predict where a token closes in 15 minutes, open a Meteora DLMM position in one click, and buy cover that pays back part of the loss if the token falls. Every market number comes from the **CoinGecko onchain API** on mainnet. Funds and transactions run on **Solana devnet**.

**Live app: https://safliq.vercel.app** · Program [`a7RDWm…gFs`](https://explorer.solana.com/address/a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs?cluster=devnet) on devnet · CoinGecko × Superteam **Long Tail** hackathon, *Trading & Financial Markets* track

![Explore](docs/screenshots/explore.jpg)

---

## Contents

- [In 30 seconds](#in-30-seconds)
- [The problem](#the-problem)
- [What Safliq does](#what-safliq-does)
- [Try it in 5 minutes (judges)](#try-it-in-5-minutes-judges)
- [Screenshots](#screenshots)
- [How CoinGecko API is used](#how-coingecko-api-is-used)
- [How Solana is used](#how-solana-is-used)
- [Architecture](#architecture)
- [One Add LP with cover, step by step](#one-add-lp-with-cover-step-by-step)
- [How the cover is priced](#how-the-cover-is-priced)
- [Validation: are the numbers right?](#validation-are-the-numbers-right)
- [Risk controls](#risk-controls)
- [How Safliq makes money](#how-safliq-makes-money)
- [Data principles](#data-principles)
- [New tokens](#new-tokens)
- [Demo mode (replay)](#demo-mode-replay)
- [Limits](#limits)
- [Run it locally](#run-it-locally)
- [Tests](#tests)
- [Repository](#repository)
- [Built during the hackathon](#built-during-the-hackathon)

---

## In 30 seconds

| | |
| --- | --- |
| **Who it is for** | Solana LPs and traders who want the high fees of new and long-tail Meteora pools but cannot stomach a −60% day. |
| **Predict** | 15-minute parimutuel rounds on 8 price ranges. Majors (SOL, cbBTC, JUP) in USD, newly launched tokens as **market cap**. Losers pay 80% to the winners and 20% to the vault. If nobody picked the winning range, everyone is refunded. |
| **LP** | One click swaps half the deposit and opens a Spot position on a Meteora DLMM pool. It works on any pool that passes the hard blocks. All 177 unblocked Explore pools have a devnet mirror at their real mainnet price (186 markets in total). |
| **Cover** | Optional. At expiry the vault pays `c` (1–30%, your choice) of the position's loss below entry. It settles on a 15-minute TWAP from CoinGecko, and the collateral is locked in full the moment you buy. |
| **Why trust the price** | Each tier's cover tenor was fit on data before Dec 6 and tested **once** on Dec 6–13 data it had never seen. A tier that failed gets no cover. The results are on the Calibration page. |
| **Where the data comes from** | CoinGecko onchain API (mainnet pools) for every price, volume, TVL, holder check and settlement. Every number in the UI shows its endpoint and fetch time on hover. |

## The problem

New tokens on Solana launch into Meteora DLMM pools every day. Their LP fees are often hundreds of percent APR, because volume is huge relative to liquidity. Many of them also fall hard within hours. An LP in such a pool collects fees, then watches the position turn into the token that just dropped 50%.

Today the LP has two bad options: stay out and miss the fees, or go in naked. There is no way to keep the fee income and hand part of the downside to someone who is paid to take it. There is also no simple way to take a short view on where a fresh token closes in the next 15 minutes without trading it.

Safliq gives each side a market:

- the **LP** keeps the fees and buys back a chosen share of the crash;
- the **underwriter** earns premiums plus the Predict rake for carrying that risk, with every payout fully collateralized;
- the **predictor** takes a short, capped view on majors and new tokens, and the losing side of each round funds the cover vault.

## What Safliq does

```mermaid
flowchart LR
  subgraph User
    P[Predict bet]
    L[LP deposit]
    C[Cover premium]
  end
  P -->|winners: stake + 80% of losing stakes| W[Winners]
  P -->|20% of losing stakes = rake| V[(Cover vault)]
  L -->|swap half + Spot position| M[Meteora DLMM pool]
  L -->|0.15% swap fee| T[Treasury]
  C -->|90%| V
  C -->|10% app fee| T
  U[Underwriters] -->|deposit tUSDC, get shares| V
  V -->|payout at expiry: c × loss| L
```

- **Explore** lists every Meteora DLMM pool on Solana that CoinGecko tracks, scored live: fee APR, net APR after cover, "$1,000 earns $X/day", tier, warnings and hard blocks. Tabs: All, Protectable, Not worth LPing, Blocked, Hot.
- **Plan** (one pool) shows your PnL at expiry for any price move with and without cover, the LP range, the premium breakdown, the cover tenor for the tier, and net APR. One **Add** button runs the swap, the position and the cover.
- **Predict** runs 15-minute rounds on SOL, cbBTC, JUP and up to 6 new tokens. Anyone can **Check a new token** by symbol or mint and see exactly which rule it passes or fails.
- **Positions** shows each cover counting down, its price against entry, the payout if it ended now, and the settled history with the TWAP each one settled on.
- **Vault** is where underwriters deposit and withdraw, and see NAV, locked collateral, inflows (premiums, rake, payouts) and exposure by market.
- **Calibration** shows the one-shot validation per tier: loss ratios by tenor, the age-bucket split, and a predicted-vs-realized reliability plot.

## Try it in 5 minutes (judges)

Nothing to install: open **https://safliq.vercel.app**.

1. **Wallet.** Use Phantom or Solflare **set to Solana devnet** (Phantom: Settings → Developer Settings → Testnet Mode → Solana Devnet). Your wallet pays the transaction fees, so get about **1 devnet SOL** from [faucet.solana.com](https://faucet.solana.com) first.
2. **Get tUSDC.** On Explore, press **Get tUSDC** for 1,000 free test USDC.
3. **Explore → a Protectable pool → Add.** Leave Insurance on (pick 1–30%) or switch it off for plain LP, enter an amount, press **Add**. You sign two transactions: the swap, then the position with the cover, which the backend co-signs after it re-checks the quote.
4. **See a cover pay out in 10 minutes.** Open the **cNFTs / SOL (REPLAY)** pool: its price replays a real crash from CoinGecko minute candles. Press **Restart the replay**, then **Add** with cover. Ten minutes later it settles on the TWAP, and **Positions** shows the payout.
5. **Predict.** Pick a range on SOL and place a bet. Or type `BEAT` in **Check a new token** to watch it be refused with the reason, and `BROK` to see one that passes.
6. **Vault and Calibration.** Deposit as an underwriter, then read why each tier has the tenor it has.

Hover any number to see its CoinGecko endpoint and fetch time.

## Screenshots

| Explore: every Meteora pool, scored from CoinGecko onchain data | Plan: LP with proportional cover (replay market) |
| --- | --- |
| ![Explore](docs/screenshots/explore.jpg) | ![Plan with cover](docs/screenshots/plan-cover.jpg) |
| **Predict: 15-minute parimutuel rounds** | **Positions: settled covers, paid on the 15-minute TWAP** |
| ![Predict](docs/screenshots/predict.jpg) | ![Positions](docs/screenshots/positions.jpg) |

## How CoinGecko API is used

CoinGecko is the only market data source. It decides which pools exist in the app, what they are worth, what a cover costs and what it pays.

All calls go through one rate-limited Go client (`backend/coingecko`) with a SQLite cache. Closed minute candles are cached forever, pool data for 60 s, token info for 10 min. The API key never leaves the backend. Every number the API returns carries `source` (the endpoint path) and `as_of`, and the UI shows them on hover. The app footer reads **Data by CoinGecko API**.

| Number in Safliq | CoinGecko endpoint |
| --- | --- |
| Explore pool list (Meteora DLMM on Solana) | `/onchain/pools/megafilter?networks=solana&dexes=meteora`, plus `/onchain/networks/solana/trending_pools` for the Hot tab |
| TVL, 24h/6h/1h volume, quote reserve, net buy volume, pool age | `/onchain/networks/solana/pools/multi/{addresses}` and `/pools/{pool}` |
| Entry price P0 (15-minute TWAP), volatility, trend, 1h drop (Cover paused), sparkline | `/onchain/networks/solana/pools/{pool}/ohlcv/minute` (paged with `before_timestamp`) |
| Honeypot flag, mint and freeze authority, top-10 holder share | `/onchain/networks/solana/tokens/{mint}/info` |
| New-token market cap (`market_cap_usd`, else `fdv_usd`) and token logos (`image_url`) | `/onchain/networks/solana/tokens/multi/{mints}` |
| Token tier: Core = SOL + liquid staking tokens + top 200 by market cap | `/coins/markets?category=liquid-staking-tokens`, `/coins/markets` (top 200), `/coins/list?include_platform=true` (mint mapping), `/coins/{id}` (market-hours categories) |
| A token's reference pools (settlement source) and its 24h volume and age | `/onchain/networks/solana/tokens/{mint}/pools` |
| **Cover settlement price** (15-minute TWAP at expiry) and the dead-token check | `/onchain/networks/solana/pools/{reference pool}/ohlcv/minute` |
| **Predict** P_ref, the 8 ranges (σ of 1-minute returns over 24h) and the settlement price (5-minute TWAP at close) | `/onchain/networks/solana/pools/{reference pool}/ohlcv/minute` |
| Live price on Positions | `/onchain/simple/networks/solana/token_price/{mints}` |
| Validation sample (2,083 pools, 120,547 windows) | `/pools/multi`, `/ohlcv/minute`, `/tokens/{mint}/pools`, `/coins/markets` |

Not from CoinGecko: the DLMM base fee and bin step come from the mainnet `lb_pair` account, and the Token-2022 extensions from the mint account, both over read-only mainnet RPC. One cohort list of pool **addresses** for the validation sample comes from Meteora's pool list, because no free RPC serves `getProgramAccounts`. No number is read from that list, and each address is owner-checked over RPC.

**Settlement is never a single tick.** Cover settles on a 15-minute TWAP. A token counts as dead (full payout) only when it had no trade anywhere (its reference pools and the cover's own pool) for the 60 minutes before expiry; emptying one pool never pays by itself. Predict settles on a 5-minute TWAP.

## How Solana is used

- **Anchor program** (`programs/safliq`, Anchor 1.2, program id `a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs`):
  - *Vault:* underwriter vault with share tokens, and a tUSDC faucet.
  - *Cover:* `buy_cover` checks the quoter's signature, the tenor cap per tier, the 30% NAV lock cap, the per-market cap, the 16-point value curve and that the DLMM position exists, then locks `coverage = c · V0`. Settlement uses a write-once price record and pays `payout = coverage · (1e6 − v(P)) / 1e6` (u128, round down).
  - *Predict:* rounds, bets, the 80/20 split, refunds when no one wins. Stakes sit in a separate escrow.
  - *Fees and rake:* 10% of each premium goes to the treasury. The Predict rake is kept apart from underwriter capital, and subsidies draw only on the rake.
- **Meteora DLMM** through the official SDK on devnet: swap, Spot position, add and remove liquidity, all built client-side and signed by the user's wallet.
- **Versioned transactions with address lookup tables**, so the swap fee, position, liquidity and `buy_cover` fit in one transaction (a shared table, plus one per market once the shared one is full).
- **Keeper** (Go, inside the API process), every 20 s: opens a Predict round on each 15-minute mark for eligible tokens, posts settlement prices, settles rounds and covers, and runs the labeled BOT bettor. Settlement is idempotent: the price record is write-once, and a retry after a failed send only settles.
- **Wallets:** any Wallet Standard wallet (Phantom, Solflare, Backpack).
- Payout math is identical in Rust (`programs/safliq/src/math.rs`), Go (`backend/pricing/cover.go`) and TypeScript (`web/lib/payout.ts`), all tested against the same vectors (`vectors/cover.json`).

## Architecture

```mermaid
flowchart LR
  B[Browser<br/>Next.js app] -->|/api/*| VC[Vercel<br/>web + /api proxy]
  VC --> API[Go API + keeper<br/>VPS]
  API -->|one rate-limited client,<br/>SQLite cache| CG[(CoinGecko<br/>onchain API)]
  API -->|read-only: lb_pair, mint| MR[(Solana mainnet RPC)]
  B -->|user signs| DV[(Solana devnet<br/>Safliq program +<br/>Meteora DLMM)]
  API -->|quoter co-sign,<br/>oracle prices,<br/>settlement| DV
```

- The **web** builds every transaction client-side with the Meteora DLMM SDK (`cluster: "devnet"`) and the Anchor IDL. The user signs first; the backend co-signs in `/api/submit`.
- The **API** serves pools, quotes, rounds, positions, the vault and calibration, each number with its provenance. It is also the **quoter** (it signs cover quotes it has just re-checked) and the **oracle** (it posts settlement prices with their CoinGecko source).
- **One pricing function.** Live quotes and the validation run call the same Go package (`backend/pricing`). There is no second implementation.

## One Add LP with cover, step by step

```mermaid
sequenceDiagram
  participant U as User wallet
  participant W as Web (Plan)
  participant A as Safliq API
  participant CG as CoinGecko
  participant S as Solana devnet
  W->>A: GET /api/plan (pool, amount, c, tenor)
  A->>CG: OHLCV minute, pool info, token info
  A-->>W: quote: range, curve, EL, premium, subsidy, APR, sources
  W->>U: sign tx 1 (DLMM swap, 1% min-out)
  U->>S: swap half into the token
  W->>U: sign tx 2 (v0 + lookup table): 0.15% fee, Spot position, liquidity, buy_cover
  U->>A: POST /api/submit (user-signed)
  A->>CG: re-check price vs 15-min TWAP (≤ 3%), hard blocks, Cover paused
  A->>A: compare every buy_cover field with the quote
  A->>S: co-sign as quoter, send
  S-->>W: cover Active, coverage locked in the vault
```

If the re-check fails (for example the price moved more than 3% from its TWAP), nothing is sent and the UI asks for a re-quote.

## How the cover is priced

The premium is the expected payout for the pool's current state, plus a margin, minus a subsidy paid from the Predict rake (SPEC 6.4):

```
EL       = expected loss share of the pool's state cell × experience factor k
gross    = c · V0 · EL · (1 + m)                        m = 0.20
subsidy  = min( 0.5 · c · V0 · EL,  available rake balance )
premium  = max( gross − subsidy,  $0.10 )
```

- **State cells.** A pool is placed in a cell by age bucket × volatility tercile × volume trend, all from CoinGecko minute candles. EL is the mean realized loss of historical windows in that cell for the tenor, computed with the same 16-point Spot curve the payout uses.
- **Experience factor k** (0.8–3) scales the cell by the last 7 days of realized losses.
- **Eligibility.** Cover needs TVL ≥ $50k, 24h volume ≥ $100k, a validated tenor for the tier, and no "Cover paused" (price down more than 10% in the last hour, or 1h net selling above 5% of TVL).
- **Net APR after cover** = fee APR − premium / V0 · 365 / T − entry and exit cost / V0 · 365 / H. Fee APR uses recent volume with a decay, the fee rate from the mainnet `lb_pair`, your share of the liquidity and the share of time the price stayed in range.

The constants are in `backend/pricing/params.go`, each with a comment saying where it came from.

## Validation: are the numbers right?

**v1 failed and was dropped.** It was a put spread with a fixed maximum loss, priced from crash frequencies. On real out-of-sample data its loss ratio was far above 1.

**v2 is the proportional cover with state cells.** Each tier and tenor was tested **once**:

- fit on outcomes known before Dec 6, tested on windows starting Dec 6–13;
- no change after seeing the result;
- a tenor passes when the loss ratio (payouts ÷ premiums before subsidy, at c = 30%) is ≤ 0.9 and no age bucket is above 1.0;
- each tier gets its longest passing tenor; a tier with none gets no cover, and its pools stay open for LP.

*Run 1 (pool-level dead rule) was superseded.* Emptied blue-chip pools were labeled dead and paid in full while the token kept trading, so the rule was changed to token-level settlement and run once more.

*Run 2 is the result in force:* token-level settlement, 2,083 pools (600 cohort pools, 1,539 created Nov 20 – Dec 10, 18 Core pools), 120,547 windows. It is served by `GET /api/calibration` and shown on the Calibration page; the inputs are in `backend/validated/`.

| Tier | 1h | 6h | 12h | 24h | Test pools | Cover tenor |
| --- | --- | --- | --- | --- | --- | --- |
| Core | 0.93 ✗ | 0.73 | 0.64 | **0.60** | 7 | **24h**, capped at $100 per market (fewer than 10 test pools) |
| Established | 1.96 ✗ | 1.37 ✗ | 0.94 ✗ | – | 4 | **No cover** (LP stays open) |
| Emerging | 0.57 | **0.47** | – | – | 16 | **6h** |
| New | **0.89** | – | – | – | 42 | **1h** |

Loss ratio = payouts ÷ premiums on the test set. Below 1 means premiums covered payouts.

## Risk controls

- **Full collateral.** `vault.locked` equals the sum of `coverage` over active covers, and the vault balance is always at least `locked + rake_balance`. Payouts are never pro-rated.
- **Caps.** Locked ≤ 30% of NAV in total, a per-market cap, and Core capped at $100 per market because it passed on only 7 test pools.
- **Subsidies never touch underwriter principal.** They draw only on the rake balance and stop at zero.
- **Hard blocks are absolute.** Honeypot flag, freeze authority, transfer fee, transfer hook or an unreadable mint: no quote, no cover, no Add LP transaction, no Predict round. The backend re-checks before co-signing.
- **Cover paused** on a fresh crash or heavy net selling: no new cover or renewal until it clears. Covers already bought run to expiry.
- **Price deviation guard.** A quote is refused when the live price is more than 3% from its 15-minute TWAP.
- **No single-tick settlement.** 15-minute TWAP for cover, 5-minute TWAP for Predict.
- **Hot is ranking only.** The heat score sorts the Hot tab and never changes a premium, an eligibility check or a block.

## How Safliq makes money

1. **0.15% of LP swaps**, entry and exit, paid to the treasury in the Add LP transaction.
2. **10% of every cover premium**, paid to the treasury by the program.
3. **20% of every Predict round's losing stakes** goes to the cover vault. It grows underwriter capital and can subsidize premiums.

## Data principles

1. Every market number comes from the mainnet pool via CoinGecko: entry price, volatility, return distribution, holder data, settlement prices, volume and TVL.
2. Pool and mint parameters come from mainnet accounts over read-only RPC.
3. Devnet is only for funds and transactions. A devnet pool's price is set to the mainnet price when it is created and is never synced afterwards. It is never used for pricing, settlement or IL.
4. Position value and IL on screen use the same model as the payout (the 16-point curve of the Spot allocation at the mainnet price).
5. Every number shows its source and fetch time. Nothing is invented: if an endpoint fails, the UI shows the error.

## New tokens

- **Predict on new tokens.** Up to 6 young tokens have rounds at the same time, next to the majors. A token qualifies when it passes the hard blocks and has market cap ≥ $500k (CoinGecko `market_cap_usd`, else `fdv_usd`), 24h volume ≥ $250k over its SOL/USDC/USDT pools, and an oldest pool between 1 hour and 7 days old. The keeper picks them every hour by volume, and anyone can **Check a new token** on the Predict page and add it while a slot is free. Each token is re-checked at every round open. Ranges are shown as market cap = price × the mainnet mint's supply at open; settlement is the 5-minute TWAP of the reference pool. A token whose mint authority is still set is flagged.
- **LP on new pairs.** Every unblocked Explore pool has a devnet mirror: a test mint and a devnet DLMM pool created at the mainnet price, seeded and registered as a market (`scripts/stage.ts`). A pool that appears later shows **Enable on devnet**, which runs the same staging on demand (`POST /api/lp/enable`, about a minute). Nobody trades the devnet copies, so the fees shown are expected fees from mainnet volume.

## Demo mode (replay)

So a cover payout can be seen in minutes, `DEMO_MODE=true` enables one flagged replay market with a 10-minute term (the program accepts 600 s only on that market).

- **What it plays.** A recorded window of **real CoinGecko minute candles** from a mainnet pool that crashed: cNFTs/SOL `H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj`, 2026-09-29 22:19 to 2026-09-30 00:45 UTC, played back in real time after **Restart the replay**. Check it on [GeckoTerminal](https://www.geckoterminal.com/solana/pools/H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj) or with `/onchain/networks/solana/pools/H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj/ohlcv/minute`.
- **Same rules as live.** Entry, live and settlement prices come from the replayed series with the same TWAP rules; Cover paused triggers as the real drop starts.
- **Labeled.** Every related screen shows a **REPLAY** tag with the pool and time range. Every other market is live. No price is ever edited by hand.

The window is in `deployments/replay.json`.

## Limits

- **Team vault seed.** The team seeded the devnet vault with 50,000 tUSDC and is its only underwriter at launch.
- **Team oracle key.** Settlement prices are posted by a team-held oracle key (the keeper). Each posted price records its CoinGecko source and window, shown on Positions and Predict.
- **The exit fee is not enforceable outside the UI.** The 0.15% exit swap fee is charged by Safliq's withdraw flow; the program cannot force it on a withdrawal built elsewhere.
- **BOT bets.** A team wallet (`EZJRGYs12uLDW8W4HtZ9tFKx5Wu5p9VQ9t7phmWRQWzE`) stakes 5 tUSDC on each of the two central ranges of every round so rounds have a counterparty. Its bets are flagged `bot = true` on chain and tagged **BOT** in the UI.
- **Position check.** The program confirms the DLMM position account still exists for the cover's owner and pool, not the liquidity inside it. Withdrawing early voids the cover, and the UI says so.
- **Short tenors.** 1h to 24h by tier. Renewal is a new cover at a fresh quote.
- **Devnet pools** are team-created and thin, and their prices drift from mainnet because there is deliberately no price-sync bot. Swaps on them exercise the transaction flow only.
- **Speed.** The Predict page can take several seconds to load when devnet RPC is slow.

## Run it locally

Requirements: Go 1.27, Node 20+, a CoinGecko Pro API key (Analyst plan), a devnet wallet. Without the oracle, quoter and bot keypairs the API still serves the read routes (pools, quotes, rounds, calibration); the keeper and co-signing stay off with a stated reason.

```bash
# 1. Backend (API + keeper)
cd backend
cp .env.example .env            # set COINGECKO_API_KEY; keypair paths for ORACLE/QUOTER/BOT are optional
mkdir -p data && cp validated/calibration_v3.json data/ && for f in sample_v3 sample_onchain_24h; do gunzip -c validated/$f.json.gz > data/$f.json; done
set -a && . ./.env && set +a
go run ./cmd/api                # http://127.0.0.1:8080 (the first pool scan takes a few minutes on an empty cache)

# 2. Web
cd ../web
cp .env.example .env.local      # API URL, devnet RPCs (tried in order on 429), program id
npm install && npm run dev      # http://localhost:3000
```

Rebuild the program and the devnet staging from scratch with `docs/DEPLOY.md`. The hosted setup (Vercel + VPS) is in `deploy/README.md`.

## Tests

```bash
cargo build-sbf --manifest-path programs/safliq/Cargo.toml && cargo test -p safliq   # program: unit + LiteSVM
cd backend && go test ./...                                                         # pricing, settlement, keeper idempotency, cache
cd web && npx tsx --test lib/payout.test.ts                                         # shared payout vectors
```

- The program tests cover the cases in SPEC 8.7: full collateral, the NAV and per-market caps, quoter signature, tenor caps, write-once settlement, the payout formula, the Predict split and refunds, and subsidies drawing only on the rake.
- The payout and the Predict split use the same hand-computed vectors in Rust, Go and TypeScript (`vectors/`).
- The keeper tests check that a retry after a failed send settles without posting the price again.

## Repository

| Path | What |
| --- | --- |
| `programs/safliq` | Anchor program: vault, cover, Predict, settlement |
| `backend/coingecko` | The only CoinGecko client (rate limit, SQLite cache, provenance) |
| `backend/pricing` | The one pricing package: eligibility, tiers, state cells, premium, payout, used by live quotes and the validation alike |
| `backend/market` | Pool views, token-level settlement, Predict ranges, replay |
| `backend/keeper`, `backend/onchain` | Keeper loop and the Go program client |
| `backend/api`, `backend/cmd/api` | HTTP API |
| `backend/cmd/validate` | The one-shot Cover v2 validation |
| `backend/validated/` | Validation inputs (calibration and sample), byte-identical to the run |
| `web/` | Next.js app: Explore, Predict, Plan, Positions, Vault, Calibration |
| `scripts/` | Devnet staging (`stage.ts`) and the end-to-end Add LP + cover check (`e2e.ts`) |
| `deployments/` | Devnet addresses (186 markets) and the replay window |
| `vectors/` | Payout and Predict split vectors shared by Rust, Go and TypeScript |
| `deploy/` | Hosting: Vercel web + VPS API |
| `docs/` | `decisions.md` (every judgment call, dated), `progress.md` (what shipped and how it was checked), `DEPLOY.md` |
| `SPEC.md` | The full product and math spec |

## Built during the hackathon

Everything in this repo was built Dec 13–15, 2026. The Anchor program skeleton, Go service skeleton and web shell were reused from the same team's earlier project, **Parachute** (liquidation cover): vault shares, deposit and withdraw, the collateral lock, the LiteSVM harness and wallet wiring. The product, pricing, Predict, proportional cover, CoinGecko integration, validation and UI are new. Parachute's deployment was never touched; Safliq has its own program id.

| Day | What shipped |
| --- | --- |
| Dec 13 | CoinGecko client and cache, the pricing package, tiers, the one-shot Cover v2 validation, the spec |
| Dec 14 | Anchor program (Predict, proportional cover, vault, rake), devnet deploy and staging, API and keeper, first web app |
| Dec 15 | Full UI, new-token Predict, a devnet mirror for every unblocked pool, a click-through audit of every flow with real devnet transactions, hosting |

The day-by-day log, with what was run to check each step, is in `docs/progress.md`.

---

Data by [CoinGecko API](https://www.coingecko.com/en/api) (onchain DEX data by GeckoTerminal).
