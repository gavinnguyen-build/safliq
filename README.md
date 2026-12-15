# Safliq: Predict, LP and Cover on Meteora DLMM

Safliq is one place to trade around a Solana token's price, with three products feeding one vault:

- **Predict.** 15-minute parimutuel rounds on where a token closes, across 8 ranges. Majors (SOL, cbBTC, JUP) are priced in USD; **newly launched tokens** are predicted as **market cap**. Losing stakes go 80% to the winners (pro rata) and 20% to the cover vault. If nobody picked the winning range, every bet is refunded.
- **LP.** One-click Meteora DLMM liquidity: half the deposit is swapped into the token and a Spot position is opened around the price. This works on any pool that passes the owner check and the hard blocks, new meme pairs included: a pool without a devnet copy gets one on demand (**Enable on devnet**, about a minute).
- **Cover.** Optional proportional cover on that LP position. At expiry the vault pays a share `c` (1–30%, your choice) of the position's loss below the entry price. The tenor depends on the token's tier, and each tier's tenor was validated out of sample.

Every market number is mainnet data from the **CoinGecko onchain API**. Funds and transactions live on **Solana devnet** (test USDC, test tokens, team-created DLMM pools).

Built for the CoinGecko × Superteam hackathon (Long Tail track).

---

## Contents

- [Live on devnet](#live-on-devnet)
- [Screenshots](#screenshots)
- [How CoinGecko API is used](#how-coingecko-api-is-used)
- [How Solana is used](#how-solana-is-used)
- [How Safliq makes money](#how-safliq-makes-money)
- [Validation: how the cover tenors were chosen](#validation-how-the-cover-tenors-were-chosen)
- [Data principles](#data-principles)
- [Limits](#limits)
- [Test tokens](#test-tokens)
- [Demo mode (replay)](#demo-mode-replay)
- [Run it in 2 minutes](#run-it-in-2-minutes)
- [Repository](#repository)

---

## Live on devnet

**App: https://safliq.vercel.app** (Solana devnet; connect Phantom or Solflare set to devnet, then use the faucet for tUSDC).

| | Address |
| --- | --- |
| Program | [`a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs`](https://explorer.solana.com/address/a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs?cluster=devnet) |
| Vault state | [`8ftUSmauy7xhNew77UMsRcfDN3mkEHZ9x7WyHTKJkRoi`](https://explorer.solana.com/address/8ftUSmauy7xhNew77UMsRcfDN3mkEHZ9x7WyHTKJkRoi?cluster=devnet) |
| tUSDC mint | [`6ei1WkBQfJB4ipH6xY38oDagPK9o6yBGPeG4JksUZ43e`](https://explorer.solana.com/address/6ei1WkBQfJB4ipH6xY38oDagPK9o6yBGPeG4JksUZ43e?cluster=devnet) |
| Address lookup table | [`HTeq83A1ukSmj6kcdfuurb7Ee5gFZEq34yaSNvczXz8o`](https://explorer.solana.com/address/HTeq83A1ukSmj6kcdfuurb7Ee5gFZEq34yaSNvczXz8o?cluster=devnet) |
| BOT bettor (tagged in the UI) | [`EZJRGYs12uLDW8W4HtZ9tFKx5Wu5p9VQ9t7phmWRQWzE`](https://explorer.solana.com/address/EZJRGYs12uLDW8W4HtZ9tFKx5Wu5p9VQ9t7phmWRQWzE?cluster=devnet) |

Markets, pools and the treasury are in [`deployments/devnet.json`](deployments/devnet.json).

## Screenshots

| Explore: every Meteora pool, scored from CoinGecko onchain data | Plan: LP with proportional cover (replay market) |
| --- | --- |
| ![Explore](docs/screenshots/explore.jpg) | ![Plan with cover](docs/screenshots/plan-cover.jpg) |
| **Predict: 15-minute parimutuel rounds** | **Positions: settled covers, paid on the 15-minute TWAP** |
| ![Predict](docs/screenshots/predict.jpg) | ![Positions](docs/screenshots/positions.jpg) |

## How CoinGecko API is used

All market data comes from one rate-limited Go client (`backend/coingecko`) with a SQLite cache. Closed minute candles are cached forever, pool data for 60 s and token info for 10 min. The API key never leaves the backend. Every number the API returns carries `source` (the endpoint path) and `as_of`, and the UI shows them on hover.

| Number in Safliq | CoinGecko endpoint |
| --- | --- |
| Explore pool list (Meteora DLMM on Solana) | `/onchain/pools/megafilter?networks=solana&dexes=meteora`, plus `/onchain/networks/solana/trending_pools` for the Hot tab |
| TVL, 24h/6h/1h volume, quote reserve, net buy volume, pool age | `/onchain/networks/solana/pools/multi/{addresses}` and `/pools/{pool}` |
| Entry price P0 (15-minute TWAP), volatility, trend, 1h drop (Cover paused), sparkline | `/onchain/networks/solana/pools/{pool}/ohlcv/minute` (paged with `before_timestamp`) |
| Honeypot flag, mint and freeze authority, top-10 holder share | `/onchain/networks/solana/tokens/{mint}/info` |
| Token tier: Core = SOL + liquid staking tokens + top 200 by market cap | `/coins/markets?category=liquid-staking-tokens`, `/coins/markets` (top 200), `/coins/list?include_platform=true` (mint mapping), `/coins/{id}` (market-hours categories) |
| A token's reference pools (settlement source) | `/onchain/networks/solana/tokens/{mint}/pools` |
| **Cover settlement price** (15-minute TWAP at expiry) and the dead-token check | `/onchain/networks/solana/pools/{reference pool}/ohlcv/minute` |
| **Predict** P_ref, the 8 ranges (σ of 1-minute returns over 24h) and the settlement price (5-minute TWAP at close) | `/onchain/networks/solana/pools/{reference pool}/ohlcv/minute` |
| Live price on Positions and the on-chain `update_price` | `/onchain/simple/networks/solana/token_price/{mints}` |
| Validation sample (2,083 pools, 120,547 windows) | `/pools/multi`, `/ohlcv/minute`, `/tokens/{mint}/pools`, `/coins/markets` |

Not from CoinGecko: the DLMM base fee and bin step come from the mainnet `lb_pair` account, and the Token-2022 extensions come from the mint account. Both are read over read-only mainnet RPC. One cohort list of pool **addresses** for the validation sample comes from Meteora's pool list, because no free RPC serves `getProgramAccounts`. No number is read from that list, and each address is owner-checked over RPC.

**Settlement is never a single tick.** Cover settles on a 15-minute TWAP. A token counts as dead (full payout) only when it had no trade anywhere (its reference pools and the cover's own pool) for the 60 minutes before expiry. Emptying one pool never pays by itself. Predict settles on a 5-minute TWAP.

## How Solana is used

- **Program** (`programs/safliq`, Anchor 1.2, program id `a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs`):
  - *Vault:* underwriter vault with share tokens and a tUSDC faucet.
  - *Cover:* the proportional cover. It checks the quoter's signature, the tenor cap per tier, the 30% NAV lock cap, a per-market cap, the 16-point value curve and that the DLMM position exists. It also handles the write-once settlement price record and settles with `payout = coverage · (1e6 − v(P)) / 1e6` (u128, round down).
  - *Predict:* rounds, bets and the 80/20 split with refunds.
  - *Fees and rake:* 10% of each premium goes to a treasury account. The Predict rake is kept apart from underwriter capital, and subsidies draw only on the rake.
- **One Add LP flow** is two transactions, because one cannot hold it all:
  1. The DLMM swap (user signs, 1% min-out).
  2. A v0 transaction over an address lookup table: the 0.15% Safliq swap fee, the new Spot position, the liquidity and `buy_cover`. The user signs first. The backend re-checks freshness, the hard blocks, Cover paused and the price deviation, compares every `buy_cover` field with the quote, then co-signs as the quoter and sends.
- **Keeper** (Go, inside the API process), every 20 s:
  - pushes prices;
  - opens a Predict round on each 15-minute mark for eligible tokens;
  - posts settlement prices and settles rounds and covers (idempotent: the price record is write-once, and a retry after a failed send only settles);
  - runs the labeled BOT bettor.
- Payout math is the same in Rust (`math.rs`), Go (`pricing/cover.go`) and TypeScript (`web/lib/payout.ts`), all tested against `vectors/cover.json`.

## How Safliq makes money

1. **0.15% of LP swaps**, entry and exit, paid to the treasury in the Add LP transaction.
2. **10% of every cover premium** (the app fee, included in the premium), paid to the treasury by the program.
3. **20% of every Predict round's losing stakes** goes to the cover vault. This rake grows underwriter capital and can subsidize premiums. The program keeps it apart from principal and stops subsidies at zero.

## Validation: how the cover tenors were chosen

**v1 failed and was dropped.** It was a put spread with a fixed maximum loss X, priced from crash frequencies. On real out-of-sample data its loss ratio was far above 1.

**v2 is the proportional cover, with state cells.** The expected loss comes from historical windows in the same state (age bucket × volatility tercile × volume trend), times a 7-day experience factor k (0.8–3). Each tier and tenor was tested **once**:

- fit on outcomes known before Dec 6, tested on windows starting Dec 6–13;
- no change after seeing the result;
- a tenor passes when the loss ratio (payouts ÷ premiums before subsidy, at c = 30%) is ≤ 0.9 and no age bucket is above 1.0;
- each tier gets its longest passing tenor.

*Run 1 (pool-level dead rule) was superseded.* Emptied blue-chip pools were labeled dead and paid in full while the token kept trading. The rule was changed to token-level settlement and run once more.

*Run 2 is the result in force.* It used token-level settlement and 2,083 pools: 600 cohort pools, 1,539 created Nov 20 – Dec 10, and 18 Core pools. The full result is served by `GET /api/calibration` and shown on the Calibration page.

| Tier | 1h | 6h | 12h | 24h | Test pools | Cover tenor |
| --- | --- | --- | --- | --- | --- | --- |
| Core | 0.93 ✗ | 0.73 | 0.64 | **0.60** | 7 | **24h**, capped at $100 per market (fewer than 10 test pools) |
| Established | 1.96 ✗ | 1.37 ✗ | 0.94 ✗ | – | 4 | **No cover** (LP stays open) |
| Emerging | 0.57 | **0.47** | – | – | 16 | **6h** |
| New | **0.89** | – | – | – | 42 | **1h** |

The Calibration page shows every row, the age-bucket split and a predicted-vs-realized reliability plot by decile.

## Data principles

1. Every market number comes from the mainnet pool via CoinGecko: entry price, volatility, return distribution, holder data, settlement prices (cover and Predict), volume and TVL.
2. Pool and mint parameters come from mainnet accounts over read-only RPC.
3. Devnet is only for funds and transactions. A devnet pool's price is set to the mainnet price when it is created and is never synced afterwards. It is never used for pricing, settlement or IL.
4. Position value and IL on screen use the same model as the payout (the 16-point curve of the Spot allocation at the mainnet price).
5. Every number in the UI shows its source and fetch time. No number is invented: if an endpoint fails, the UI shows the error.

## Limits

- **Team vault seed.** The team seeds the devnet vault with 50,000 tUSDC and is its only underwriter at launch. The coverage ratio on the Vault page counts a bootstrap allowance in the first 7 days.
- **Team oracle key.** Settlement prices are posted by a team-held oracle key (the keeper). Every posted price records its CoinGecko source and window, and the Positions and Predict screens show them.
- **The exit fee is not enforceable outside the UI.** The 0.15% exit swap fee is charged by Safliq's withdraw transaction. The program cannot force it on a withdrawal built elsewhere.
- **BOT bets.** A team wallet (`EZJRGYs12uLDW8W4HtZ9tFKx5Wu5p9VQ9t7phmWRQWzE`, the vault's `bot` role) stakes 5 tUSDC on each of the two central ranges of every round so rounds have a counterparty. Its bets are flagged `bot = true` on chain and tagged **BOT** in the UI.
- **What the position check covers.** It only confirms that the DLMM position account still exists for the cover's owner and pool, not the liquidity inside it. The payout uses the static 16-point model of the plan-time allocation.
- **Short tenors, no renewal.** Tenors are 1h to 24h. Renewal is a new cover at a fresh quote; a position that is not renewed runs uncovered.
- **Small Core sample.** Core passed on only 7 test pools, so its coverage is capped at $100 per market.
- **Devnet pools.** They are team-created and thin, and their prices drift from mainnet because there is deliberately no price-sync bot. Swaps on them are for the transaction flow only.

## New tokens

- **Predict on new tokens.** Up to 6 young tokens have rounds at the same time, next to the majors. A token qualifies when it passes the hard blocks (honeypot flag, freeze authority, transfer fee, transfer hook, unreadable mint) and: market cap ≥ $500k (CoinGecko `market_cap_usd`, else `fdv_usd`), 24h volume ≥ $250k over its SOL/USDC/USDT pools, oldest pool between 1 hour and 7 days old. The keeper picks them every hour from the Explore scan by volume, and anyone can **Check a new token** by symbol or mint on the Predict page and add it while a slot is free. Each token is re-checked at every round open. The ranges are shown as market cap = price × the mainnet mint's supply at open; settlement is the same 5-minute TWAP of the reference pool from CoinGecko. A token whose mint authority is still set is flagged.
- **LP on new pairs.** Any Explore pool that passes the hard blocks can be enabled on devnet: the backend re-checks it, creates a test mint and a devnet DLMM pool at the mainnet price (CoinGecko), seeds it and registers the market (`POST /api/lp/enable`, `scripts/stage.ts`). Measured cost: 0.116 SOL of devnet SOL per pool; at most 12 on-demand pools. Cover on them follows the same per-quote rules as every pool (tier tenor, eligibility, Cover paused); below the cover floor, Add is LP only. Nobody trades the devnet copies, so the fees shown are expected fees from mainnet volume.

## Test tokens

| Devnet token | Mirrors (mainnet) | Mainnet pool the market follows | Tier | Cover | Predict |
| --- | --- | --- | --- | --- | --- |
| tSOL | SOL | `5rCf1DM8LjKTw4YqhnoLcngyZYeNnQqztScTogYHAS6` (SOL/USDC) | Core | 24h, max $100 | yes |
| tJUP | JUP | `C8Gr6AUuq9hEdSYJzoEpNcdjpojPZwqG5MtQbeouNNwg` (JUP/SOL) | Core | 24h, max $100 | yes |
| tcbBTC | cbBTC | `7ubS3GccjhQY99AYNKXjNJqnXjaokEdfdV915xnCb96r` (cbBTC/USDC) | Core | 24h, max $100 | yes |
| tTWO | TWO | `cC5kYKLWpD1nmCwvb8YGtZjqNuyAbe58b8HeuZiAuJV` (TWO/SOL) | Emerging at staging | 6h | no |
| tcNFTs | cNFTs (REPLAY) | `H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj` | replay demo | 10 min | no |
| tBROK | BROK (on demand) | `APARbQkbrwWGKiihLvJeepgWddVAe9ZFjCt1deXwpZsE` (BROK/SOL) | New | per quote, 1h | yes (new token) |

On-demand pools are listed in `scripts/markets.dynamic.json`.

Addresses of the devnet mints, pools, markets and lookup table are in `deployments/<cluster>.json`. The tier shown in the app is computed live from mainnet data; the on-chain tier only caps the tenor.

## Demo mode (replay)

So a 3-minute video can show a payout, `DEMO_MODE=true` enables one flagged replay market with a 10-minute term (the program accepts 600 s only on that market).

- **What it plays.** Its price feed is a recorded window of **real CoinGecko minute candles** from a mainnet pool that crashed: cNFTs/SOL `H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj`, 2026-09-29 22:19 to 2026-09-30 00:45 UTC. It plays back in real time from 23:19 after `POST /api/demo/replay`. Check the window on [GeckoTerminal](https://www.geckoterminal.com/solana/pools/H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj) or with `/onchain/networks/solana/pools/H3ET4XxhUYyYyxPnuEWqrwfLTDYbUAGL6YC1YdsHXtQj/ohlcv/minute`.
- **Same rules as live.** Entry, live and settlement prices all come from the replayed series with the same TWAP rules. Cover paused triggers as the real drop starts.
- **No edited prices.** No price is ever edited by hand.
- **Labeled.** The UI shows a **REPLAY** banner with the pool and time range on every related screen. Every other market is live.

The window is in `deployments/replay.json`.

## Run it in 2 minutes

No setup needed to try it: **https://safliq.vercel.app** runs the same code against the deployed devnet program.

To run it yourself: Go 1.27, Node 20+, a CoinGecko Pro API key (Analyst plan), a Solana wallet on devnet (Phantom or Solflare).

```bash
# 1. Backend (API + keeper)
cd backend
cp .env.example .env            # set COINGECKO_API_KEY; keypair paths for ORACLE/QUOTER/BOT
mkdir -p data && cp validated/calibration_v3.json data/ && gunzip -c validated/sample_v3.json.gz > data/sample_v3.json   # validated cover model inputs
set -a && . ./.env && set +a
go run ./cmd/api                # http://127.0.0.1:8080, keeper starts when the deployment and keys are present

# 2. Web
cd ../web
echo "NEXT_PUBLIC_API_URL=http://127.0.0.1:8080" > .env.local
echo "NEXT_PUBLIC_RPC_URL=https://api.devnet.solana.com,https://api.devnet.sonic.game" >> .env.local   # used in turn on 429
npm install && npm run dev      # http://localhost:3000
```

Then:

1. Connect a devnet wallet and press **tUSDC +** (faucet).
2. **Explore → any Protectable pool → Add** (with or without cover). Every unblocked pool already has a devnet mirror; a pool that appears later gets one from **Enable on devnet**.
3. **Predict:** pick a range and bet, or **Check a new token** by symbol or mint.
4. **Positions:** watch the live payout estimate.
5. **Vault:** deposit as an underwriter.
6. **Calibration:** see why each tier has its tenor.

Rebuild everything from scratch (program, devnet staging) with the exact commands in `docs/DEPLOY.md`. Tests:

```bash
cargo test -p safliq                 # program: unit + LiteSVM (all SPEC 8.7 cases)
cd backend && go test ./...          # pricing, settlement, keeper idempotency, cache
cd web && npx tsx --test lib/payout.test.ts   # shared payout vectors
```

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
| `web/` | Next.js app: Explore, Predict, Plan, Positions, Vault, Calibration |
| `scripts/` | Devnet staging (`stage.ts`) and the end-to-end Add LP + cover check (`e2e.ts`) |
| `deployments/` | Addresses written by the scripts; the replay window |
| `vectors/` | Payout and Predict split vectors shared by Rust, Go and TypeScript |
| `docs/` | Decisions log, progress log, deploy guide |

The program, keeper and web code started from the same team's earlier project, **Parachute** (liquidation cover). The code was reused; the product, pricing and program logic are new. Parachute's deployment was never touched.

---

Market data: [CoinGecko API](https://www.coingecko.com/en/api) (onchain DEX data by GeckoTerminal). Data provided by CoinGecko.
