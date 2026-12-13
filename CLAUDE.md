# CLAUDE.md

Safliq (protected liquidity on Meteora DLMM). Hackathon build, hard deadline **23:59 UTC 15 Dec 2026**. `SPEC.md` is the source of truth. Read it fully before any change. If code and spec disagree, stop and ask.

## What this is

One-click LP into Meteora DLMM long-tail pools with capped loss. The loss beyond a deductible is paid by an underwriter vault. The premium is priced from CoinGecko onchain data. Devnet for funds and transactions, mainnet CoinGecko data for every number.

## Origin

The repo starts as a copy of Parachute (liquidation cover): Anchor program, Go keeper/API, Next.js web. We reuse the code only.

- New repo, new program ID, crate renamed to `safliq`. Never touch or redeploy the Parachute deployment.
- Keep: vault, LP shares, deposit/withdraw, collateral lock at purchase, 30% NAV lock cap, platform fee tiers, LiteSVM test harness, Go service skeleton, web shell and wallet wiring.
- Remove: onchain pricing (reflection principle), touch logic, `expire_cover`, long/short, Pyth reader.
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

Follow the milestones in SPEC section 13: M0 fork, M1 data and gate G0, M2 pricing and backtest, M3 program, M4 devnet and transaction, M5 web, M6 submission.

- **G0 is a real gate.** After `cmd/gate` prints its table, stop and report the result. Do not start M3 until the user says go.
- **G0 gets one rerun** after the Dec 13 spec fixes (SPEC 6.9). Never change a pricing constant to make G0 pass; constants move only on the backtest training split. If the rerun fails, the fallback (Safliq Lens) is the plan.
- Finish and verify one milestone before starting the next. Report against its "done when" line.
- When behind, cut in the order of SPEC section 14. Propose the cut, do not decide alone.

## Invariants (never break)

1. **Full collateral.** `vault.locked` equals the sum of `coverage` over `Active` covers, and the vault token balance is at least `locked`. No pro-rata payouts anywhere.
2. **Payout formula** is exactly `coverage * clamp(k1 - price, 0, k1 - k2) / (k1 - k2)`, `u128` intermediate, round down. Same formula in Rust, Go and TypeScript, with shared test vectors.
3. **One pricing function.** Live quotes and the backtest call the same Go code in `pricing/`. No second implementation, no notebook-only logic.
4. **Mainnet numbers only.** Every market number (price, volume, TVL, holders, settlement) comes from the mainnet pool via CoinGecko. Pool parameters (base fee, bin step) and mint data (authorities, Token-2022 extensions) come from mainnet accounts over read-only RPC. No other third-party API, Meteora's included, with one narrow exception: when no RPC serves `getProgramAccounts`, the cohort's list of pool *addresses* may come from Meteora's pool list (`dlmm.datapi.meteora.ag/pools`). Addresses only: no number from it is read, and each address is owner-checked as a DLMM `lb_pair` over RPC (SPEC 7, user decision 2026-12-13). The devnet pool price is never used for pricing, settlement or IL.
5. **Provenance.** Every number the API returns carries `source` (CoinGecko endpoint path) and `as_of`. The UI shows it.
6. **No invented data.** No mock prices, no hardcoded sample responses outside test fixtures. If an endpoint fails, surface the error.
7. **No hand-edited prices, ever.** Fabricated results disqualify the entry. Demo mode replays a recorded window of real CoinGecko candles on the one flagged replay market, only when `DEMO_MODE=true`, with the REPLAY banner showing the source pool and time range.
8. **Secrets.** The CoinGecko key, oracle key and quoter key live in backend env only. Never in `web/`, never committed. Keep `.env.example` current.
9. **Devnet only.** No mainnet transactions, no Jupiter. Read-only mainnet RPC calls are allowed only to read mint accounts and DLMM `lb_pair` accounts (SPEC section 3).
10. **Hard blocks are absolute.** A blocked token never gets a quote, a cover or an Add LP transaction. The backend re-checks before cosigning.
11. **Hot is ranking only.** The heat score (SPEC 6.10) drives the Hot filter tab and its sort order. It never changes a premium, an eligibility check or a block, and cards carry no Hot badge.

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
3. If reality differs from the spec, stop and report before working around it.

Do not guess account offsets or response field names.

## Testing

- Program: all tests in SPEC section 8.7 must pass before any devnet deploy.
- Pricing: unit tests for `V(P)`, `K1`, `C`, payout and premium against hand-computed vectors. Put the vectors in a JSON file shared by the Rust, Go and TypeScript tests.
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
