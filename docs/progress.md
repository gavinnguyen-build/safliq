# Progress log

One entry per step (what shipped, what was cut, test results, links).

## 2026-12-13 — Cover v2 first validation (pool-level dead rule)

- Shipped: Cover v2 pricing (`backend/pricing/cover.go`, `state.go`, `predict.go`), shared vectors (`vectors/cover.json`), one-shot validation `cmd/validate`. Commits 960daf1, f734855.
- Result: only Established passed (12h, LR 0.36, 4 pools). Emerging failed (LR 10.4 / 5.9), New failed (1.03), Core had no test windows.
- Superseded by the token-level rerun (user decision, option 2).
