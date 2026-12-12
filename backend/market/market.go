// Package market assembles pricing inputs for a mainnet pool from CoinGecko
// (plus the mint-extension read and the fee rate), with the provenance of
// every number. cmd/gate, the API and cmd/backtest all use it, so a quote is
// built the same way everywhere.
package market

import (
	"context"
	"fmt"
	"math"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/meteora"
	"safliq/backend/mintcheck"
	"safliq/backend/pricing"
)

// Quote-side majors: when the base token is one of these and the quote
// token is not, the long-tail token is the quote token.
var majors = map[string]bool{
	"So11111111111111111111111111111111111111112":  true, // wSOL
	"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v": true, // USDC
	"Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB": true, // USDT
}

type Deps struct {
	CG     *coingecko.Client
	Mints  *mintcheck.Checker
	Fees   *meteora.Client
	Params pricing.Params
	// DiagAllowHoneypotUnknown is for cmd/gate analysis only: it treats
	// is_honeypot == "unknown" as not blocking. Never set it in the API.
	DiagAllowHoneypotUnknown bool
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
	Mint       *mintcheck.Result
	Fee        *meteora.Fee
	Series     pricing.Series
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
	v.TokenSide, v.TokenMint = "base", p.BaseMint()
	if majors[p.BaseMint()] && !majors[p.QuoteMint()] {
		v.TokenSide, v.TokenMint = "quote", p.QuoteMint()
	}
	v.AgeHours = now.Sub(p.PoolCreatedAt).Hours()
	put := func(k string, val float64, prov coingecko.Provenance) {
		v.Numbers[k] = Sourced{Value: val, Source: prov.Source, AsOf: prov.AsOf}
	}
	fail := func(what string, err error) { v.Errors = append(v.Errors, fmt.Sprintf("%s: %v", what, err)) }

	// Token info (hard blocks and rug flags).
	if t, err := d.CG.TokenInfo(ctx, v.TokenMint); err != nil {
		fail("token info", err)
	} else {
		v.Token = &t
		v.Symbol = t.Symbol
	}
	// Mint extensions over mainnet RPC (read only).
	if r, err := d.Mints.Check(ctx, v.TokenMint, false); err != nil {
		fail("mint account", err)
	} else {
		v.Mint = &r
	}
	safety := pricing.TokenSafety{}
	if v.Token != nil {
		safety.FreezeAuthority, safety.IsHoneypot, safety.TokenInfoSource = v.Token.FreezeAuthority, v.Token.IsHoneypot, v.Token.Prov.Source
	}
	if v.Mint != nil {
		safety.MintChecked, safety.TransferFee, safety.TransferHook, safety.MintAccountSource = true, v.Mint.TransferFee, v.Mint.TransferHook, v.Mint.Source
	}
	if v.Token != nil || v.Mint != nil {
		v.Blocks = pricing.HardBlocks(safety)
	}
	if d.DiagAllowHoneypotUnknown {
		kept := v.Blocks[:0]
		for _, b := range v.Blocks {
			if !(b.Code == "honeypot" && safety.IsHoneypot != nil && *safety.IsHoneypot == "unknown") {
				kept = append(kept, b)
			}
		}
		v.Blocks = kept
	}
	if v.Blocked() {
		// A blocked token never gets a quote (invariant 10): stop here.
		return v
	}

	// Fee rate (see package meteora for why it is not from CoinGecko).
	if f, err := d.Fees.PoolFee(ctx, p.Address); err != nil {
		fail("fee rate", err)
	} else {
		v.Fee = &f
		v.Numbers["fee_rate"] = Sourced{Value: f.Rate(), Source: f.Source, AsOf: f.AsOf}
	}

	// Pool info: the single-pool endpoint has the quote-side reserve.
	info := p
	if !p.QuoteTokenLiquidityUSD.Valid {
		if full, err := d.CG.Pool(ctx, p.Address); err != nil {
			fail("pool info", err)
		} else {
			info = full
			v.Pool = full
		}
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
	pp := d.Params
	end := v.Series.End() + 60
	p0, ok := v.Series.TWAP(end, pp.TWAPMinutes)
	if !ok {
		fail("twap", fmt.Errorf("no 15-minute TWAP at %d", end))
	}
	put("p0_twap15", p0, prov)

	tvl, vol24, vol6 := info.ReserveUSD, info.VolumeUSD.H24, info.VolumeUSD.H6
	for k, n := range map[string]coingecko.Num{"tvl_usd": tvl, "volume_24h_usd": vol24, "volume_6h_usd": vol6, "quote_reserve_usd": info.QuoteTokenLiquidityUSD} {
		if !n.Valid {
			fail(k, fmt.Errorf("null in %s", info.Prov.Source))
			continue
		}
		put(k, n.V, info.Prov)
	}
	put("age_hours", v.AgeHours, info.Prov)

	m := pricing.Market{P0: p0, TVLUSD: tvl.V, Volume24hUSD: vol24.V, Volume6hUSD: vol6.V,
		AgeHours: v.AgeHours, QuoteReserveUSD: info.QuoteTokenLiquidityUSD.V}
	if v.Fee != nil {
		m.FeeRate = v.Fee.Rate()
	}
	if info.NetBuyVolume.H1.Valid {
		x := info.NetBuyVolume.H1.V
		m.NetBuy1hUSD = &x
		put("net_buy_1h_usd", x, info.Prov)
	}
	if v.Token != nil {
		m.MintAuthority = v.Token.MintAuthority
		if v.Token.GTScore.Valid {
			x := v.Token.GTScore.V
			m.GTScore = &x
		}
		if v.Token.Holders != nil && v.Token.Holders.Distribution.Top10.Valid {
			x := v.Token.Holders.Distribution.Top10.V
			m.Top10Pct = &x
		}
	}
	v.Market = m
	v.Ineligible = pricing.Ineligible(pp, tvl.V, vol24.V, v.AgeHours, v.CandleHrs)
	return v
}

// Spec returns the window spec for a term, shared by own and cohort windows.
func Spec(p pricing.Params, termHours float64, createdAt int64) pricing.WindowSpec {
	s := 1 + float64(p.BinStepBps)/10_000
	return pricing.WindowSpec{
		TermSec: int64(termHours * 3600), StepSec: p.WindowStepSec, TWAPMinutes: p.TWAPMinutes,
		DeadMin: p.DeadMinActive, CreatedAt: createdAt,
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
