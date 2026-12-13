# CLAUDE.md

Safliq (Predict + LP + Cover on Meteora DLMM). Hackathon build, hard deadline **23:59 UTC 15 Dec 2026**. `SPEC.md` is the source of truth. Read it fully before any change. If code and spec disagree, take the conservative reading and log it in `docs/decisions.md`.

## What this is

Three parts feed one vault (SPEC 1, direction fixed Dec 13):

- **Predict:** 15-minute parimutuel price-range rounds. Losing stakes go 80% to the winners and 20% to the vault.
- **LP:** one-click Meteora DLMM LP on any pool that passes the owner check and the hard blocks.
- **Cover:** optional proportional cover. The vault pays `c` (1–30%) of the position's loss at expiry, with tenor by token tier. It is funded by premiums and the Predict rake.

Premiums are priced from CoinGecko onchain data. Devnet holds funds and transactions; every number comes from mainnet CoinGecko data.

## Origin

The repo starts as a copy of Parachute (liquidation cover): Anchor program, Go keeper/API, Next.js web. We reuse the code only.

- New repo, new program ID, crate renamed to `safliq`. Never touch or redeploy the Parachute deployment.
- Keep: vault, LP shares, deposit/withdraw, collateral lock at purchase, 30% NAV lock cap, LiteSVM test harness, Go service skeleton, web shell and wallet wiring.
- Remove: onchain pricing (reflection principle), touch logic, `expire_cover`, long/short, Pyth reader, platform fee tiers (now a flat 10% of premium), the K1/K2 put spread.
- Before deleting or rewriting a Parachute module, read it and reuse what fits. Do not rewrite working code for style.

## Repo map

```
programs/safliq/         Anchor program (Rust)
backend/                 Go: coingecko/, pricing/, keeper/, api/, cmd/gate, cmd/backtest
web/                     Next.js app: Explore, Plan, Positions, Vault, Calibration
scripts/                 TypeScript: devnet staging (mints, DLMM pools, vault, markets, ALT)
deployments/devnet.json  Addresses written by scripts
SPEC.md
```

Build, test and run commands are inherited from Parachute. Read the existing `Anchor.toml`, `Makefile`, `package.json` and Go module before running anything, and record the working commands in this section once confirmed.

Confirmed commands (2026-12-13). Toolchain: rustup (installed with `--no-modify-path`, toolchain pinned by `rust-toolchain.toml` to 1.89.0), Agave CLI 4.x (`cargo-build-sbf`), Anchor CLI 1.2.2 in `~/.cargo/bin`, Go 1.27, Node 20+. Put the tools first on PATH:

```bash
export PATH="$HOME/.cargo/bin:$HOME/.local/share/solana/install/active_release/bin:$PATH"
cargo build-sbf --manifest-path programs/safliq/Cargo.toml   # writes target/deploy/safliq.so
cargo test -p safliq                                         # unit + LiteSVM tests (need the .so)
cd backend && go test ./...                                  # Go tests
cd backend && set -a && . ./.env && set +a && go run ./cmd/gate   # gate G0 (needs COINGECKO_API_KEY)
```

Program ID `a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs`; keypair in `target/deploy/` with a backup in `.keys/` (both gitignored).

## Order of work

Follow the schedule in SPEC section 13: Dec 13 docs, tiers and v2 validation; Dec 14 program (Predict + proportional cover), devnet staging and API; Dec 15 web, bot bettor, README, video, deploy. M0, M1 and the M2 data layer are done.

- G0 and v1 are history (SPEC 6.8, 6.9). Do not rerun or retune them.
- **Cover v2 validation is one shot per tier and tenor** (SPEC 6.8): fit before Dec 6, test Dec 6–13, no model change after seeing the test. A failing tenor falls to the next shorter one; a tier with no passing tenor gets no cover (LP stays open). The result is applied automatically (SPEC 6.8).
- Finish and verify one milestone before starting the next. Report against its "done when" line in `docs/progress.md`.
- When behind, cut in the order of SPEC section 14 and log each cut in `docs/decisions.md`.

**Autonomy rule (user decision 2026-12-13).** Work autonomously to submission without stopping to ask. Decisions the user pre-made are applied as given. For anything not covered, take the more conservative option, log it in `docs/decisions.md` (date, choice, reason), and keep going. Commit and push after every meaningful step. Append a short entry to `docs/progress.md` at the end of each step. The only reasons to stop are the hard limits: never commit secrets, never touch mainnet funds or redeploy Parachute, never change a constant after seeing a test result, never fake numbers (anything unverified is labeled as such in the UI and README). If one would be violated, take the conservative path, log it, and continue.

## Invariants (never break)

1. **Full collateral.** `vault.locked` equals the sum of `coverage` (= `c · V0`) over `Active` covers. The vault token balance is at least `locked + rake_balance`. Cover payouts are never pro-rated. The only pro-rata split is the Predict parimutuel payout, by design. The Predict escrow always holds at least what open and unclaimed bets are owed.
1a. **Subsidies never touch underwriter principal.** They draw only on `rake_balance`, and stop at zero.
2. **Payout formula** is exactly SPEC 5.2: `payout = coverage * (1e6 - v(P)) / 1e6` for `P < P0`, else 0. `v(P)` is the linear interpolation of the quoter-signed 16-point curve; `u128` intermediates, round down. Same formula in Rust, Go and TypeScript, with shared test vectors. Predict split: winners `stake + 0.8 · L · stake / W`, rake `0.2 · L` plus dust; no winner means a full refund.
3. **One pricing function.** Live quotes and the backtest call the same Go code in `pricing/`. No second implementation, no notebook-only logic.
4. **Mainnet numbers only.** Every market number (price, volume, TVL, holders, settlement) comes from the mainnet pool via CoinGecko. Pool parameters (base fee, bin step) and mint data (authorities, Token-2022 extensions) come from mainnet accounts over read-only RPC. No other third-party API, Meteora's included, with one narrow exception: when no RPC serves `getProgramAccounts`, the cohort's list of pool *addresses* may come from Meteora's pool list (`dlmm.datapi.meteora.ag/pools`). Addresses only: no number from it is read, and each address is owner-checked as a DLMM `lb_pair` over RPC (SPEC 7, user decision 2026-12-13). The devnet pool price is never used for pricing, settlement or IL.
5. **Provenance.** Every number the API returns carries `source` (CoinGecko endpoint path) and `as_of`. The UI shows it.
6. **No invented data.** No mock prices, no hardcoded sample responses outside test fixtures. If an endpoint fails, surface the error.
7. **No hand-edited prices, ever.** Fabricated results disqualify the entry. Demo mode replays a recorded window of real CoinGecko candles on the one flagged replay market, only when `DEMO_MODE=true`, with the REPLAY banner showing the source pool and time range.
8. **Secrets.** The CoinGecko key, oracle key and quoter key live in backend env only. Never in `web/`, never committed. Keep `.env.example` current.
9. **Devnet only.** No mainnet transactions, no Jupiter. Read-only mainnet RPC calls are allowed only to read mint accounts and DLMM `lb_pair` accounts (SPEC section 3).
10. **Hard blocks are absolute.** A blocked token never gets a quote, a cover, an Add LP transaction or a Predict round. The backend re-checks before cosigning. A pool under "Cover paused" (SPEC 6.3) gets no new cover or renewal; the backend re-checks that too.
11. **Hot is ranking only.** The heat score (SPEC 6.10) drives the Hot filter tab and its sort order. It never changes a premium, an eligibility check or a block, and cards carry no Hot badge.
12. **Settlement is never a single tick.** Cover uses the 15-minute TWAP, Predict the 5-minute TWAP, both from CoinGecko OHLCV of the mainnet pool. Every demo-bot bet is tagged "BOT" in the UI and the README.

## Conventions

- Prices onchain: `u64`, USD per whole token, scaled by `PRICE_SCALE = 1e12`. Money: tUSDC, 6 decimals. Timestamps: unix seconds, `i64`.
- Expiry sits on a 300 second grid.
- Rust: checked arithmetic everywhere, explicit error codes, no `unwrap` in instruction handlers.
- Go: one rate-limited CoinGecko client with the SQLite cache. No direct HTTP calls elsewhere. Closed minute candles are cached forever.
- Pricing constants live in `backend/pricing/params.go` with a comment saying where each value came from (spec default or backtest).
- Web: transactions are built client-side with the Meteora DLMM SDK (`cluster: "devnet"`). User wallet signs first, backend cosigns in `/api/submit`.
- Code, comments and identifiers in English. UI copy in English.
- Small commits, one concern each.

## Verify before assuming

SPEC section 17 lists facts taken from docs and not yet tested (CoinGecko field names and filters, DLMM position account layout, SDK functions, devnet presets, transaction size, signing order). For each one you depend on:

1. Check the live API response, the IDL, or the SDK source.
2. Tick it in SPEC section 17 with a one-line note of what you found.
3. If reality differs from the spec, take the conservative path, log it in `docs/decisions.md`, and continue.

Do not guess account offsets or response field names.

## Testing

- Program: all tests in SPEC section 8.7 must pass before any devnet deploy.
- Pricing: unit tests for `V(P)`, the 16-point curve, the proportional payout, the Predict split and the premium (with k, blend, subsidy, floor) against hand-computed vectors. Put the vectors in a JSON file shared by the Rust, Go and TypeScript tests.
- Keeper: settlement is idempotent. Test a retry after a failed send.
- Before calling anything done, run it. State what you ran and what it printed.

## Reporting

After each milestone, report: what works, what you ran to check it, what is unverified, what differs from the spec. Say plainly when something is stubbed or untested.

## Do not

- Add features outside SPEC (section 15 lists what is out of scope).
- Add a devnet price-sync bot.
- Put pricing back onchain.
- Change invariants or the payout formula to make a test pass.
- Deploy, airdrop at scale, or rotate keys without being asked.
