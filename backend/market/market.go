// Package market assembles pricing inputs for a mainnet pool from CoinGecko
// (market numbers) and read-only mainnet RPC (mint account and lb_pair
// account, SPEC 3), with the provenance of every number. cmd/gate, the API and cmd/backtest all use it, so a quote is
// built the same way everywhere.
package market

import (
	"context"
	"fmt"
	"math"
	"time"

	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// Quote-side majors: when the base token is one of these and the quote
// token is not, the long-tail token is the quote token.
var majors = map[string]bool{
	"So11111111111111111111111111111111111111112":  true, // wSOL
	"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v": true, // USDC
	"Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB": true, // USDT
}

// tokenSide says which side of the pool is the long-tail token.
func tokenSide(p coingecko.Pool) (side, mint string) {
	if majors[p.BaseMint()] && !majors[p.QuoteMint()] {
		return "quote", p.QuoteMint()
	}
	return "base", p.BaseMint()
}

type Deps struct {
	CG     *coingecko.Client
	Chain  *chain.Client
	Params pricing.Params
	// OwnHistory caps how far back the pool's own minute candles go.
	OwnHistory time.Duration
	Now        func() time.Time
}

func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Sourced is a number with its provenance (CLAUDE.md invariant 5).
type Sourced struct {
	Value  float64   `json:"value"`
	Source string    `json:"source"`
	AsOf   time.Time `json:"as_of"`
}

// View is everything known about one pool at one time.
type View struct {
	Pool       coingecko.Pool
	TokenMint  string
	TokenSide  string // "base" or "quote": which side of the pool the token is
	Symbol     string
	Token      *coingecko.TokenInfo
	Mint       *chain.Mint
	Pair       *chain.LbPair
	MarketHrs  string         // market-hours coin category, "" if none (SPEC 6.1)
	Replay     bool           // the demo replay market: series and P0 from the recorded window (SPEC 12)
	Core       bool           // SOL, a liquid staking token or CoinGecko top 200 (SPEC 6.1 tiers)
	NotDLMM    bool           // lb_pair account is not a DLMM LbPair: drop from the list
	Series     pricing.Series `json:"-"`
	SeriesProv coingecko.Provenance
	CandleHrs  float64
	AgeHours   float64
	Market     pricing.Market
	Blocks     []pricing.Block
	Ineligible []string
	Errors     []string // data that could not be fetched; never filled with defaults
	Numbers    map[string]Sourced
}

func (v *View) Blocked() bool  { return len(v.Blocks) > 0 }
func (v *View) Eligible() bool { return len(v.Ineligible) == 0 && len(v.Errors) == 0 }

type freshKey struct{}

// WithFresh makes Build fetch token info past the cache, for quotes that
// must carry no CoinGecko number older than 60 s (SPEC 6.7).
func WithFresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey{}, true) }

// Load fetches a pool by address.
func (d *Deps) Load(ctx context.Context, addr string) (*View, error) {
	p, err := d.CG.Pool(ctx, addr)
	if err != nil {
		return nil, err
	}
	return d.Build(ctx, p), nil
}

// Build completes a View from pool data (pool info, trending or megafilter).
func (d *Deps) Build(ctx context.Context, p coingecko.Pool) *View {
	now := d.now()
	v := &View{Pool: p, Numbers: map[string]Sourced{}}
	v.TokenSide, v.TokenMint = tokenSide(p)
	v.AgeHours = now.Sub(p.PoolCreatedAt).Hours()
	put := func(k string, val float64, prov coingecko.Provenance) {
		v.Numbers[k] = Sourced{Value: val, Source: prov.Source, AsOf: prov.AsOf}
	}
	fail := func(what string, err error) { v.Errors = append(v.Errors, fmt.Sprintf("%s: %v", what, err)) }

	// Token info (honeypot, holders, coin id).
	tokenInfo := d.CG.TokenInfo
	if ctx.Value(freshKey{}) != nil {
		tokenInfo = func(ctx context.Context, mint string) (coingecko.TokenInfo, error) {
			return d.CG.FreshTokenInfo(ctx, mint)
		}
	}
	if t, err := tokenInfo(ctx, v.TokenMint); err != nil {
		fail("token info", err)
	} else {
		v.Token = &t
		v.Symbol = t.Symbol
	}
	// Mint account over mainnet RPC (read only): authorities, extensions.
	if r, err := d.Chain.Mint(ctx, v.TokenMint, false); err != nil {
		fail("mint account", err)
	} else {
		v.Mint = &r
	}
	safety := pricing.TokenSafety{MintAccountSource: "solana mainnet getAccountInfo " + v.TokenMint}
	if v.Token != nil {
		safety.IsHoneypot, safety.TokenInfoSource = v.Token.IsHoneypot, v.Token.Prov.Source
	}
	if v.Mint != nil {
		safety.MintChecked, safety.FreezeAuthority = true, v.Mint.HasFreezeAuthority()
		safety.TransferFee, safety.TransferHook = v.Mint.TransferFee, v.Mint.TransferHook
	}
	v.Blocks = pricing.HardBlocks(safety)
	if v.Blocked() {
		// A blocked token never gets a quote (invariant 10): stop here.
		return v
	}

	// Market hours (SPEC 6.1): from the coin's CoinGecko categories. A token
	// with no CoinGecko coin id has no categories to check.
	if v.Token != nil && v.Token.CoinID != nil && *v.Token.CoinID != "" {
		if co, err := d.CG.Coin(ctx, *v.Token.CoinID); err != nil {
			fail("coin categories", err)
		} else {
			v.MarketHrs = pricing.MarketHours(co.Categories)
			v.Core = pricing.IsCore(v.TokenMint, co.Categories, co.Rank)
		}
	} else {
		v.Core = pricing.IsCore(v.TokenMint, nil, nil)
	}

	// Pool parameters from the mainnet lb_pair account (SPEC 3.2). A pool
	// whose account is not a DLMM LbPair is not a DLMM pool (SPEC 6.1).
	if lp, err := d.Chain.LbPair(ctx, p.Address); err != nil {
		if chain.IsNotDLMM(err) {
			v.NotDLMM = true
			return v
		}
		fail("lb_pair", err)
	} else {
		v.Pair = &lp
		v.Numbers["fee_rate"] = Sourced{Value: lp.BaseFee(), Source: lp.Source, AsOf: lp.AsOf}
		v.Numbers["bin_step"] = Sourced{Value: float64(lp.BinStep), Source: lp.Source, AsOf: lp.AsOf}
	}

	// Pool info: the single-pool and multi endpoints carry the quote-side reserve.
	info := p
	if !p.QuoteTokenLiquidityUSD.Valid {
		if full, err := d.CG.Pool(ctx, p.Address); err != nil {
			fail("pool info", err)
		} else {
			info = full
			v.Pool = full
		}
	}
	tvl, vol24, vol6 := info.ReserveUSD, info.VolumeUSD.H24, info.VolumeUSD.H6
	for k, n := range map[string]coingecko.Num{"tvl_usd": tvl, "volume_24h_usd": vol24, "volume_6h_usd": vol6, "quote_reserve_usd": info.QuoteTokenLiquidityUSD} {
		if !n.Valid {
			fail(k, fmt.Errorf("null in %s", info.Prov.Source))
			continue
		}
		put(k, n.V, info.Prov)
	}
	put("volume_1h_usd", info.VolumeUSD.H1.V, info.Prov)
	put("age_hours", v.AgeHours, info.Prov)
	pp := d.Params

	// Cheap eligibility first: in the scan, candles are fetched only for
	// pools that can still be eligible (SPEC 7). A single-pool quote (Plan)
	// goes on: LP stays open on every unblocked pool, so it needs P0 and the
	// LP plan even when cover is unavailable.
	if pre := pricing.Ineligible(pp, tvl.V, vol24.V, v.AgeHours, math.Inf(1), v.MarketHrs); len(pre) > 0 && ctx.Value(freshKey{}) == nil {
		v.Ineligible = pre
		return v
	}

	// Own minute candles.
	hist := d.OwnHistory
	if hist == 0 {
		hist = 14 * 24 * time.Hour
	}
	from := now.Add(-hist).Unix()
	if c := p.PoolCreatedAt.Unix(); c > from {
		from = c
	}
	cs, prov, err := d.CG.MinuteCandles(ctx, p.Address, v.TokenSide, from, now.Unix())
	if err != nil {
		fail("minute candles", err)
	}
	v.SeriesProv = prov
	v.Series = pricing.NewSeries(toPricing(cs), from, now.Unix())
	if ft := v.Series.FirstTrade(); ft >= 0 {
		v.CandleHrs = float64(v.Series.End()+60-ft) / 3600
	}

	// P0: 15-minute TWAP ending at the last trusted minute.
	end := v.Series.End() + 60
	p0, ok := v.Series.TWAP(end, pp.TWAPMinutes)
	if !ok {
		fail("twap", fmt.Errorf("no 15-minute TWAP at %d", end))
	}
	put("p0_twap15", p0, prov)

	m := pricing.Market{P0: p0, TVLUSD: tvl.V, Volume24hUSD: vol24.V, Volume6hUSD: vol6.V,
		QuoteReserveUSD: info.QuoteTokenLiquidityUSD.V}
	if v.Pair != nil {
		m.FeeRate = v.Pair.BaseFee()
	}
	if v.Mint != nil {
		m.MintAuthority = v.Mint.HasMintAuthority()
	}
	if info.NetBuyVolume.H1.Valid {
		x := info.NetBuyVolume.H1.V
		m.NetBuy1hUSD = &x
		put("net_buy_1h_usd", x, info.Prov)
	}
	if v.Token != nil {
		if v.Token.Holders != nil && v.Token.Holders.Distribution.Top10.Valid {
			x := v.Token.Holders.Distribution.Top10.V
			m.Top10Pct = &x
			put("top10_pct", x, v.Token.Prov)
		}
	}
	v.Market = m
	v.Ineligible = pricing.Ineligible(pp, tvl.V, vol24.V, v.AgeHours, v.CandleHrs, v.MarketHrs)
	return v
}

// Spec returns the window spec for a term, shared by own and cohort windows.
func Spec(p pricing.Params, termHours float64, createdAt int64) pricing.WindowSpec {
	s := 1 + float64(p.BinStepBps)/10_000
	return pricing.WindowSpec{
		TermSec: int64(termHours * 3600), StepSec: p.WindowStepSec, TWAPMinutes: p.TWAPMinutes,
		DeadAfter: p.DeadLookaheadSec, CreatedAt: createdAt,
		MinAgeSec: int64(p.MinAgeHours * 3600), MinHistSec: int64(p.MinCandleHours * 3600),
		MinVol24h: p.MinVolume24hUSD,
		RangeLo:   math.Pow(s, -float64(p.BinsBelow)), RangeHi: math.Pow(s, float64(p.BinsAbove)),
	}
}

// OwnWindows are the pool's own historical windows for a term.
func (v *View) OwnWindows(p pricing.Params, termHours float64) []pricing.Window {
	return pricing.Windows(v.Series, Spec(p, termHours, v.Pool.PoolCreatedAt.Unix()))
}

func toPricing(cs []coingecko.Candle) []pricing.Candle {
	out := make([]pricing.Candle, len(cs))
	for i, c := range cs {
		out[i] = pricing.Candle{TS: c.TS, Close: c.Close, Volume: c.Volume}
	}
	return out
}
