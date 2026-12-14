package market

import (
	"context"
	"fmt"
	"math"
	"time"

	"safliq/backend/pricing"
)

// New-token Predict (user decision 2026-12-14, docs/decisions.md): besides
// the core tokens (SPEC 6A thresholds), Predict opens rounds on young tokens
// that pass the hard blocks and a lower floor. Rounds still settle on the
// 5-minute TWAP of a reference pool (CoinGecko OHLCV), never a single tick.
const (
	NewTokenMinMcapUSD    = 500_000 // user-approved default, 2026-12-14
	NewTokenMinVol24USD   = 250_000 // summed over the token's reference pools
	NewTokenMinAgeHours   = 1.0     // oldest reference pool
	NewTokenMaxAgeHours   = 7 * 24  // "new": oldest reference pool under 7 days
	NewTokenMaxConcurrent = 6       // new tokens with rounds at the same time (SOL budget)
)

// TokenCheck is the new-token Predict check of one mint, with sources.
type TokenCheck struct {
	Mint       string             `json:"mint"`
	Symbol     string             `json:"symbol"`
	Name       string             `json:"name"`
	Eligible   bool               `json:"eligible"`
	Reasons    []string           `json:"reasons,omitempty"`
	Blocks     []pricing.Block    `json:"blocks,omitempty"`
	McapUSD    *Sourced           `json:"market_cap_usd,omitempty"`
	McapKind   string             `json:"market_cap_kind,omitempty"` // "market_cap" or "fdv" (CoinGecko field used)
	Vol24USD   *Sourced           `json:"volume_24h_usd,omitempty"`
	AgeHours   *Sourced           `json:"age_hours,omitempty"`
	PriceUSD   *Sourced           `json:"price_usd,omitempty"`
	Supply     *Sourced           `json:"supply,omitempty"` // whole tokens, mainnet mint account
	MintAuth   bool               `json:"mint_authority"`   // supply can still grow
	RefPool    string             `json:"ref_pool,omitempty"`
	Thresholds map[string]float64 `json:"thresholds"`
	AsOf       time.Time          `json:"as_of"`
}

// CheckNewToken applies the hard blocks (SPEC 6.1, same rules as LP) and
// the new-token floor to a mint. It returns an error only when data could
// not be fetched; a failed rule is a reason, not an error.
func (d *Deps) CheckNewToken(ctx context.Context, mint string) (TokenCheck, error) {
	now := d.now().UTC()
	c := TokenCheck{Mint: mint, AsOf: now, Thresholds: map[string]float64{
		"min_market_cap_usd": NewTokenMinMcapUSD, "min_volume_24h_usd": NewTokenMinVol24USD,
		"min_age_hours": NewTokenMinAgeHours, "max_age_hours": NewTokenMaxAgeHours}}
	if majors[mint] {
		c.Reasons = append(c.Reasons, "major token: Predict runs it as a core token")
		return c, nil
	}
	// Hard blocks: honeypot flag (CoinGecko token info) and the mint account
	// (mainnet RPC, read only).
	safety := pricing.TokenSafety{MintAccountSource: "solana mainnet getAccountInfo " + mint}
	if t, err := d.CG.TokenInfo(ctx, mint); err != nil {
		return c, fmt.Errorf("token info %s: %w", mint, err)
	} else {
		c.Symbol, c.Name = t.Symbol, t.Name
		safety.IsHoneypot, safety.TokenInfoSource = t.IsHoneypot, t.Prov.Source
	}
	mt, err := d.Chain.Mint(ctx, mint, false)
	if err == nil {
		safety.MintChecked, safety.FreezeAuthority = true, mt.HasFreezeAuthority()
		safety.TransferFee, safety.TransferHook = mt.TransferFee, mt.TransferHook
		c.MintAuth = mt.HasMintAuthority()
		sup := float64(mt.Supply) / math.Pow(10, float64(mt.Decimals))
		c.Supply = &Sourced{Value: sup, Source: mt.Source, AsOf: mt.AsOf}
	}
	c.Blocks = pricing.HardBlocks(safety)
	if len(c.Blocks) > 0 {
		c.Reasons = append(c.Reasons, "hard block: "+c.Blocks[0].Reason)
		return c, nil
	}

	ps, err := d.CG.TokenPools(ctx, mint, 10*time.Minute)
	if err != nil {
		return c, fmt.Errorf("token pools %s: %w", mint, err)
	}
	refs := RefPools(ps, mint, 100)
	if len(refs) == 0 {
		c.Reasons = append(c.Reasons, "no pool against SOL, USDC or USDT")
		return c, nil
	}
	top := refs[0]
	src, at := top.Prov.Source, top.Prov.AsOf
	c.RefPool = top.Address
	var vol float64
	oldest := now
	for _, p := range refs {
		vol += p.VolumeUSD.H24.V
		if !p.PoolCreatedAt.IsZero() && p.PoolCreatedAt.Before(oldest) {
			oldest = p.PoolCreatedAt
		}
	}
	age := now.Sub(oldest).Hours()
	c.Vol24USD = &Sourced{Value: vol, Source: src, AsOf: at}
	c.AgeHours = &Sourced{Value: age, Source: src, AsOf: at}
	price := top.BaseTokenPriceUSD.V
	if top.QuoteMint() == mint {
		price = top.QuoteTokenPriceUSD.V
	}
	if price > 0 {
		c.PriceUSD = &Sourced{Value: price, Source: src, AsOf: at}
	}
	mcap, kind := top.MarketCapUSD.V, "market_cap"
	if top.BaseMint() != mint { // pool market cap fields describe the base token
		mcap, kind = 0, ""
	}
	if mcap <= 0 && top.BaseMint() == mint {
		mcap, kind = top.FDVUSD.V, "fdv"
	}
	if mcap <= 0 && c.Supply != nil && price > 0 {
		mcap, kind, src = price*c.Supply.Value, "price x supply", top.Prov.Source+" x "+c.Supply.Source
	}
	if mcap > 0 {
		c.McapUSD = &Sourced{Value: mcap, Source: src, AsOf: at}
		c.McapKind = kind
	}

	if mcap < NewTokenMinMcapUSD {
		c.Reasons = append(c.Reasons, "market cap "+pricing.USD(mcap)+" < "+pricing.USD(float64(NewTokenMinMcapUSD)))
	}
	if vol < NewTokenMinVol24USD {
		c.Reasons = append(c.Reasons, "24h volume "+pricing.USD(vol)+" < "+pricing.USD(float64(NewTokenMinVol24USD)))
	}
	if age < NewTokenMinAgeHours {
		c.Reasons = append(c.Reasons, fmt.Sprintf("oldest pool %.1fh old < %.0fh", age, NewTokenMinAgeHours))
	}
	if age > NewTokenMaxAgeHours {
		c.Reasons = append(c.Reasons, fmt.Sprintf("not new: oldest pool %.0f days old", age/24))
	}
	c.Eligible = len(c.Reasons) == 0
	return c, nil
}
