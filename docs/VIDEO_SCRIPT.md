# Safliq: 3-minute video script

Setup before recording:

- `DEMO_MODE=true` on the API.
- A devnet wallet with SOL, or `NEXT_PUBLIC_DEMO_WALLET` set to a throwaway key.
- Browser at 1440×900.
- Start the replay **right before shot 5**: `curl -XPOST $API/api/demo/replay`. The cover must be bought within 3 minutes of the start; from 23:23 replayed time the real drop triggers Cover paused.
- The replay cover settles about 11–12 minutes after purchase. Record shots 5 and 9 as separate takes, or keep the timer running and cut.

Total target: 2:55.

| # | Time | Screen | Action | Voice-over |
| --- | --- | --- | --- | --- |
| 1 | 0:00–0:15 | Explore | Slow scroll over the cards; hover a TVL number to show its source tooltip. | "Safliq puts three things on Meteora DLMM: price predictions, one-click liquidity, and cover for that liquidity. Every number here is live mainnet data from the CoinGecko onchain API. Hover any number to see the endpoint and when it was fetched." |
| 2 | 0:15–0:30 | Explore tabs | Click Protectable, then Blocked, then Hot. | "Pools are ranked by net APR after cover. Hard blocks are absolute: a honeypot, a freeze authority or a transfer hook gets no quote at all. Hot is only a ranking." |
| 3 | 0:30–0:50 | Calibration | Show the four tier cards, then the table. | "Cover tenors are not guessed. Each tier was tested once, out of sample: fit before December 6th, tested on the week after. Core gets 24 hours, Emerging 6, New 1 hour. Established failed, so it gets no cover and LP stays open. Our first model failed this test too, and we show that here." |
| 4 | 0:50–1:15 | Predict (SOL) | Pick a range, bet $10, then point at a BOT tag. | "Predict runs 15-minute rounds on where SOL closes. Ranges come from the last day's volatility on CoinGecko minute candles, and settlement is a 5-minute TWAP, never a single tick. Winners split 80% of the losing side; 20% goes to the cover vault. The team's demo bettor is always tagged BOT." |
| 5 | 1:15–1:45 | Explore → replay market → Plan | Click "Open the replay market", point at the REPLAY banner, move the c slider, then press Add with cover. | "For the demo, this one market replays a real crash: the cNFTs pool on September 29th, real CoinGecko candles played back in real time. You pick how much of your loss is covered, up to 30%. One click swaps half into the token, opens a Spot position, and buys cover. Our backend re-checks the price and co-signs as the quoter." |
| 6 | 1:45–2:00 | Positions | Show the Active cover and the live payout estimate. | "The coverage is locked in the vault at purchase. The payout is a share of your actual loss below entry, from the same formula in Rust, Go and TypeScript." |
| 7 | 2:00–2:15 | Plan (replay), 3+ min into the replay | Show "Cover paused: price fell more than 10% in the last hour". | "As the real crash starts, new cover pauses automatically, so nobody can buy cover on a falling knife." |
| 8 | 2:15–2:30 | Vault | Show NAV, Locked, Rake earned, Coverage ratio. | "Underwriters deposit into one vault. It earns premiums and the Predict rake. It never locks more than 30% of NAV, and subsidies only ever come from the rake." |
| 9 | 2:30–2:50 | Positions after expiry | Show status Paid, the payout, and the settlement line (REPLAY source, TWAP window). | "At expiry the keeper posts the 15-minute TWAP from the recording, and the program pays out. Here it paid this much on $90 of cover, from real data." |
| 10 | 2:50–2:55 | Explore | End card with the logo and "Data by CoinGecko". | "Safliq. Long-tail liquidity, priced from CoinGecko, settled on Solana." |

Notes:

- Say "devnet" once (shot 5): funds are test USDC; prices are mainnet.
- Do not show the terminal or the `.env` file.
- If a round has not settled during recording, show a past settled round in the Rounds table (shot 4) instead.
