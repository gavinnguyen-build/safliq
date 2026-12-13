# Decisions log

Autonomous decisions taken under the CLAUDE.md autonomy rule (user decision 2026-12-13). Each entry: date, choice, reason.

| Date (UTC) | Choice | Reason |
| --- | --- | --- |
| 2026-12-13 | Dead-pool rule replaced by token-level settlement (user decision, option 2): `P_settle` = 15-min TWAP of the token's CoinGecko token OHLCV; full payout only when the token has no candle in the 60 min before expiry; TVL-collapse trigger deleted. One more validation run with the same split. | User instruction. The v2 run showed ~91% of Emerging loss came from emptied SOL/USDC and cbBTC/SOL pools whose tokens did not crash. |
