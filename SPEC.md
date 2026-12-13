# Safliq: build spec

Submission deadline: 23:59 UTC, Dec 15, 2026 · Track: Trading & Financial Markets, Long Tail hackathon (CoinGecko)

## 1. Product in one sentence

A user deposits USDC, clicks once to LP into a Meteora DLMM pool of a long-tail token, and knows in advance the **maximum loss, X% of capital, over the term**. Loss beyond X is paid by an underwriter vault. The price of that protection is computed from CoinGecko onchain data, and the app shows a "net APR after cover" for every pool.

Three roles:

- **LP:** deposits USDC, picks a deductible X (20/30/40%), signs once.
- **Underwriter:** deposits USDC into the vault, receives shares, earns premiums, bears payouts.
- **Keeper (run by the team):** pushes CoinGecko prices onchain and settles covers.

## 2. Design decisions

| Area | Decision |
| --- | --- |
| Payout | Linear put spread equal to the position's loss beyond the deductible X |
| Source of payouts | Underwriter vault. **100% of the maximum payout is locked at purchase**, so payouts are never pro-rated |
| Caps | At most 30% of NAV locked in total, at most 10% of NAV per market |
| Pricing | Mean empirical payout over historical windows, plus a rug surcharge, times a safety margin. Computed offchain |
| Settlement price | 15-minute TWAP of the mainnet pool at expiry |
| Early withdrawal | The cover becomes void, no premium refund |
| Rug and dead pools | A pool that dies or loses 90% of TVL settles at price 0 and pays full cover |
| Unsellable tokens | Freeze authority, honeypot, transfer fees and transfer hooks are hard-blocked: no cover, no LP |
| Entry protection | Backend refuses to cosign if the price is off its TWAP, the quote is stale, or min-out is too loose |
| Quote authorization | The backend is a required signer of the transaction |
| Devnet pool | Used for transaction execution only. No price-sync bot |
| Codebase | Starts from the Parachute code (program, keeper, web) |

## 3. Data principles

1. **Every market number comes from the mainnet pool via CoinGecko**: entry price, volatility, return distribution, holder data, settlement price, volume, TVL.
2. **Pool and mint parameters come from mainnet accounts over read-only Solana RPC**: the DLMM pool's base fee and bin step (its `lb_pair` account), and each token's mint and freeze authority and Token-2022 extensions (its mint account). CoinGecko does not return the pool fee, and its authority fields are null for some tokens. No other third-party API (including Meteora's) is used for any number.
3. **Devnet is only for funds and transactions**: tUSDC, test tokens, team-created DLMM pools, the vault. A devnet pool's price is set to the mainnet price at creation and is not synced afterwards.
4. Position value and IL on screen are computed with the model in section 5 using the mainnet price, so they match the payout. The README states this.
5. Every number in the UI shows its source: CoinGecko endpoint or RPC account, and fetch time.

## 4. User flow

1. **Explore.** A grid of about 30 Meteora DLMM pools on Solana mainnet (trending and new). Each card shows a 24h price sparkline, what $1,000 earns per day after cover at X = 30%, and risk flags. Filter tabs: All, Protectable, Not worth LPing, Blocked, and Hot (fire icon, section 6.10), with search on the same row. Pools with negative net APR are labeled "Not worth LPing". The 3 to 5 pools that have a devnet replica show an "Add LP" button.
2. **Plan.** The user enters a USDC amount, drags X, and picks a holding period H (1, 7 or 30 days, default 7). Cover is bought 24h at a time (10 minutes in demo mode only). The app shows the range, bin count, expected LP fees, loss if the token drops 20/40/60% (with and without cover), K1, K2, maximum payout C, premium, app fee, entry cost (6.6), and net APR after cover. Blocked tokens (6.1) show the reason instead of a plan.
3. **Add LP, one signature.** One v0 transaction: swap part of the tUSDC into the token through the DLMM pool, open the position, `buy_cover`.
4. **Position.** Fees earned, model value, mainnet price against K1 and K2, time remaining, risk alerts (REST polling every 30 seconds). A **Renew cover** button buys the next 24h at a fresh quote with one signature; an unrenewed position simply runs uncovered after expiry.
5. **Withdraw.** Close the position and swap back to tUSDC. Withdrawing before expiry voids the cover at settlement; the UI must warn before signing.
6. **Settlement.** The keeper posts the settlement price and calls `settle_cover`. The payout goes straight to the user's wallet, with no claim step.
7. **Vault.** Underwriters deposit and withdraw tUSDC. Health panel: NAV, locked, free, premiums collected, payouts made, share price.
8. **Calibration.** Predicted versus realized on historical data (section 6.8).

## 5. Position model and payout

### 5.1 Position value

A static DLMM position consists of bins `i`, each with price `p_i`, initial token amount `x_i` and initial USDC amount `y_i` (taken from the allocation the Meteora SDK computes for the Spot strategy). Ignoring fees earned, the value at price `P` is:

```
V(P) = Σ_{p_i > P} (x_i + y_i / p_i) · P  +  Σ_{p_i ≤ P} (y_i + x_i · p_i)
```

- `P0`: entry price (15-minute mainnet TWAP when the plan is made). `V0 = V(P0)`.
- `L`: lower edge of the range. For `P ≤ L` the whole position is in the token, so `V(P) = Q · P` with `Q = Σ (x_i + y_i / p_i)`. This segment is linear in P.
- `Loss(P) = V0 − V(P)`.

### 5.2 Cover contract

- `X`: deductible, as a fraction of V0. Constraint: `X ≥ Loss(L) / V0`, so the point where the payout starts lies below the range and the linear payout is exact. The UI clamps the slider to this constraint.
- `K1`: the price at which `Loss(K1) = X · V0`. Since `K1 ≤ L`: `K1 = (1 − X) · V0 / Q`.
- `K2`: cover floor, default `K2 = 0.2 · P0` (token down 80%). No additional payout below K2.
- `C = Q · (K1 − K2)`: maximum payout, fully locked in the vault at purchase.

```
Payout(P) = C · clamp((K1 − P) / (K1 − K2), 0, 1)
```

**Promise to the user:** if the settlement price is at or above K2, the position's loss (excluding LP fees earned) does not exceed `X · V0`, plus the premium paid. Condition: the position is held unchanged until expiry.

### 5.3 Settlement price

`P_settle` is the 15-minute TWAP of the mainnet pool ending at `expiry_ts`: the mean close of the last 15 one-minute candles from the CoinGecko OHLCV endpoint. Expiries sit on a 300-second grid (`expiry_ts % 300 == 0`) so that many covers share one settlement price record.

### 5.4 Dead-pool rule

A pool is **dead at expiry** when its TVL at expiry is below 10% of the highest TVL the keeper recorded for that pool in the 24 hours before expiry (the keeper snapshots TVL of every enabled market every 5 minutes).

Inactivity alone never makes a pool dead: quiet but healthy pools go minutes without a trade. If the pool has no trade in the 15 minutes before expiry and is not dead, `P_settle` is the close of its last traded candle.

If the pool is dead, `P_settle = 0` and the cover pays the full `C`. This is the rug cover: a pulled pool pays out even when the last traded price still looks high.

The keeper records the evidence for every dead-pool settlement (peak TVL, TVL at expiry, snapshot times, endpoint paths) and the API exposes it next to the cover.

**Historical label (backtest only).** CoinGecko has no TVL history, so a historical window counts as ending dead when the pool has **no trade at all in the 24 hours after the window ends**. Looking ahead is allowed in the backtest because the label is only used to price past windows. A pool that is merely quiet still trades within a day; a rugged pool does not.

## 6. Pricing

Everything lives in the Go package `pricing`. **The same function is used for live quotes and for the backtest.**

### 6.1 Eligibility for cover

A pool must meet all of: TVL ≥ $50k, 24h volume ≥ $100k, pool age ≥ 6 hours, at least 6 hours of minute candles, and a token that trades around the clock. Tokenized stocks and other assets with market hours are out of scope for cover, since their pools go quiet whenever the market is closed. Pools that fail still appear in the list, labeled "Cover unavailable" with the reason.

- **DLMM only.** CoinGecko's `meteora` DEX id also lists other Meteora pool types. A pool is kept only if its mainnet `lb_pair` account is owned by the DLMM program (`LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo`) and carries the `LbPair` discriminator; other pools are dropped from the list.
- **Market hours.** A token has market hours when its CoinGecko coin (`/coins/{id}`, from token info `coingecko_coin_id`) lists a category among: Tokenized Stocks, Tokenized ETFs, Tokenized ETPs, Tokenized Commodity ETPs, Tokenized Closed-End Funds, Tokenized Commodities, Tokenized Gold, Tokenized Silver. A token with no `coingecko_coin_id` counts as trading around the clock.
- **Unbiased history.** An age bucket is priced only when its cohort comes from the survivorship-free sample (6.2). A pool whose age bucket has no such cohort is labeled "Cover unavailable: insufficient unbiased history".

**Hard blocks.** These risks make a token unsellable regardless of its chart price, so a price-based payout cannot fix them. A token that hits any of them gets no cover **and no Add LP button**:

| Block | Source |
| --- | --- |
| Freeze authority set | mint account read over Solana RPC (mainnet, read only) |
| `is_honeypot` is "yes" | token info. CoinGecko returns "unknown" for every Solana token checked, so "unknown" is **not** a block; the mint-account checks in this table cover the Solana sell-blocking mechanisms |
| Token-2022 transfer fee extension present | mint account read over Solana RPC (mainnet, read only) |
| Token-2022 transfer hook present | mint account read over Solana RPC (mainnet, read only) |

Blocked tokens stay in the list labeled "Blocked" with the reason and source.

### 6.2 Fair premium

For term T, take historical windows starting at `t` (15-minute step):

```
r_w   = 0                               if the window ends dead (historical label, 5.4)
r_w   = TWAP15(t + T) / TWAP15(t)       otherwise
fair  = mean_w [ Payout(P0 · r_w) ]
```

Dead pools in the cohort sample are what price the rug cover, so excluding them would underprice it. Pool age is already priced here through the cohort buckets.

Two sets of windows:

- **own:** from the pool itself.
- **cohort:** from pools in the same age bucket (<1 day, 1–3 days, 3–14 days, >14 days), **including dead pools**. (A TVL bucket was dropped: CoinGecko has no TVL history, so a historical window's TVL is unknown.)

**Survivorship-free sample.** The cohort is never "pools alive today". CoinGecko's `megafilter` drops pools from its list as they age (checked 2026-12-13: about 65 Meteora pools per creation day at 0–5 days old, 1–12 per day at 30–90 days), so the sample comes from the full on-chain list of DLMM `lb_pair` accounts (`getProgramAccounts`, read only, cached to disk), with `pool_created_at` from `/pools/multi`. Sample at least 300 pools created 30–90 days ago, whatever their state today, and use each one's full history from creation.

**Eligibility at window start.** A window counts only if the pool met, at its start `t` and using data before `t` only: pool age ≥ 6 hours, at least 6 hours of minute candles, and trailing 24h volume ≥ $100k. The TVL rule is applied to live quotes only, since historical TVL is not available.

```
w     = min(1, n_own / 2000) · 0.5
fair  = w · fair_own + (1 − w) · fair_cohort
```

### 6.3 Rug surcharge R (per day, additive, capped at 2%)

The fair premium already includes every dead pool in the cohort, so the surcharge only prices token risks that history for this pool's cohort cannot see. Pool age is not a surcharge: it is the cohort bucket.

**Values come from data.** Each flag's R is its uplift on the backtest training split (6.8): the crash-or-dead payout rate of flagged windows minus that of unflagged windows in the same cohort bucket, floored at 0. A flag that cannot be observed historically gets R = 0 and is shown as a warning only. Mint authority and holder concentration are current-state fields with no history; 1h net selling is measured against TVL, which has no history either. The values the table starts from are recorded in `pricing/params.go` with their source.

| Flag | Source | R |
| --- | --- | --- |
| Mint authority still set | mint account (RPC) | +0.5% |
| Top 10 wallets > 50% (> 70%) | token info `holders.distribution_percentage.top_10` | +0.5% (+1%) |
| 1h net selling > 5% of TVL | trades | +0.5% |

A null holder field counts as the flag being on. R scales with `T / 24h`.

### 6.4 Premium

```
premium = max( (fair + R · C) · (1 + m),  $0.10 )      m = 0.20
```

The app fee is a cut of the premium, using Parachute's existing per-wallet tiers (10% / 7.5% / 5% by cumulative cover bought). The rest goes to the vault.

The floor only covers the transaction cost of writing a cover; it is a fixed amount, not a share of C.

The constants in 6.2 to 6.4 are starting values. Retune them only on the training split of the backtest (6.8), never against the G0 result, and record them in `pricing/params.go`.

### 6.5 APR

```
vol_h     = mean hourly volume over the last 6 hours
decay     = clamp(vol_h / mean hourly volume over 24h, 0.25, 1)
in_range  = share of time the price stayed inside the range, averaged over historical windows
fee_T     = vol_h · decay · T_hours · fee_rate · V0 / (TVL + V0) · in_range
fee_APR   = fee_T / V0 · 365 / T_days
net_APR_after_cover = fee_APR − premium / V0 · 365 / T_days − entry_cost / V0 · 365 / H_days
```

`H` is the **holding period**: how long the user plans to keep the LP position. Cover is bought for one day at a time (`T` = 24h) and renewed daily from the Positions screen with one signature, but the swap in and out happens once per position, so entry cost is spread over `H`, not over `T`. The Plan screen offers H = 1, 7 or 30 days, default 7, and every APR on Explore assumes H = 7 days.

The "headline APR" is shown alongside for comparison: `volume_24h · fee_rate / TVL · 365`.

### 6.6 Entry cost

Shown on the Plan screen and subtracted from the expected return:

```
swap_amount   = USDC swapped into the token (from the plan)
impact_in     = swap_amount / (reserve_quote_usd + swap_amount)        constant-product estimate
impact_out    = expected token value at exit / (reserve_quote_usd + exit value)
entry_cost    = swap_amount · (fee_rate + impact_in) + exit_value · (fee_rate + impact_out)
```

`reserve_quote_usd` is the quote-side reserve of the **mainnet** pool from pool info. The devnet pool is never used for this, because its depth is set by the team. `fee_rate` is the pool's base fee from its `lb_pair` account. `net_APR_after_cover` subtracts `entry_cost / V0 · 365 / H_days` (6.5).

### 6.7 Entry protection

Checked by the backend before it cosigns in `/api/submit`. If any check fails, the backend refuses and the UI asks the user to re-quote.

1. **Price deviation:** current mainnet pool price is within 3% of the 15-minute TWAP. Blocks entries in the middle of a pump or a dump.
2. **Quote freshness:** quote is under 60 seconds old and the mainnet price moved less than 1.5% since it was issued.
3. **Hard blocks** from 6.1 re-checked against fresh token info.
4. **Min-out:** the swap instruction in the transaction carries a minimum output equal to the quoted amount minus 1% slippage. The backend rejects a transaction whose min-out is looser than that.

### 6.8 Calibration

Command `cmd/backtest`, on the survivorship-free sample (6.2), split by time: windows starting in the first 70% of the sample's time span fit parameters (the rug uplifts of 6.3), windows in the last 30% test them. A test window is priced with the same `pricing.Price` call as a live quote, using only the pool's own windows that were fully labeled before its start and the training-split cohort. Results are written as JSON for the web app:

1. **Reliability:** bucket quotes by predicted probability of a payout and compare with the realized frequency.
2. **Loss ratio:** total payouts / total premiums, per cohort. Target 0.6 to 0.9.
3. **Underwriter NAV curve** simulated on the test set.
4. Number of pools, number of windows, number of dead pools in the sample.

**M2 pass condition (before M3):** loss ratio on the test split within 0.6–0.9 overall, and no age bucket above 1.0. If it fails, take the fallback (6.9). Never tune against the test split.

### 6.9 Gate G0 (do this first)

`cmd/gate`: fetch about 30 trending and new pools and print a table of fee APR, premium, and net APR after cover at X = 20/30/40%.

- **Pass:** at least 20% of eligible pools have a positive net APR after cover at one or more values of X. Continue.
- **Fail:** try K2 = 0.3 · P0 and T = 12h. If it still fails, switch to the fallback (below).

**First G0 run (Dec 13): failed.** It exposed four defects in this spec, now fixed: (1) "unknown" honeypot treated as a block; (2) inactivity counted as death, which flagged quiet pools and tokenized stocks; (3) a rug surcharge and a proportional floor that double-counted risk already in the cohort history; (4) entry cost annualized over the 1-day cover term instead of the holding period. The rerun (same day, fixed spec) passed: 4 of 14 eligible pools (29%) had positive net APR after cover. Under the 24h-no-trade label, the share of cohort windows ending dead was **15.6% / 9.6% / 11.0% / 0%** for the <1d / 1–3d / 3–14d / >14d buckets. **Caveat (survivorship):** that cohort came from pools CoinGecko still lists, which drops pools as they age, and old pools contributed only their last 7 days; the 0% for >14d is a survivor artefact, not a measured rate. M2 rebuilds the cohort from the full on-chain pool list (6.2).

**One rerun only.** Rerun G0 once with the fixed spec and report the cost breakdown per pool (fair premium, surcharge, margin, entry cost, each as APR). Do not change any constant between seeing the rerun and reporting it. If the rerun fails, take the fallback. No further tuning against G0.

**Fallback: Safliq Lens.** Drop the vault, the cover and the program. Keep Explore, pricing, Calibration and the one-click LP on devnet. The premium becomes the **expected crash cost** of the position, shown as "Crash-adjusted APR" = fee APR − fair (no margin, no surcharge floor) − entry cost. Every screen still shows risk-adjusted numbers from CoinGecko data; nothing is insured. Spec sections 8, 11 (vault parts) and 12 drop out.

### 6.10 Hot pools

A heat score (0–100) finds pools where LP fees are accelerating right now. It powers the **Hot** filter tab on Explore (fire icon, after Blocked). It is a filter, not a badge: cards carry no Hot tag. It never changes the premium or the eligibility rules.

| Signal | Formula | Source |
| --- | --- | --- |
| Volume acceleration | `volume_h1 / (volume_h24 / 24)` | pool info |
| Fee yield now | `volume_h1 · fee_rate / TVL` | pool info |
| Buyer momentum | `unique_buyers_h1 / (unique_buyers_h24 / 24)` | pool info |
| Net buy pressure | `(buy_volume − sell_volume) / volume`, last hour | trades |
| Trending | rank in the trending list, 0 if absent | trending pools |

```
heat = 100 · Σ_k w_k · pct_rank_k
```

`pct_rank_k` is the pool's percentile on signal k among all pools in the current list. Starting weights: acceleration 0.35, fee yield 0.30, buyers 0.15, net buy 0.10, trending 0.10. (Liquidity inflow was dropped: the liquidity events endpoint returns 400 for these pools.) A pool is **Hot** when `heat ≥ 70` and its volume acceleration is at least 2.

Rules:

- The Hot tab lists every pool that meets the Hot rule, blocked and "not worth LPing" ones included, each keeping its own status label. Hot never hides a block or a negative net APR.
- The Hot tab sorts by heat, highest first. Recomputed every 60 seconds from cached data.
- An empty Hot tab shows "No pool is hot right now" rather than lowering the threshold.
- The backtest records heat at every window, so Calibration can show whether hot pools carried higher realized crash rates.

## 7. CoinGecko data

Base: `https://pro-api.coingecko.com/api/v3`, header `x-cg-pro-api-key`. The key lives in the backend only.

| Used for | Endpoint | Notes |
| --- | --- | --- |
| Pool list (Explore) | `/onchain/pools/megafilter?networks=solana&dexes=meteora&sort=h24_volume_usd_desc`, up to 300 pools (20 per page), plus `/onchain/networks/solana/trending_pools` for the trending rank | `new_pools` returns no Meteora DLMM pools. Every pool then passes the `lb_pair` owner check (6.1) |
| Pool data, batched | `/onchain/networks/solana/pools/multi/{addresses}` | Up to 50 addresses per call (Analyst plan), `include_volume_breakdown`, `include_composition` |
| Token data, batched | `/onchain/networks/solana/tokens/multi/{addresses}` | Up to 50 per call; has `coingecko_coin_id` but not holders, authorities or `is_honeypot` (those are on token info only) |
| Coin categories (market hours) | `/coins/{id}` with tickers and market data off | Cached 6 hours |
| Cohort sample, including dead pools | `/onchain/pools/megafilter` | Filter by network, DEX, pool age |
| Pool info | `/onchain/networks/solana/pools/{pool}` | TVL, volume, age, transactions |
| Candles | `/onchain/networks/solana/pools/{pool}/ohlcv/{minute\|hour}` | `limit` ≤ 1000, at most a 6-month range per call, page back with `before_timestamp` (inclusive). Fetched only for eligible pools |
| Trades | `/onchain/networks/solana/pools/{pool}/trades` | Last 300 trades by default; `trading_period` (1d/7d/30d), `cursor` and `per_page` ≤ 300 need the Analyst plan; `/trades/range` takes `from`/`to` at most 30 days apart |
| Token info | `/onchain/networks/solana/tokens/{mint}/info` | `mint_authority`, `freeze_authority`, `is_honeypot`, `gt_score`, `holders` |
| Live price | `/onchain/simple/networks/solana/token_price/{mints}` | For the Position screen and `update_price` |

**Read-only mainnet RPC** (not CoinGecko): the DLMM `lb_pair` account for base fee and bin step, and each mint account for mint authority, freeze authority and Token-2022 extensions, batched with `getMultipleAccounts` (up to 100 accounts per call) and cached for 10 minutes. The cohort's pool list comes from `getProgramAccounts` on the DLMM program, filtered to `lb_pair` accounts (discriminator `memcmp` at offset 0 and `dataSize`) with `dataSlice` length 0 so only pubkeys return; it is cached to disk and fetched once. It needs an RPC with indexed requests (`MAINNET_RPC_URL`); the free PublicNode endpoint refuses it.

*Fallback (user decision 2026-12-13).* No free endpoint serves it: PublicNode answers "Indexed requests require a personal token" and the public Solana Tracker endpoint (`rpc-mainnet.solanatracker.io`) answers HTTP 401 "API key is required". The address list then comes from Meteora's pool list, `GET https://dlmm.datapi.meteora.ag/pools?page=N&page_size=1000&sort_by=pool_created_at:asc`, used for **addresses only** (the one exception to CLAUDE.md invariant 4). Checked before use: it is not survivor-only. It lists zero-TVL, zero-volume pools, and every dead pool tried from the megafilter sample (8 of 8, TVL 0 and 24 h volume 0) appears in it. Sorting by creation time gives a stable paging order. On 2026-12-13 it held 138,910 pools (139 pages), fetched once with backoff and cached to `data/meteora_pool_list.json`. Creation time still comes from CoinGecko `/pools/multi`, and every sampled address is owner-checked as a DLMM `lb_pair` over RPC. If this list also fails, the megafilter sample prices only the <1d / 1–3d / 3–14d buckets, and >14d pools are "Cover unavailable: insufficient unbiased history".

**Refresh policy (user decision 2026-12-13):**
- Explore universe (about 285 pools): rescanned every 5 minutes.
- Plan quote: `GET /api/quote/{addr}` fetches that pool on request and refuses to quote from any CoinGecko number older than 60 seconds (needed for 6.7).
- Enabled devnet markets (3–5): every 60 seconds, for the keeper.
- Settlement: candles fetched at expiry, on demand.
- Token info: every 10 minutes. Closed candles: never refetched.

The server runs from deploy through Dec 22 (judging). It counts CoinGecko calls per UTC day in `data/coingecko_usage.json`, shown under `/api/scan`, and logs a warning when the projected monthly use passes 400k. `cmd/scan` logs the number of CoinGecko calls and wall time for a cold scan and a warm refresh.

*Measured 2026-12-13 (300-pool universe, 285 DLMM after the owner check): cold scan on an empty cache 994 CoinGecko calls, 47 RPC calls, 2 min 53 s; warm refresh 66 CoinGecko calls, 2 RPC calls, 20 s. The rate limit (500/min) is never near. The monthly quota is: a 60 s refresh running all day is about 74k calls/day, against the Analyst plan's 500k/month (about 16.7k/day).*

SQLite cache: closed minute candles are stored forever, pool data for 60 seconds, token info for 10 minutes. Rate limiting sits in a single client.

## 8. Program (starting from Parachute)

Copy `programs/parachute` into the new repo, rename the crate to `safliq`, and **generate a new program ID**. Do not share a deployment with Parachute.

### 8.1 Keep

Vault and LP shares (`deposit`, `withdraw`), collateral lock at purchase, the 30% NAV lock cap, per-wallet platform fee tiers, the LiteSVM test harness.

### 8.2 Remove

Onchain pricing (reflection principle), touch logic, `expire_cover` (merged into `settle_cover`), the long/short parameter.

### 8.3 Accounts

| Account | PDA seeds | New or changed fields |
| --- | --- | --- |
| `Vault` | unchanged | add `quoter: Pubkey`, `per_market_cap_bps: u16` (1000) |
| `Market` (new) | `["market", mainnet_pool]` | `mainnet_pool`, `lb_pair` (devnet), `token_mint`, `last_price: u64`, `last_price_ts: i64`, `locked: u64`, `enabled: bool` |
| `SettlementPrice` (new) | `["settle", market, expiry_ts]` | `price: u64`, `posted_at: i64` |
| `Cover` | keep the existing seed scheme | `owner`, `market`, `position`, `entry_price`, `k1`, `k2`, `coverage`, `premium`, `expiry_ts`, `status`, `payout` |

`status`: `Active`, `Paid`, `Expired`, `Void`. Prices: `u64`, USD per whole token, scaled by `PRICE_SCALE = 1e12`. Money: tUSDC with 6 decimals. Multiply and divide in `u128`, round down.

### 8.4 Instructions

| Instruction | Signer | What it does |
| --- | --- | --- |
| `initialize` | admin | As before, plus `quoter` and `per_market_cap_bps` |
| `deposit`, `withdraw` | underwriter | As before. Only unlocked funds can be withdrawn |
| `init_market` | admin | Creates a `Market` |
| `update_price` | oracle | Writes `last_price` for one market (display only) |
| `buy_cover` | user + quoter | See 8.5 |
| `post_settlement_price` | oracle | Creates a `SettlementPrice`, only when `now ≥ expiry_ts`, write-once. `price = 0` is valid and marks a dead pool (5.4) |
| `settle_cover` | anyone | See 8.6 |

### 8.5 `buy_cover(entry_price, k1, k2, coverage, premium, expiry_ts)`

Checks, in order:

1. `quoter` signed and matches `vault.quoter`.
2. `market.enabled`.
3. `0 < k2 < k1 < entry_price`.
4. `expiry_ts % 300 == 0` and `now + 300 ≤ expiry_ts ≤ now + 86,400 + 300`.
5. The `position` account: owned by the DLMM program, its `lb_pair` field matches `market.lb_pair`, its `owner` field matches the user.
6. `vault.locked + coverage ≤ 30% of NAV` and `market.locked + coverage ≤ per_market_cap_bps · NAV`.

Then: transfer the premium from the user (platform fee to the treasury, the rest to the vault), increase `vault.locked` and `market.locked`, create the `Cover` with `status = Active`.

### 8.6 `settle_cover`

Preconditions: `status == Active`, and the `SettlementPrice` for `(market, expiry_ts)` exists.

1. Re-check the `position` account as in step 5 of 8.5. If it fails or the account is closed: `status = Void`, `payout = 0`.
2. Otherwise: `payout = coverage · clamp(k1 − price, 0, k1 − k2) / (k1 − k2)`.
3. Transfer `payout` to the token account of `cover.owner`, decrease `locked` by exactly `coverage`, set `Paid` if `payout > 0`, otherwise `Expired`.

### 8.7 Required tests (LiteSVM)

- Payout at 6 prices: above K1, exactly K1, in between, exactly K2, below K2, and 0 (dead pool pays full `coverage`).
- `buy_cover` fails when the total cap or the market cap would be exceeded.
- `buy_cover` fails without the quoter signature.
- Settling before expiry fails; settling twice fails.
- A closed position results in `Void` and the locked funds return to the vault.
- After every scenario: `vault.locked` equals the sum of `coverage` over `Active` covers, and the vault token account balance is at least `locked`.

### 8.8 Known limitations (state these in the README)

- The oracle is a team-held key.
- The position check only confirms the account still exists, not the liquidity inside it. Reading liquidity shares is a stretch item.
- The payout uses a static-position model with the allocation from plan time.

## 9. Backend (Go, starting from Parachute)

Keep the service skeleton, keeper, and health API. Replace the Pyth price source with CoinGecko.

**Packages:** `coingecko` (client, cache, rate limiting), `pricing` (sections 5 and 6), `keeper`, `api`, `cmd/gate`, `cmd/backtest`.

**Keeper:**

- Every 30 seconds: `update_price` for enabled markets.
- Every 5 minutes: snapshot TVL of every enabled market into SQLite (input to the dead-pool rule).
- At each 300-second grid point where `Active` covers expire: wait 90 seconds for the candle to close, apply the dead-pool rule (5.4), otherwise compute the 15-minute TWAP, `post_settlement_price`, then `settle_cover` for each cover. Store the dead-pool evidence.
- Retry on failure; every operation is idempotent.

**API:**

| Route | Returns |
| --- | --- |
| `GET /api/pools` | Pool list with headline APR, fee APR, daily premium, net APR after cover, risk score, flags, heat score and its signals, `devnet_enabled` |
| `GET /api/pools/{pool}` | Detail, each component of the premium, the source of every number |
| `POST /api/plan` | In: `pool`, `amount`, `deductible`, `tenor`. Out: range, bins, swap amount, −20/−40/−60% scenarios, `entry_price`, `k1`, `k2`, `coverage`, `premium`, `expiry_ts`, `entry_cost`, `min_out`, `quote_id` (valid for 60 seconds). Returns the block reason instead for blocked tokens |
| `POST /api/submit` | In: `quote_id`, the transaction signed by the user. The backend runs the entry protection checks (6.7), checks that the `buy_cover` instruction matches the quote field by field and that the swap min-out is at least `min_out`, then signs with the quoter key and sends it |
| `GET /api/positions?owner=` | The wallet's positions and covers |
| `GET /api/vault` | Vault health |
| `GET /api/calibration` | Backtest results |
| `POST /api/demo/replay` | Replay market only, see section 12 |

Every number returned carries `source` (endpoint path) and `as_of`.

## 10. Web (Next.js, starting from Parachute)

| Parachute page | Becomes | Main changes |
| --- | --- | --- |
| Market | **Explore** | Pool cards (sparkline, $1,000 earns per day, flags), filter tabs All / Protectable / Not worth LPing / Blocked / Hot, search |
| Protect | **Plan** | Amount form, X slider, loss-versus-price chart with and without cover, Add LP button |
| Covers | **Positions** | Positions, covers, status, Withdraw button |
| Vault | **Vault** | Mostly unchanged, plus vault health |
| (new) | **Calibration** | The three charts from 6.8 |

**Add LP transaction** (built client-side with the Meteora DLMM SDK, `cluster: "devnet"`):

1. Compute budget.
2. Swap tUSDC into the token through the DLMM pool, amount from the plan, with `min_out` from the plan.
3. `initializePositionAndAddLiquidityByStrategy`, Spot strategy, at most 60 bins in total.
4. `buy_cover`.

A v0 transaction using an address lookup table created by the team. Signers: the user's wallet, the position keypair (generated client-side), and the quoter (the backend signs last through `/api/submit`). The user's wallet signs first, the backend second.

## 11. Devnet staging

TypeScript scripts in `scripts/`:

1. Create the tUSDC mint (or reuse Parachute's test mint) and a faucet.
2. For each demo market (3 to 5 eligible mainnet tokens): create a test mint, create a DLMM pool against tUSDC at the current mainnet price (bin step 80–100 bps), seed liquidity around the price, and **pre-initialize bin arrays** across ±40%.
3. `initialize` the vault and deposit 50,000 tUSDC as the first underwriter capital.
4. `init_market` for each (mainnet pool, devnet pool) pair.
5. Create the address lookup table.
6. Write `deployments/devnet.json`. The README has a table mapping each test token to the mainnet token it mirrors.

## 12. Demo mode

So that a 3-minute video can show a payout:

- A 10-minute term, enabled only when `DEMO_MODE=true`.
- One market is flagged as the replay market. Its price feed is a recorded window of real CoinGecko minute candles from a mainnet pool that actually crashed, played back in real time. `POST /api/demo/replay` starts the playback from the beginning of the window.
- Entry price, live price and settlement price for that market all come from the replayed series, using the same TWAP rules as every other market. No price is ever edited by hand.
- The UI shows a banner on every related screen: "REPLAY: real data from pool <address>, <UTC start> to <UTC end>". Other markets always use live data.
- The replay window (pool address, start and end timestamps) is stored in the repo and listed in the README so a judge can check it against CoinGecko.

## 13. Milestones and done criteria

| Milestone | When (UTC) | Done when |
| --- | --- | --- |
| **M0** Fork | Dec 13, early | New repo builds, new program ID, Parachute's existing tests still run |
| **M1** Data and gate G0 | Dec 13, midday | `cmd/gate` prints the table for about 30 real pools. Decide to continue or fall back |
| **M2** Pricing and backtest | Dec 13, end of day | `/api/pools` and `/api/plan` return real numbers. `cmd/backtest` writes JSON; loss ratio on the test set is within 0.6–0.9 or parameters have been retuned |
| **M3** Program | Dec 14, midday | All tests in 8.7 pass. Deployed to devnet |
| **M4** Devnet and transaction | Dec 14, end of day | The section 11 scripts run end to end. One Add LP transaction succeeds on devnet. The keeper settles one 10-minute cover |
| **M5** Web | Dec 15, afternoon | All five pages work with a test wallet, following the README in 2 minutes |
| **M6** Submission | Dec 15, evening | README, `.env.example`, screenshots, 3-minute video, deployment |

**Try this at the very start of M4 (first 2 hours):** create a DLMM pool on devnet and open one position with the SDK. If devnet presets are a problem, find out early.

## 14. Cut order

1. Drop the swap: a one-sided position that deposits only tUSDC into bins below the price.
2. Split into two signatures: open the LP first, `buy_cover` second.
3. Drop underwriter deposit and withdraw from the UI; show vault health only.
4. Reduce Calibration to the loss ratio and a table of numbers.
5. Last resort: no program. Quotes and settlement results are written onchain as memos.

## 15. Out of scope

Real mainnet funds, Jupiter, WebSocket, automatic range rebalancing, multi-position ranges, reading liquidity shares onchain, oracle decentralization, profit sharing for LPs.

## 16. README must include

- "How CoinGecko API is used": the table from section 7, with which number uses which endpoint.
- "How Solana is used": the program, the bundled transaction, the keeper.
- The data principles from section 3 and the limitations from 8.8.
- The table of test tokens and the mainnet tokens they mirror.
- A statement that the program, keeper and web code started from the same team's Parachute project.
- `.env.example`, a 2-minute run guide, screenshots, CoinGecko attribution.

## 17. Verify before trusting

The points below were written from docs and have not been run:

- [x] The CoinGecko DEX id for Meteora DLMM, and the name of the pool fee field. *Checked 2026-12-12: DEX id is `meteora` (its pools resolve in Meteora's DLMM API; `meteora-dlmm-pro` is a different product). **Update 2026-12-13: `meteora` also lists non-DLMM Meteora pools**: LOOK/SOL `HSemLnpw…` is owned by `Eo7WjKq67rjJQSZxS6z3YkapzY3eMj6Xy8X5EQVn5UaB`, not the DLMM program; the lb_pair owner check rejects it. Fee field is `pool_fee_percentage`, but it is **null for every Meteora pool checked (60/60)**. Resolved in the Dec 13 spec: base fee comes from the `lb_pair` account over RPC (section 3).*
- [x] `include_empty_intervals=true` on pool OHLCV returns zero-volume candles as expected. *Checked: it fills zero-volume bars between trades only, not after the last trade (a pool silent for 3h returned 1 bar). Also: `before_timestamp` is inclusive.*
- [x] Reading Token-2022 extensions (transfer fee, transfer hook) from the mainnet mint over a public RPC, read only. *Checked on api.mainnet-beta: byte 165 = account type, TLV from 166; PYUSD shows types 1 (TransferFeeConfig) and 14 (TransferHook).*
- [x] The exact values `is_honeypot` takes for Solana tokens ("yes", "no", "unknown", booleans). *Checked: a string; "unknown" seen live. `mint_authority` and `freeze_authority` are also the strings "yes"/"no", not addresses.*
- [x] The `megafilter` filter parameters (pool age, DEX). *Checked: `networks=solana&dexes=meteora&pool_created_hour_min/max&sort=pool_created_at_desc|h24_volume_usd_desc&reserve_in_usd_min&h24_volume_usd_min&page` all work.*
- [x] Field names for 1h volume and 1h/24h unique buyers in pool info, and the shape of the liquidity events response. *Checked: `volume_usd.h1`, `transactions.h1.buyers`, `transactions.h24.buyers`; pool info also has `buy_volume_usd`, `sell_volume_usd`, `net_buy_volume_usd` per window. **`liquidity_events` returns HTTP 400 "Liquidity events are not tracked for this network or DEX"** for Meteora on Solana. Resolved in the Dec 13 spec: inflow dropped from the Hot score (6.10).*
- [x] The path of the onchain token price endpoint. *Checked: `/onchain/simple/networks/solana/token_price/{mints}` returns `data.attributes.token_prices`.*
- [x] The DLMM `lb_pair` account layout: offsets of the base fee parameters and `bin_step` (read from the IDL). *Checked 2026-12-13 in the IDL of @meteora-ag/dlmm 1.9.14 (bytemuck): discriminator [33,11,49,98,181,101,177,13]; `base_factor` u16 @8, `base_fee_power_factor` u8 @34, `bin_step` u16 @80; base fee = base_factor·bin_step·10·10^power / 1e9 (SDK `getBaseFee`). Read live on 18 mainnet pools: matches Meteora's published base fee on all 18 (0.04% to 3%).*
- [x] `getProgramAccounts` on the DLMM program with a discriminator filter and an empty `dataSlice` on the configured RPC, and the `lb_pair` account size. *2026-12-13: `lb_pair` size is 904 (IDL). No free RPC serves the call: PublicNode needs a personal token, and Solana Tracker answers 401 "API key is required". The Meteora address list is used instead (section 7).*
- [x] Megafilter coverage over pool age. *Checked 2026-12-13: Meteora pools per creation day returned: 65–69 at 0–5 days, 15–29 at 7–12 days, 1–12 at 15–90 days. A dropped pool still answers `/pools/{addr}` and OHLCV. So megafilter is not a survivorship-free source.*
- [ ] The DLMM position account layout: offsets of the `lb_pair` and `owner` fields (read from the IDL).
- [x] The SDK function that returns the per-bin allocation for the Spot strategy. *Checked in @meteora-ag/dlmm 1.9.14 source: `toAmountsBothSideByStrategy(..., StrategyType.Spot)`: USDC equal over [min, active], token over [active+1, max] weighted 1/p (equal USD per bin). Mirrored in `pricing.SpotPosition`.*
- [ ] Devnet pool-creation presets and which pool-creation function currently works.
- [ ] The size of the bundled transaction with the lookup table.
- [ ] The signing order (wallet first, backend second) with the wallet in use.
- [ ] Both hackathons' rules on reusing code.
