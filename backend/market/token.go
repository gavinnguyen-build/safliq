package market

import (
	"context"
	"fmt"
	"sort"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// Token-level settlement (SPEC 5.3, 5.4; user decision 2026-12-13).
//
// The user's rule settles on the token's price from CoinGecko token OHLCV
// (/onchain/networks/solana/tokens/{mint}/ohlcv/minute), which aggregates the
// token's top pool. Checked live 2026-12-13: for SOL that top pool is a fake
// "MONERO / SOL" Raydium CLMM pool reporting $1.7B of reserve, and the
// endpoint returns no candle for SOL before that pool existed (Dec 9). So the
// endpoint cannot price history and its pool choice can be gamed. Safliq
// takes the same thing (the OHLCV of the token's top pool) with a pool choice
// that a fake token cannot win: RefPools below. Logged in docs/decisions.md.

// RefPools picks the token's reference pools from /tokens/{mint}/pools: pools
// whose other side is a major (wSOL, USDC, USDT) other than the token itself,
// by reported reserve, highest first, at most n. A fake token paired with SOL
// can only become the reference pool of that fake token, never of SOL.
func RefPools(ps []coingecko.Pool, mint string, n int) []coingecko.Pool {
	var out []coingecko.Pool
	for _, p := range ps {
		other := ""
		switch mint {
		case p.BaseMint():
			other = p.QuoteMint()
		case p.QuoteMint():
			other = p.BaseMint()
		default:
			continue
		}
		if other == mint || !majors[other] {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReserveUSD.V > out[j].ReserveUSD.V })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// TokenRefPools fetches the token's pools and returns its reference pools.
func (d *Deps) TokenRefPools(ctx context.Context, mint string, ttl time.Duration) ([]coingecko.Pool, error) {
	ps, err := d.CG.TokenPools(ctx, mint, ttl)
	if err != nil {
		return nil, fmt.Errorf("token pools %s: %w", mint, err)
	}
	return RefPools(ps, mint, d.Params.RefPoolsPerToken), nil
}

// settleSeries returns the token's USD price series from its reference
// pools over [from, to], skipping the pool itself (it is always the last
// source in pricing.StateWindows).
func (d *Deps) settleSeries(ctx context.Context, self, mint string, from, to int64) ([]pricing.Series, []string, error) {
	refs, err := d.TokenRefPools(ctx, mint, 24*time.Hour)
	if err != nil {
		return nil, nil, err
	}
	var out []pricing.Series
	var names []string
	for _, r := range refs {
		if r.Address == self {
			continue
		}
		cs, _, err := d.CG.MinuteCandles(ctx, r.Address, mint, from, to)
		if err != nil {
			return nil, nil, fmt.Errorf("reference pool %s candles: %w", r.Address, err)
		}
		out = append(out, pricing.NewSeries(toPricing(cs), from, to))
		names = append(names, r.Address)
	}
	return out, names, nil
}

// CoreTokens lists the Core-tier tokens with a Solana mint (SPEC 6.1): SOL,
// the CoinGecko "Liquid Staking Tokens" category, and the top 200 by market
// cap.
func (d *Deps) CoreTokens(ctx context.Context) (map[string]string, []string, error) {
	mints, prov, err := d.CG.CoinSolanaMints(ctx)
	if err != nil {
		return nil, nil, err
	}
	srcs := []string{prov.Source}
	out := map[string]string{pricing.SOLMint: "solana"}
	top, p1, err := d.CG.CoinsMarkets(ctx, "", 1, 250)
	if err != nil {
		return nil, nil, err
	}
	srcs = append(srcs, p1.Source)
	for _, c := range top {
		if c.Rank != nil && *c.Rank <= 200 {
			if m := mints[c.ID]; m != "" {
				out[m] = c.ID
			}
		}
	}
	for page := 1; page <= 2; page++ {
		lst, p2, err := d.CG.CoinsMarkets(ctx, "liquid-staking-tokens", page, 250)
		if err != nil {
			return nil, nil, err
		}
		srcs = append(srcs, p2.Source)
		for _, c := range lst {
			if m := mints[c.ID]; m != "" {
				out[m] = c.ID
			}
		}
		if len(lst) < 250 {
			break
		}
	}
	return out, srcs, nil
}

// CorePools returns the main Meteora DLMM pools of the Core tokens: from
// each token's pool list, Meteora pools against a major, highest reserve
// first, at most perToken. The DLMM owner check runs later in BuildSample.
func (d *Deps) CorePools(ctx context.Context, perToken int, minReserve float64) ([]coingecko.Pool, []string, error) {
	toks, srcs, err := d.CoreTokens(ctx)
	if err != nil {
		return nil, nil, err
	}
	var mints []string
	for m := range toks {
		mints = append(mints, m)
	}
	sort.Strings(mints)
	seen := map[string]bool{}
	var out []coingecko.Pool
	for _, m := range mints {
		ps, err := d.CG.TokenPools(ctx, m, 24*time.Hour)
		if err != nil {
			return nil, nil, fmt.Errorf("core token pools %s: %w", m, err)
		}
		var met []coingecko.Pool
		for _, p := range ps {
			if p.DexID == coingecko.DexMeteoraDLMM {
				met = append(met, p)
			}
		}
		n := 0
		for _, p := range RefPools(met, m, len(met)) {
			if n >= perToken || p.ReserveUSD.V < minReserve || seen[p.Address] {
				continue
			}
			seen[p.Address] = true
			out = append(out, p)
			n++
		}
	}
	srcs = append(srcs, "/onchain/networks/solana/tokens/{mint}/pools?page=1")
	return out, srcs, nil
}
