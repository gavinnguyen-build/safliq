# Safliq: build spec

Submission deadline: 23:59 UTC, Dec 15, 2026 · Track: Trading & Financial Markets, Long Tail hackathon (CoinGecko)

## 1. Product

Safliq is three parts that feed one vault (direction fixed Dec 13):

1. **Predict:** 15-minute price-range rounds on liquid tokens. Parimutuel: losing stakes go 80% to the winners and 20% to the vault.
2. **LP:** one-click Meteora DLMM LP on any DLMM pool that passes the `lb_pair` owner check and the hard blocks. A best-pool router preselects the pool and range.
3. **Cover:** optional proportional cover on the LP position. At expiry the vault pays `c` (1% to 30%) of the position's loss. Cover is funded by premiums and by the Predict rake.

Roles:

- **Bettor:** stakes tUSDC on one range of a Predict round.
- **LP:** deposits tUSDC into a DLMM position, optionally buys cover.
- **Underwriter:** deposits tUSDC into the vault for shares, earns premiums, bears payouts.
- **Keeper (team):** pushes CoinGecko prices on-chain, opens and settles rounds, settles covers.
- **Quoter (backend key):** co-signs every cover with its quote.

## 2. Design decisions

| Area | Decision |
| --- | --- |
| Predict | A parimutuel range round every 15 minutes per eligible token (6A), settled at the 5-minute mainnet TWAP |
| Rake | 20% of the losing stakes go to the vault's rake balance; 80% go to the winners pro rata to stake |
| LP | Any DLMM pool that passes the `lb_pair` owner check and the hard blocks. Eligibility (TVL, volume, age) gates cover, not LP |
| Cover payout | Proportional: `c × max(0, V0 − V(P_settle))`, with `c` from 1% to 30% |
| Source of payouts | The vault. **`c × V0` is locked at purchase**, so cover payouts are never pro-rated |
| Position value | The quote carries `V(P)/V0` at 16 prices from 0 to P0, signed by the quoter; the program interpolates it. No on-chain bin reads |
| Tenor | By token tier, 1h to 12h (6.1), capped on-chain per market |
| Pricing | `c × E[loss] × (1 + m) − subsidy`, where E[loss] comes from the conditional model (state cells × experience factor), optionally blended with Predict-implied odds. Computed offchain |
| Subsidy | Up to 50% of `c × E[loss]`, paid only from the vault's rake balance, never from underwriter capital |
| Caps | Locked ≤ 30% of NAV in total and ≤ 10% per market. Expected payout of open covers ≤ 3 × (7-day average daily rake + premiums) |
| Fees | 0.15% of LP swaps (entry and exit) and 10% of each premium, to the treasury. The UI shows net amounts |
| Settlement price | Cover: 15-minute TWAP of the token's reference pool at expiry (5.3). Predict: 5-minute TWAP of the token's deepest mainnet pool. Never a single tick |
| Rug and dead tokens | A token with no price anywhere for 60 minutes before expiry (5.4) settles at 0, so the cover pays `c × V0`. Emptying one pool never pays by itself |
| Unsellable tokens | Freeze authority, honeypot, transfer fees and transfer hooks are hard-blocked: no LP, no cover, no Predict round |
| Cover paused | No new cover or renewal for a pool after a 1h price drop over 10% or 1h net selling over 5% of TVL. Existing covers run to expiry |
| Entry protection | Backend refuses to cosign if the price is off its TWAP, the quote is stale, or min-out is too loose |
| Quote authorization | The backend is a required signer of every cover |
| Devnet pool | Used for transaction execution only. No price-sync bot |
| Codebase | Starts from the Parachute code (program, keeper, web) |

## 3. Data principles

1. **Every market number comes from the mainnet pool via CoinGecko**: entry price, volatility, return distribution, holder data, settlement prices (cover and Predict), volume, TVL.
2. **Pool and mint parameters come from mainnet accounts over read-only Solana RPC**: the DLMM pool's base fee and bin step (its `lb_pair` account), and each token's mint and freeze authority and Token-2022 extensions (its mint account). CoinGecko does not return the pool fee, and its authority fields are null for some tokens. No other third-party API (including Meteora's) is used for any number.
3. **Devnet is only for funds and transactions**: tUSDC, test tokens, team-created DLMM pools, the vault. A devnet pool's price is set to the mainnet price at creation and is not synced afterwards.
4. Position value and IL on screen are computed with the model in section 5 using the mainnet price, so they match the payout. The README states this.
5. Every number in the UI shows its source: CoinGecko endpoint or RPC account, and fetch time.

## 4. User flow

1. **Explore.** The pool universe (section 7), 24 cards per page. Each card shows:
   - a 24h price sparkline;
   - a tier badge and the cover tenor available (6.1);
   - what $1,000 earns per day after cover at c = 30%;
   - risk flags.

   Filter tabs: All, Protectable, Not worth LPing, Blocked, and Hot (fire icon, section 6.10), with search on the same row. Every pool that is not blocked can be LPed uncovered. The 3 to 5 pools with a devnet replica show an "Add LP" button.
2. **Predict.** Open rounds per token. Each round shows:
   - its ranges, with the stake on each and the implied probability;
   - a countdown;
   - a stake box.

   One signature per stake. Settled rounds show the TWAP, the winning range, the payouts and the rake. Stakes from the demo bot are tagged "BOT".
3. **Plan.** The router preselects the pool and the range. The user enters a tUSDC amount and picks a holding period H (1, 7 or 30 days, default 7), then optionally turns on cover:
   - a slider for `c` from 1% to 30%, with the live premium;
   - the tenor, set by the tier.

   The app shows the range, bin count, expected LP fees, and the loss if the token drops 20/40/60% with and without cover. It also shows the maximum payout `c × V0`, premium, subsidy, entry cost (6.6) and net APR after cover. All amounts are net of fees.

   Blocked tokens show the reason instead of a plan. A pool that is not eligible for cover, or is paused, shows "Cover unavailable" or "Cover paused" with the reason, and LP stays available.
4. **Add LP, one signature.** One v0 transaction does all of it:
   - the 0.15% fee transfer;
   - the swap of part of the tUSDC into the token through the DLMM pool;
   - opening the position;
   - `buy_cover`, if cover is on.
5. **Position.** Fees earned, model value, mainnet price, the cover's maximum payout and its current payout at this price, time remaining, risk alerts (REST polling every 30 seconds). **Renew cover** is one click: a new cover with a fresh quote and a new V0. An unrenewed position runs uncovered after expiry.
6. **Withdraw.** Close the position and swap back to tUSDC (0.15% fee). Withdrawing before expiry voids the cover at settlement; the UI must warn before signing.
7. **Settlement.** The keeper posts the settlement price and calls `settle_cover`. The payout goes straight to the user's wallet, with no claim step. Predict winners call `claim`.
8. **Vault.** Underwriters deposit and withdraw tUSDC. The health panel shows:
   - NAV, locked, free, and the rake balance;
   - inflows split into premiums and rake;
   - payouts and subsidies;
   - the public **vault coverage ratio** (6.11).
9. **Calibration.** Titled "Why our first pricing failed, and what fixed it": v1 (failed), v2 per tier and tenor, and the live vault coverage ratio (6.8).

## 5. Position model and payout

### 5.1 Position value

A static DLMM position consists of bins `i`, each with price `p_i`, initial token amount `x_i` and initial USDC amount `y_i` (taken from the allocation the Meteora SDK computes for the Spot strategy). Ignoring fees earned, the value at price `P` is:

```
V(P) = Σ_{p_i > P} (x_i + y_i / p_i) · P  +  Σ_{p_i ≤ P} (y_i + x_i · p_i)
```

- `P0`: entry price (15-minute mainnet TWAP when the plan is made). `V0 = V(P0)`.
- `L`: lower edge of the range. For `P ≤ L` the whole position is in the token, so `V(P) = Q · P` with `Q = Σ (x_i + y_i / p_i)`. This segment is linear in P.
- `Loss(P) = V0 − V(P)`.

### 5.2 Cover contract (proportional)

- `c`: coverage share, 1% to 30% (`c_bps` 100 to 3,000).
- `V0 = V(P0)`, in tUSDC. `coverage = c · V0` is the maximum payout, fully locked in the vault at purchase.
- **Value curve.** The quote carries 16 points `v_j = V(p_j) / V0`, with `p_j = P0 · j / 15` for `j = 0..15`. Values are in parts per million, `v_0 = 0` (a position is worth nothing at price 0) and `v_15 = 1,000,000` (worth V0 at P0). The curve must be non-decreasing. The quoter signs it as part of the transaction, and the program stores it in the `Cover`.

```
v(P)    = v_j + (v_{j+1} − v_j) · (P − p_j) / (p_{j+1} − p_j)       for p_j ≤ P < p_{j+1}
payout  = coverage · (1,000,000 − v(P)) / 1,000,000                  for P < P0
payout  = 0                                                          for P ≥ P0
```

`u128` intermediates, round down, and the same formula in Rust, Go and TypeScript with shared test vectors. A dead token (5.4) settles at `P = 0`, so `v = 0` and the payout is the full `coverage`. A Spot range centered on P0 is worth at least V0 above P0 (the bins above sell the token on the way up), so there is no loss to cover there.

**Promise to the user:** at expiry, the vault pays `c` of the position's loss against V0, excluding LP fees earned, measured with the static-position model at the settlement price. Condition: the position is held unchanged until expiry. The linear interpolation between the 16 points is part of the contract.

### 5.3 Settlement price (token level, decided Dec 13)

`P_settle` is the 15-minute TWAP of the **token's price** ending at `expiry_ts`: the mean close of the last 15 one-minute candles of the token's reference pool. The user decision named CoinGecko token OHLCV (`/onchain/networks/solana/tokens/{mint}/ohlcv/minute`, the token's top pool). Checked live 2026-12-13: for SOL that endpoint follows a fake "MONERO / SOL" pool reporting $1.7B of reserve and has no candle before Dec 9, so Safliq takes the same thing, the token's top pool's OHLCV, with a pool choice a fake token cannot win (`market.RefPools`): among the token's pools from `/onchain/networks/solana/tokens/{mint}/pools`, those paired with wSOL, USDC or USDT (other than the token itself), highest `reserve_in_usd` first, at most 2, then the cover's own pool. The price comes from the first of these that traded in the 60 minutes before expiry. Expiries sit on a 300-second grid (`expiry_ts % 300 == 0`) so that many covers share one settlement price record.

### 5.4 Dead token rule (replaces the dead-pool rule, decided Dec 13)

The cover pays the full `coverage` (`P_settle = 0`) only when the token has **no price anywhere for the 60 minutes before expiry**: none of its reference pools and not the cover's own pool traded. Pulling liquidity from one pool never pays by itself; the TVL-collapse trigger is deleted. The keeper records the evidence for every settlement (pools checked, the pool that set the price, the TWAP window) and the API exposes it next to the cover.

**Historical label (backtest).** The same rule on the same sources, with no lookahead: a window's outcome is known at its end.

## 6. Pricing

Everything lives in the Go package `pricing`. **The same function is used for live quotes and for the backtest.**

### 6.1 Eligibility and tiers

**LP** is allowed on every Meteora DLMM pool that passes the DLMM owner check below and has no hard block. **Cover** needs a pool that meets all of: TVL ≥ $50k, 24h volume ≥ $100k, pool age ≥ 6 hours, at least 6 hours of minute candles, and a token that trades around the clock. Tokenized stocks and other assets with market hours are out of scope for cover, since their pools go quiet whenever the market is closed. Pools that fail still appear in the list, labeled "Cover unavailable" with the reason.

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

**Tiers and cover tenor.** Every cover-eligible pool gets a tier. Its tenor is the longest one that passed validation (6.8) for that tier, capped at the maximum below:

| Tier | Rule | Max tenor |
| --- | --- | --- |
| Core | Token is SOL, a liquid staking token (CoinGecko category "Liquid Staking Tokens"), or in the CoinGecko top 200 by market cap (`market_cap_rank` from `/coins/{id}`); pool age > 30 days; TVL ≥ $1M | 12h; trial 24h only if validation passes at 24h |
| Established | Pool age > 14 days, TVL ≥ $250k, no warning flags (mint authority set, top 10 holders > 50%, 1h net selling) | 12h |
| Emerging | Pool age 3–14 days | 6h |
| New | Pool age < 3 days | 1h, or no cover if validation fails |

A pool that matches no tier row (for example, older than 14 days but with a warning flag) is Emerging. A failing tenor falls to the next shorter one in the ladder 24h → 12h → 6h → 1h. If the New tier fails at 1h, it gets no cover. Tier and maximum tenor are stored in the `Market` account and enforced on-chain.

**Backtest tiers (decided Dec 13).** TVL has no history, and the warning flags are current state only. So in the backtest a window's tier comes from pool age and the token's Core status alone. TVL and flags apply at live quote time.

### 6.2 Expected loss (Cover v2: conditional)

For tenor T (1h, 6h, 12h or 24h), take historical windows starting at `t` (15-minute step):

```
r_w      = 0                                 if the window ends dead (historical label, 5.4)
r_w      = TWAP15(t + T) / TWAP15(t)         otherwise
loss_w   = 1 − v(P0 · r_w) / 1,000,000       if r_w < 1, else 0       (share of V0, curve of 5.2)
EL_cell  = mean over the training windows in the quote's state cell of loss_w
```

Dead pools in the sample are what price the rug cover, so excluding them would underprice it.

**State cell.** Each window, and each live quote, is described at its start `t` by values computed from data before `t` only:

| Dimension | Definition | Values |
| --- | --- | --- |
| Age bucket | pool age at `t` | <1 day, 1–3 days, 3–14 days, >14 days |
| Volatility | standard deviation of 1-minute log returns of the closes over the 24h before `t` (or since the pool's first candle, if younger) | low / mid / high, split at the terciles of the training split |
| Volume trend | `volume_1h / (volume_24h / 24)`, from minute candles (live: pool info) | rising (≥ 1) / falling (< 1) |

**Merging.** A cell with fewer than 300 windows is merged into its parent. Drop volume trend first, then volatility. If the age bucket alone has fewer than 300 windows, the bucket is not priced ("Cover unavailable: insufficient unbiased history"). The cell definitions and windows per cell go into `pricing/params.go` (tercile cut points, the 300 minimum, the merge order).

**Experience factor**, per tenor:

```
k_T = clamp( Σ realized loss / Σ predicted loss, over all pools' windows of tenor T that ended in the 7 days before the quote,  0.8,  3.0 )
EL_model = k_T · EL_cell
```

Only windows whose outcome was known before the quote time count. With no such window, `k_T = 1`.

**Net selling is live-only (decided Dec 13).** OHLCV candles have no buy/sell split, and CoinGecko has no TVL history, so a historical window's 1h net selling against TVL cannot be computed. It is not a cell dimension; it acts only through "Cover paused" (6.3).

**Survivorship-free sample.** The cohort is never "pools alive today". CoinGecko's `megafilter` drops pools from its list as they age (checked 2026-12-13: about 65 Meteora pools per creation day at 0–5 days old, 1–12 per day at 30–90 days), so the sample comes from the full on-chain list of DLMM `lb_pair` accounts (`getProgramAccounts`, read only, cached to disk), with `pool_created_at` from `/pools/multi`. Sample at least 300 pools created 30–90 days ago, whatever their state today, and use each one's full history from creation.

**Eligibility at window start.** A window counts only if the pool met, at its start `t` and using data before `t` only: pool age ≥ 6 hours, at least 6 hours of minute candles, and trailing 24h volume ≥ $100k. The TVL rule is applied to live quotes only, since historical TVL is not available.

### 6.3 Cover paused (replaces the rug surcharge)

The rug surcharge is removed (R = 0): its job is done by the state cells, which price a pool from windows that looked like it does now.

**Cover paused.** No new cover and no renewal for a pool if, in the last hour:

- the price fell more than 10%: close of the latest closed minute candle against the close 60 minutes earlier; or
- 1h net selling exceeded 5% of TVL: (sell volume − buy volume) over 1h from pool info, against its `reserve_in_usd`.

The pool shows "Cover paused" with the reason and the numbers, each with its source. Covers already bought run to expiry. The backend re-checks the rule before cosigning (6.7). Mint authority and top-10 holder share stay as warnings on the card, with no price effect.

### 6.4 Premium

```
EL        = EL_model                                 (market blend: β = 0, shown only)
gross     = c · V0 · EL · (1 + m)                    m = 0.20
subsidy   = min( 0.5 · c · V0 · EL,  available rake balance )
premium   = max( gross − subsidy,  $0.10 )
```

- **Market blend: β = 0 (decided Dec 13).** `q_below` is the Predict-implied probability that the token closes below the position's range lower edge. It is summed over the current round's ranges below that edge and taken from the stakes. The quote shows it next to the model's `p_below`, but it does not enter the price: a round measures 15 minutes and a cover lasts 1h to 12h. It is first in the cut order.
- **Subsidy** is paid from the vault's rake balance only, and only while that balance covers it. At zero rake balance there is no subsidy. "Available" means the rake balance minus subsidies already committed in open quotes.
- **App fee:** 10% of the premium the user pays goes to the treasury, 90% to the vault.
- The floor covers the transaction cost of writing a cover. It is a fixed amount.
- The constants in 6.2 to 6.4 are set by this spec and recorded in `pricing/params.go`: the 300-window minimum, the k bounds and 7-day lookback, m, β, the 50% subsidy share and the floor. Tercile cut points and cell means are fitted on the training split only.

### 6.5 APR

```
vol_h     = mean hourly volume over the last 6 hours
decay     = clamp(vol_h / mean hourly volume over 24h, 0.25, 1)
in_range  = share of time the price stayed inside the range, averaged over historical windows
fee_T     = vol_h · decay · T_hours · fee_rate · V0 / (TVL + V0) · in_range
fee_APR   = fee_T / V0 · 365 / T_days
net_APR_after_cover = fee_APR − premium / V0 · 365 / T_days − entry_cost / V0 · 365 / H_days      (premium net of subsidy, after fees)
```

`H` is the **holding period**: how long the user plans to keep the LP position. Cover is bought for the tier's tenor `T` (6.1) and renewed from the Positions screen with one click and a fresh quote, but the swap in and out happens once per position, so entry cost is spread over `H`, not over `T`. The Plan screen offers H = 1, 7 or 30 days, default 7, and every APR on Explore assumes H = 7 days.

The "headline APR" is shown alongside for comparison: `volume_24h · fee_rate / TVL · 365`.

### 6.6 Entry cost

Shown on the Plan screen and subtracted from the expected return:

```
swap_amount   = USDC swapped into the token (from the plan)
impact_in     = swap_amount / (reserve_quote_usd + swap_amount)        constant-product estimate
impact_out    = expected token value at exit / (reserve_quote_usd + exit value)
entry_cost    = swap_amount · (fee_rate + 0.15% + impact_in) + exit_value · (fee_rate + 0.15% + impact_out)      0.15% = Safliq swap fee
```

`reserve_quote_usd` is the quote-side reserve of the **mainnet** pool from pool info. The devnet pool is never used for this, because its depth is set by the team. `fee_rate` is the pool's base fee from its `lb_pair` account. `net_APR_after_cover` subtracts `entry_cost / V0 · 365 / H_days` (6.5).

### 6.7 Entry protection

Checked by the backend before it cosigns in `/api/submit`. If any check fails, the backend refuses and the UI asks the user to re-quote.

1. **Price deviation:** current mainnet pool price is within 3% of the 15-minute TWAP. Blocks entries in the middle of a pump or a dump.
2. **Quote freshness:** quote is under 60 seconds old and the mainnet price moved less than 1.5% since it was issued.
3. **Hard blocks** from 6.1 re-checked against fresh token info, and **Cover paused** (6.3) re-checked against fresh pool data.
4. **Min-out:** the swap instruction in the transaction carries a minimum output equal to the quoted amount minus 1% slippage. The backend rejects a transaction whose min-out is looser than that.

### 6.8 Calibration and validation

Command `cmd/backtest`. Every test window is priced with the same `pricing.Price` call as a live quote. Results are written as JSON for the Calibration page.

**v1 result (Dec 13, failed).** v1 priced every window at its cohort's unconditional mean (put spread at X, 24h). On the 30–90-day on-chain cohort (589 pools, 29,282 windows, test from Nov 15), the loss ratio was 1.66 / 1.87 / 1.95 at X = 20 / 30 / 40%; all test windows were >14d. Windows predicted at a 3.3% payout probability paid out 18.2% of the time. On the young megafilter sample, the loss ratio was 0.36–0.46. v1 overpriced young pools and underpriced old ones.

**v2 validation: one shot per tier and tenor, no changes after.**

- **Sample:** the survivorship-free 30–90-day cohort (6.2) plus every DLMM pool created Nov 20 – Dec 10, so the test covers young pools too. The added pools come from the same full address list (section 7), with CoinGecko `pool_created_at`, not from megafilter, which lists pools in full only up to about 5 days old.
- **Reference position:** $1,000, the default plan range (Spot, 60 bins, 6.5), and its value curve (5.2).
- **Fit:** tercile cut points and cell means, on windows whose outcome was known before **Dec 6 00:00 UTC**.
- **Test:** windows starting Dec 6–13, for each tier and each tenor up to the tier's maximum. `k_T` uses only windows that ended before the test window's start. (Run 2: outcomes need no lookahead.) β = 0, since there is no Predict history.
- **Report per tier and tenor:**
  - the loss ratio of the proportional cover at c = 30% before subsidy (payouts / gross premiums), overall and per age bucket;
  - reliability, as predicted vs realized mean loss by decile of predicted loss;
  - the share of windows that would have been "Cover paused" (on the price rule; net selling has no history);
  - the number of pools and windows.
- **Pass:** loss ratio ≤ 0.9 with no age bucket above 1.0. A failing tenor falls to the next shorter one; if the New tier fails at 1h, it gets no cover.
- The Calibration page shows v1, v2 per tier and tenor, and the live vault coverage ratio (6.11).

Nothing in the model changes after the test result is seen.

**Run 1 (Dec 13, pool-level dead rule): superseded.** Only Established passed (12h, LR 0.36, 4 pools); Emerging failed at 10.4 / 5.9 because three emptied blue-chip pools (two SOL/USDC, one cbBTC/SOL) were labeled dead and paid in full while their tokens did not crash. The user replaced the rule with token-level settlement (5.3, 5.4) and allowed one more run with the same split and an explicit Core sample (`docs/m2/validate-v2-2026-12-13.txt`).

**Run 2 (Dec 13, token-level settlement): the result in force** (`docs/m2/validate-v2-token-2026-12-13.txt`). Sample: 2,083 pools (600 cohort, 1,539 created Nov 20 - Dec 10, 18 Core pools), 230 ever eligible, 120,547 windows; 6h dead share 8.0% / 0.9% / 0.5% / 0.0% by age bucket. Loss ratio at c = 30% before subsidy, test Dec 6-13:

| Tier | 1h | 6h | 12h | 24h | Test pools | Tenor |
| --- | --- | --- | --- | --- | --- | --- |
| Core | 0.93 fail | 0.73 | 0.64 | 0.60 | 7 | **24h (trial), capped at $100 per market** |
| Established | 1.96 | 1.37 | 0.94 | - | 4 | **no cover** (LP open) |
| Emerging | 0.57 | 0.47 | - | - | 16 | **6h** |
| New | 0.89 | - | - | - | 42 | **1h** |

Applied by the rule fixed before the run: longest passing tenor per tier; fewer than 10 test pools caps coverage at $100 per market (shown with the sample size on Calibration). Recorded in `pricing/params.go` (`ValidatedTenor`) and `data/calibration_v3.json`.

### 6.9 Gate G0 (do this first)

`cmd/gate`: fetch about 30 trending and new pools and print a table of fee APR, premium, and net APR after cover at X = 20/30/40%.

- **Pass:** at least 20% of eligible pools have a positive net APR after cover at one or more values of X. Continue.
- **Fail:** try K2 = 0.3 · P0 and T = 12h. If it still fails, switch to the fallback (below).

**First G0 run (Dec 13): failed.** It exposed four defects in this spec, now fixed: (1) "unknown" honeypot treated as a block; (2) inactivity counted as death, which flagged quiet pools and tokenized stocks; (3) a rug surcharge and a proportional floor that double-counted risk already in the cohort history; (4) entry cost annualized over the 1-day cover term instead of the holding period. The rerun (same day, fixed spec) passed: 4 of 14 eligible pools (29%) had positive net APR after cover. Under the 24h-no-trade label, the share of cohort windows ending dead was **15.6% / 9.6% / 11.0% / 0%** for the <1d / 1–3d / 3–14d / >14d buckets. **Caveat (survivorship):** that cohort came from pools CoinGecko still lists, which drops pools as they age, and old pools contributed only their last 7 days; the 0% for >14d is a survivor artefact, not a measured rate. M2 rebuilds the cohort from the full on-chain pool list (6.2).

**One rerun only.** Rerun G0 once with the fixed spec and report the cost breakdown per pool (fair premium, surcharge, margin, entry cost, each as APR). Do not change any constant between seeing the rerun and reporting it. If the rerun fails, take the fallback. No further tuning against G0.

**Fallback: Safliq Lens** *(superseded Dec 13: the product is Predict + LP + Cover, section 1)*. Drop the vault, the cover and the program. Keep Explore, pricing, Calibration and the one-click LP on devnet. The premium becomes the **expected crash cost** of the position, shown as "Crash-adjusted APR" = fee APR − fair (no margin, no surcharge floor) − entry cost. Every screen still shows risk-adjusted numbers from CoinGecko data; nothing is insured. Spec sections 8, 11 (vault parts) and 12 drop out.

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

### 6.11 Capacity and vault coverage ratio

The quoter refuses a cover that would break any of these:

```
expected payout of a cover   = c · V0 · EL                (no margin)
Σ expected payout, open covers  ≤  3 × ( 7-day average daily rake + 7-day average daily premiums to the vault )
vault.locked ≤ 30% of NAV,   market.locked ≤ 10% of NAV         (also enforced on-chain)
vault coverage ratio = 3 × (7-day average daily rake + premiums) / Σ expected payout of open covers
```

The ratio is public on the Vault and Calibration pages. Averages run over the days since launch while fewer than 7 days exist. **Bootstrap allowance (decided Dec 13).** At launch both averages are 0. For the first 7 days, 1% of NAV per day counts as capacity income. The UI and the README label it "bootstrap allowance".

## 6A. Predict (range rounds)

- **Eligible tokens.** The token trades around the clock (6.1), has no hard block, and its deepest mainnet pool has TVL ≥ $250k and 24h volume ≥ $500k (anti-manipulation). The deepest pool is chosen by `reserve_in_usd` among the token's pools from CoinGecko, on any DEX.
- **Rounds.** A new round per eligible token every 15 minutes, on a 900-second grid. A round's ranges are fixed when it opens. It takes stakes for 15 minutes; bets close when its 15-minute measurement window opens, and it settles at the end of that window. Rounds overlap: a new one opens every 15 minutes.
- **Ranges.** Around `P_ref`, the 5-minute TWAP when the round opens. `σ` is the 15-minute volatility from the last 24h of minute candles (standard deviation of 1-minute log returns × √15). Inner edges sit at `P_ref · exp(±0.5σ, ±1σ, ±1.5σ)`, plus `P_ref`, which gives 6 inner ranges. Two open-ended ranges sit at the ends, 8 ranges in total. A lower edge is inclusive.
- **Stakes.** tUSDC, at least 1 tUSDC, one range per bet; a wallet may bet several times. Stakes sit in a program-owned Predict escrow, outside vault NAV.
- **Settlement price.** The 5-minute TWAP of the deepest pool ending at the round close: the mean close of the last 5 one-minute candles from CoinGecko OHLCV, never a single tick. If no trade happened in those 5 minutes, it is the close of the last traded candle. If CoinGecko has no candle for the round within 1 hour after close, the round is void and every stake is refunded.
- **Split.** Let L be the losing stakes and W the winning stakes. Each winner gets `stake + 0.8 · L · stake / W` (round down). The vault's rake balance gets `0.2 · L` plus the rounding dust.
- **No winner** (no stake on the winning range): every stake is refunded in full, the rake is 0, and the round is recorded as "no winner".
- **Demo bot.** On devnet, a labeled bot wallet places stakes so the vault flow is visible. Every bot bet is tagged "BOT" in the UI and in the README. Bot stakes win and lose like any other.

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

Vault and LP shares (`deposit`, `withdraw`), collateral lock at purchase, the 30% NAV lock cap, the LiteSVM test harness. The per-wallet fee tiers are replaced by a flat 10% of the premium.

### 8.2 Remove

Onchain pricing (reflection principle), touch logic, `expire_cover` (merged into `settle_cover`), the long/short parameter, the K1/K2 put spread.

### 8.3 Accounts

| Account | PDA seeds | New or changed fields |
| --- | --- | --- |
| `Vault` | unchanged | add `quoter: Pubkey`, `per_market_cap_bps: u16` (1000), `rake_balance: u64`, `premiums_total`, `rake_total`, `subsidies_total` |
| `Market` (new) | `["market", mainnet_pool]` | `mainnet_pool`, `lb_pair` (devnet), `token_mint`, `last_price: u64`, `last_price_ts: i64`, `locked: u64`, `enabled: bool`, `tier: u8`, `max_tenor_secs: u32` |
| `SettlementPrice` (new) | `["settle", market, expiry_ts]` | `price: u64`, `posted_at: i64` |
| `Cover` | keep the existing seed scheme | `owner`, `market`, `position`, `entry_price`, `c_bps`, `v0`, `coverage` (= c · V0), `curve: [u32; 16]`, `premium`, `subsidy`, `tenor_secs`, `expiry_ts`, `status`, `payout` |
| `Round` (new) | `["round", token_mint, open_ts]` | `token_mint`, `open_ts`, `lock_ts`, `close_ts`, `edges: [u64; 7]`, `totals: [u64; 8]`, `status` (Open, Settled, NoWinner, Void), `price`, `winner: u8`, `rake` |
| `Bet` (new) | `["bet", round, owner, range]` | `amount`, `claimed: bool`, `bot: bool` |

**NAV and rake.** NAV is the vault token balance minus `rake_balance`; underwriter shares are priced on NAV. Subsidies draw only on `rake_balance`, never on underwriter principal. A subsidy moves its amount from `rake_balance` into NAV at purchase, because it pays part of the premium the vault earns. An admin `sweep_rake` instruction moves rake beyond what subsidies need into NAV. It never touches locked collateral and is not run in the demo. Predict stakes sit in a separate escrow token account.

`status` for covers: `Active`, `Paid`, `Expired`, `Void`. Prices: `u64`, USD per whole token, scaled by `PRICE_SCALE = 1e12`. Money: tUSDC with 6 decimals. Multiply and divide in `u128`, round down.

### 8.4 Instructions

| Instruction | Signer | What it does |
| --- | --- | --- |
| `initialize` | admin | As before, plus `quoter` and `per_market_cap_bps` |
| `deposit`, `withdraw` | underwriter | As before, on NAV (excluding the rake balance). Only unlocked funds can be withdrawn |
| `init_market`, `set_market_tier` | admin | Creates a `Market`; sets `tier` and `max_tenor_secs` from validation |
| `update_price` | oracle | Writes `last_price` for one market (display only) |
| `buy_cover` | user + quoter | See 8.5 |
| `post_settlement_price` | oracle | Creates a `SettlementPrice`, only when `now ≥ expiry_ts`, write-once. `price = 0` is valid and marks a dead token (5.4) |
| `settle_cover` | anyone | See 8.6 |
| `init_round` | oracle | Creates a `Round` with its edges and times |
| `place_bet` | user | Moves the stake into the Predict escrow, while `now < lock_ts` (the start of the measurement window) |
| `post_round_price` | oracle | Writes the round's settlement price, once, when `now ≥ close_ts` |
| `settle_round` | anyone | Finds the winning range, moves `0.2 · L` plus dust to `rake_balance`, or marks NoWinner. After 1 hour without a price, marks Void |
| `sweep_rake` | admin | Moves part of `rake_balance` into NAV; can never reduce the balance below `locked` |
| `claim` | bettor | Pays a winning bet `stake + 0.8 · L · stake / W`, or refunds the stake in NoWinner and Void rounds |

### 8.5 `buy_cover(c_bps, tenor_secs, v0, v_curve[16], entry_price, expiry_ts, premium, subsidy)`

Checks, in order:

1. `quoter` signed and matches `vault.quoter`.
2. `market.enabled`.
3. `100 ≤ c_bps ≤ 3000`, `tenor_secs ≤ market.max_tenor_secs`, `expiry_ts % 300 == 0`, and `expiry_ts` is within 300 seconds of `now + tenor_secs`.
4. The curve: `v_0 = 0`, `v_15 = 1,000,000`, non-decreasing.
5. The `position` account: owned by the DLMM program, its `lb_pair` field matches `market.lb_pair`, its `owner` field matches the user.
6. `coverage = c_bps · v0 / 10,000`. Then `vault.locked + coverage ≤ 30% of NAV` and `market.locked + coverage ≤ per_market_cap_bps · NAV`.
7. `subsidy ≤ vault.rake_balance`.

Then:

- Transfer the premium from the user: 10% to the treasury, the rest to the vault.
- Move `subsidy` from `rake_balance` into NAV.
- Increase `vault.locked` and `market.locked` by `coverage`.
- Create the `Cover` with `status = Active`.

### 8.6 `settle_cover`

Preconditions: `status == Active`, and the `SettlementPrice` for `(market, expiry_ts)` exists.

1. Re-check the `position` account as in step 5 of 8.5. If it fails or the account is closed: `status = Void`, `payout = 0`.
2. Otherwise compute the payout with the formula in 5.2, from the stored curve, `entry_price` and `coverage`.
3. Transfer `payout` to the token account of `cover.owner`, decrease `locked` by exactly `coverage`, set `Paid` if `payout > 0`, otherwise `Expired`.

### 8.7 Required tests (LiteSVM)

- Proportional payout at 6 prices: at or above P0, between two curve points, exactly on a curve point, near 0, exactly 0 (dead token pays full `coverage`), and for `c` at 1% and at 30%. Vectors shared with Go and TypeScript.
- `buy_cover` fails above the market's `max_tenor_secs` (one case per tier), outside 1–30%, with a bad curve, without the quoter signature, and when the total or market cap would be exceeded.
- Subsidy: `buy_cover` with `subsidy > rake_balance` fails; at zero rake balance only `subsidy = 0` succeeds; underwriter NAV is unchanged by a subsidized purchase except for the net premium.
- Rounds: 80/20 split, with winners pro rata and dust to rake; a NoWinner round refunds every stake in full; a Void round refunds; no bet after `lock_ts`; no double claim; no double settle.
- Settling a cover before expiry fails; settling twice fails. A closed position results in `Void` and the locked funds return to the vault.
- After every scenario:
  - `vault.locked` equals the sum of `coverage` over `Active` covers;
  - the vault token balance is at least `locked + rake_balance`;
  - the Predict escrow is at least what open and unclaimed bets are owed.

### 8.8 Known limitations (state these in the README)

- The oracle is a team-held key.
- The position check only confirms the account still exists, not the liquidity inside it.
- The payout uses a static-position model, interpolated from 16 points of the plan-time allocation.
- Cover tenors are short (1h to 12h). Renewal is a new cover at a fresh quote and a new V0; an unrenewed position runs uncovered.
- The exit swap fee is charged by the Safliq UI's withdraw transaction; the program cannot force it on a withdraw built elsewhere.
- Limits: the team seeds the devnet vault with 50,000 tUSDC, and the team is its only underwriter at launch.

## 9. Backend (Go, starting from Parachute)

Keep the service skeleton, keeper, and health API. Replace the Pyth price source with CoinGecko.

**Packages:** `coingecko` (client, cache, rate limiting), `pricing` (sections 5 and 6), `keeper`, `api`, `cmd/gate`, `cmd/backtest`.

**Keeper:**

- Every 30 seconds: `update_price` for enabled markets.
- At each 300-second grid point where `Active` covers expire: wait 90 seconds for the candle to close, apply the token-level rule (5.3, 5.4), `post_settlement_price`, then `settle_cover` for each cover. Store the dead-pool evidence.
- Every 15 minutes: `init_round` per eligible Predict token (rounds overlap; bets close when the measurement window opens). At each round close plus 90 seconds: compute the 5-minute TWAP, `post_round_price`, `settle_round`.
- Retry on failure; every operation is idempotent.

**API:**

| Route | Returns |
| --- | --- |
| `GET /api/pools` | Pool list with headline APR, fee APR, daily premium, net APR after cover, risk score, flags, heat score and its signals, `devnet_enabled` |
| `GET /api/pools/{pool}` | Detail, each component of the premium, the source of every number |
| `GET /api/route?token=` | Minimal best-pool router (Dec 14): lists the token's DLMM pools and ranks them by fee yield − entry cost − E[loss], each as APR, and returns the best with its range. If it is cut, Plan uses the pool the user clicked |
| `POST /api/plan` | In: `pool`, `amount`, `c_bps` (optional; no cover if absent), `hold_days`. Out: tier, tenor, range, bins, swap amount and fee, −20/−40/−60% scenarios, `entry_price`, `v0`, `v_curve`, `coverage`, EL_model, EL_market, gross premium, subsidy, premium, app fee, `expiry_ts`, `entry_cost`, `min_out`, `quote_id` (valid for 60 seconds). Returns the block, pause or ineligibility reason instead when there is one |
| `GET /api/rounds`, `GET /api/rounds/{id}` | Open and settled Predict rounds: ranges, stakes, implied probabilities, settlement price and source, rake, BOT tags |
| `POST /api/submit` | In: `quote_id`, the transaction signed by the user. The backend runs the entry protection checks (6.7), checks that the `buy_cover` instruction matches the quote field by field and that the swap min-out is at least `min_out`, then signs with the quoter key and sends it |
| `GET /api/positions?owner=` | The wallet's positions and covers |
| `GET /api/vault` | Vault health: NAV, locked, rake balance, premiums vs rake inflows, payouts, subsidies, coverage ratio (6.11) |
| `GET /api/calibration` | Backtest results |
| `POST /api/demo/replay` | Replay market only, see section 12 |

Every number returned carries `source` (endpoint path) and `as_of`.

## 10. Web (Next.js, starting from Parachute)

| Parachute page | Becomes | Main changes |
| --- | --- | --- |
| Market | **Explore** | Pool cards (sparkline, tier badge, cover tenor, $1,000 earns per day, flags), filter tabs All / Protectable / Not worth LPing / Blocked / Hot, search |
| (new) | **Predict** | Rounds per token, ranges with stakes and implied odds, countdown, stake box, settled results, BOT tags |
| Protect | **Plan** | Router-preselected pool and range, amount, cover toggle, `c` slider 1–30% with live premium, tenor by tier, loss chart with and without cover, net amounts, Add LP button |
| Covers | **Positions** | Positions, covers, current payout, Renew, Withdraw |
| Vault | **Vault** | Vault health, inflows split (premiums vs rake), subsidies, coverage ratio |
| (new) | **Calibration** | "Why our first pricing failed, and what fixed it": v1 vs v2 per tier and tenor, live coverage ratio |

**Add LP transaction** (built client-side with the Meteora DLMM SDK, `cluster: "devnet"`):

1. Compute budget.
2. Transfer the 0.15% swap fee to the treasury (checked by the backend before it cosigns).
3. Swap tUSDC into the token through the DLMM pool, amount from the plan, with `min_out` from the plan.
4. `initializePositionAndAddLiquidityByStrategy`, Spot strategy, at most 60 bins in total.
5. `buy_cover`, if cover is on.

A v0 transaction using an address lookup table created by the team. Signers: the user's wallet, the position keypair (generated client-side), and the quoter (the backend signs last through `/api/submit`). The user's wallet signs first, the backend second.

## 11. Devnet staging

TypeScript scripts in `scripts/`:

1. Create the tUSDC mint (or reuse Parachute's test mint) and a faucet.
2. For each demo market (3 to 5 eligible mainnet tokens): create a test mint, create a DLMM pool against tUSDC at the current mainnet price (bin step 80–100 bps), seed liquidity around the price, and **pre-initialize bin arrays** across ±40%.
3. `initialize` the vault and deposit 50,000 tUSDC as the first underwriter capital.
4. `init_market` for each (mainnet pool, devnet pool) pair.
5. Create the address lookup table.
6. Create the demo bot wallet (labeled "BOT") and fund it with tUSDC.
7. Write `deployments/devnet.json`. The README has a table mapping each test token to the mainnet token it mirrors.

## 12. Demo mode

So that a 3-minute video can show a payout:

- A 10-minute term, enabled only when `DEMO_MODE=true`.
- One market is flagged as the replay market. Its price feed is a recorded window of real CoinGecko minute candles from a mainnet pool that actually crashed, played back in real time. `POST /api/demo/replay` starts the playback from the beginning of the window.
- Entry price, live price and settlement price for that market all come from the replayed series, using the same TWAP rules as every other market. No price is ever edited by hand.
- The UI shows a banner on every related screen: "REPLAY: real data from pool <address>, <UTC start> to <UTC end>". Other markets always use live data.
- The replay window (pool address, start and end timestamps) is stored in the repo and listed in the README so a judge can check it against CoinGecko.

## 13. Schedule and done criteria (deadline 23:59 UTC, Dec 15)

| Day | Work | Done when |
| --- | --- | --- |
| Done | M0 fork, M1 data and G0, M2 data layer (eligibility, hard blocks, Hot, refresh policy, call counter, Explore API and page) | Committed; v1 pricing failed validation (6.8) |
| **Dec 13** | Docs diff, tiers, Cover v2 validation per tier and tenor | Done: run 2 (token-level) decided Core 24h ($100 cap), Established none, Emerging 6h, New 1h (6.8) |
| **Dec 14** | Program (Predict + proportional cover), devnet staging, API | All tests in 8.7 pass; deployed to devnet; section 11 scripts run; one Add LP with cover, one round settled, one cover settled |
| **Dec 15** | Web, bot bettor, README, 3-minute video, deploy | All six pages work with a test wallet, following the README in 2 minutes |

**Try this at the very start of Dec 14:** create a DLMM pool on devnet and open one position with the SDK. If devnet presets are a problem, find out early.

## 14. Cut order

1. Market blend (already β = 0: drop the displayed number).
2. Best-pool router: Plan uses the pool the user clicked.
3. Trial 24h Core tenor.
4. Subsidy (the rake still flows into the vault).
5. Predict on many tokens: keep SOL and 2 tokens.
6. Cover in paper mode: quotes and settlements written on-chain as memos.

## 15. Out of scope

Real mainnet funds, Jupiter, WebSocket, auto-renewal of cover, automatic range rebalancing, multi-position ranges, reading liquidity shares onchain, oracle decentralization, profit sharing for LPs.

## 16. README must include

- "How CoinGecko API is used": the table from section 7, with which number uses which endpoint.
- "How Solana is used": the program, the bundled transaction, the keeper.
- "How Safliq makes money": 0.15% of LP swaps (entry and exit), 10% of each premium, and the 20% Predict rake into the vault.
- "Limits": the 50,000 tUSDC team seed and the team as sole underwriter, the bootstrap allowance (6.11), the exit-fee limitation (8.8), and the BOT wallet and how its bets are tagged.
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
- [x] The DLMM position account layout: offsets of the `lb_pair` and `owner` fields (read from the IDL). *Checked 2026-12-13 in @meteora-ag/dlmm 1.9.14: PositionV2 (bytemuck) discriminator [117,176,212,199,245,180,133,182], `lb_pair` @8, `owner` @40.*
- [x] The SDK function that returns the per-bin allocation for the Spot strategy. *Checked in @meteora-ag/dlmm 1.9.14 source: `toAmountsBothSideByStrategy(..., StrategyType.Spot)`: USDC equal over [min, active], token over [active+1, max] weighted 1/p (equal USD per bin). Mirrored in `pricing.SpotPosition`.*
- [x] Devnet pool-creation presets and which pool-creation function currently works. *Checked 2026-12-13 on a local validator with the DLMM program cloned from devnet: `createCustomizablePermissionlessLbPair` (bin step 80, fee 30 bps, no preset) works when the creator holds both token X and token Y (error 6060 "token launch proof" otherwise).*
- [ ] The size of the bundled transaction with the lookup table.
- [ ] The signing order (wallet first, backend second) with the wallet in use.
- [ ] Both hackathons' rules on reusing code.
