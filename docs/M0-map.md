# M0: Parachute codebase against SPEC 8.1, 8.2, 9 and 10

Source: Parachute at commit `6633d9d`, tracked files only (`git archive`, so
`.keys/` and `_keys.zip` were not copied). Nothing has been deleted yet.

## Program `programs/safliq` (was `programs/parachute`)

| Item | Verdict | Notes |
| --- | --- | --- |
| `initialize` | change | Add `quoter: Pubkey`, `per_market_cap_bps: u16` (SPEC 8.3/8.4) |
| `set_params` (admin) | change | Drop `sigma_bps`; keep fee and cap params, add `quoter`, `per_market_cap_bps` |
| `faucet` (tUSDC mint authority) | keep | SPEC 11.1 "reuse Parachute's test mint and faucet" |
| `deposit`, `withdraw`, LP shares | keep | SPEC 8.1. Withdraw already enforces `nav - amount >= total_locked` |
| `Config` account | change | Becomes the `Vault` of SPEC 8.3: add `quoter`, `per_market_cap_bps`; drop `price`, `price_ts`, `sigma_bps` |
| 30% NAV lock cap (`max_util_bps`) | keep | SPEC 8.1 |
| `TraderStats` + `fee_bps_for_volume` (10/7.5/5% tiers) | keep | SPEC 6.4, 8.1 |
| `update_price` | change | Per `Market`, display only (SPEC 8.4) |
| `buy_cover` | change | New args `(entry_price, k1, k2, coverage, premium, expiry_ts)`, quoter co-signer, DLMM position check, market cap (SPEC 8.5). Keep collateral lock, fee split, `TraderStats` update |
| `pricing.rs` (reflection principle) | remove | SPEC 8.2: pricing is offchain |
| `DIRECTION_BELOW/ABOVE` (long/short) | remove | SPEC 8.2 |
| touch logic in `settle_cover` | remove | Replaced by the put-spread payout against `SettlementPrice` (SPEC 8.6) |
| `settle_cover_pyth`, `pyth.rs` | remove | SPEC: no Pyth reader |
| `expire_cover` | remove | Merged into `settle_cover` (SPEC 8.2) |
| `claim_fees` | keep | Treasury fee claim, unchanged |
| `Cover` account | change | Fields of SPEC 8.3; keep the id-based seed scheme `["cover", id]`; status gains `Void` |
| `Market`, `SettlementPrice`, `init_market`, `post_settlement_price` | new | SPEC 8.3/8.4 |
| `tests/test_flow.rs` (LiteSVM harness) | keep harness, change tests | Harness kept; tests rewritten to SPEC 8.7 |

## Backend `backend/` (Go)

| Item | Verdict | Notes |
| --- | --- | --- |
| `cmd/safliq` (was `cmd/parachute`) service skeleton, health API | keep | Routes replaced by SPEC 9 table |
| `internal/keeper` | change | Pyth source removed; CoinGecko prices per market; 5-minute TVL snapshots; settlement at 300 s grid points (SPEC 9). Keep `send` (priority fee, retry) |
| demo "shock" (moves the pushed price by hand) | remove | Violates invariant 7 (no hand-edited prices); replaced by REPLAY of real candles (SPEC 12) |
| `internal/pyth` | remove | SPEC 9: replace Pyth with CoinGecko |
| `internal/program` (instruction builders vs IDL) | change | Rebuilt from the new IDL; keep the IDL-checked test pattern |
| `internal/indexer` (activity history, LP P&L) | keep, change | Event decoding updated to the new events; useful for Positions and Vault |
| `internal/venues` (Jupiter Perps, Phoenix import) | remove | Out of scope; Jupiter is forbidden (invariant 9) |
| `cmd/setup`, `cmd/admin` | change | Setup becomes vault + markets init (SPEC 11.3/11.4); admin keeps status/claim-fees |
| `coingecko/`, `pricing/`, `market/`, `mintcheck/`, `cmd/gate` | new (M1) | |
| `meteora/` | new (M1), pending decision | Fee rate only; CoinGecko returns `pool_fee_percentage = null` |

## Web `web/` (Next.js 16)

| Parachute | Becomes | Verdict |
| --- | --- | --- |
| `Markets.tsx` + `Chart.tsx` | Explore | change |
| `Protect.tsx` | Plan | change |
| `Covers.tsx`, `CoverTable.tsx`, `ActivityTable.tsx` | Positions | change |
| `Vault.tsx` | Vault | keep, add health panel |
| (none) | Calibration | new |
| `ImportPosition.tsx` (perp import) | | remove |
| `providers.tsx`, `demoWallet.ts`, wallet wiring | | keep |
| `lib/program.ts`, `lib/idl.json` | | change: new IDL, `buy_cover` builder |
| `lib/pricing.ts` (client reflection pricing) | | remove; payout formula in TS with shared vectors |
| `lib/i18n.ts` (vi/en) | | change: English UI copy only (CLAUDE.md) |
| `scripts/e2e*.ts`, `seed-devnet.ts` | | change: move devnet staging to `scripts/` (SPEC 11) |
| `Monogram.tsx`, `globals.css` | | change: Safliq brand (Satoshi, #836EF9 on #0B0712, hexagon S) |
