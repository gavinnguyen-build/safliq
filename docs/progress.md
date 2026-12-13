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
