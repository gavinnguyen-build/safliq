package market

import (
	"context"
	"fmt"
	"math"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// Settlement is a live settlement price with its evidence (SPEC 5.3, 5.4).
type Settlement struct {
	Price    float64   `json:"price_usd"` // 0 when dead
	Dead     bool      `json:"dead"`
	Source   string    `json:"source"` // pool whose OHLCV set the price
	Sources  []string  `json:"sources_checked"`
	Minutes  int       `json:"twap_minutes"`
	At       int64     `json:"at"`
	AsOf     time.Time `json:"as_of"`
	Evidence string    `json:"evidence"`
}

// CoverSettlement applies the token-level rule at expiry: the 15-minute TWAP
// of the first of the token's reference pools (then the cover's own pool)
// that traded in the 60 minutes before expiry; dead (price 0) when none did.
func (d *Deps) CoverSettlement(ctx context.Context, pool, mint string, expiry int64) (Settlement, error) {
	return d.tokenTWAP(ctx, pool, mint, expiry, d.Params.TWAPMinutes, d.Params.DeadNoPriceSec)
}

// RoundSettlement is the Predict price: the 5-minute TWAP of the token's
// deepest reference pool ending at close (SPEC 6A). If it did not trade in
// those 5 minutes, the close of its last traded candle within the hour.
//
// first is the pool the round's ranges were set on (RoundRanges takes the
// first reference pool that was trading at open); it is tried first so the
// round opens and closes on the same pool.
func (d *Deps) RoundSettlement(ctx context.Context, mint string, close int64, first string) (Settlement, error) {
	return d.tokenTWAP(ctx, "", mint, close, 5, 3600, first)
}

func (d *Deps) tokenTWAP(ctx context.Context, own, mint string, end int64, minutes int, noPrice int64, first ...string) (Settlement, error) {
	refs, err := d.TokenRefPools(ctx, mint, 10*time.Minute)
	if err != nil {
		return Settlement{}, err
	}
	var pools []string
	if len(first) > 0 && first[0] != "" {
		pools = append(pools, first[0])
	}
	for _, r := range refs {
		if r.Address != own && (len(first) == 0 || r.Address != first[0]) {
			pools = append(pools, r.Address)
		}
	}
	if own != "" {
		pools = append(pools, own)
	}
	if len(pools) == 0 {
		return Settlement{}, fmt.Errorf("no reference pool for %s", mint)
	}
	from := end - noPrice - 60*int64(minutes)
	st := Settlement{Sources: pools, Minutes: minutes, At: end, AsOf: time.Now().UTC()}
	var series []pricing.Series
	for _, p := range pools {
		cs, _, err := d.CG.MinuteCandles(ctx, p, mint, from, end-60)
		if err != nil {
			return Settlement{}, err
		}
		series = append(series, pricing.NewSeries(toPricing(cs), from, end-60))
	}
	for i, s := range series {
		if !s.TradedIn(end-noPrice, end) {
			continue
		}
		p, ok := s.TWAP(end, minutes)
		if !ok || p <= 0 || math.IsNaN(p) {
			continue
		}
		st.Price, st.Source = p, "/onchain/networks/solana/pools/"+pools[i]+"/ohlcv/minute?token="+mint
		st.Evidence = fmt.Sprintf("%d-minute TWAP of %s ending %s", minutes, pools[i], time.Unix(end, 0).UTC().Format(time.RFC3339))
		return st, nil
	}
	st.Dead = true
	st.Evidence = fmt.Sprintf("no trade in any of %d pools in the %d minutes before %s", len(pools), noPrice/60, time.Unix(end, 0).UTC().Format(time.RFC3339))
	return st, nil
}

// RoundRanges computes P_ref (5-minute TWAP at open) and the 7 edges at
// P_ref * exp(k * sigma15), k = -1.5, -1, -0.5, 0, 0.5, 1, 1.5, where
// sigma15 is the std of 1-minute log returns over 24h times sqrt(15).
func (d *Deps) RoundRanges(ctx context.Context, mint string, open int64) (pref, sigma15 float64, edges [7]float64, src string, err error) {
	refs, err := d.TokenRefPools(ctx, mint, 10*time.Minute)
	if err != nil || len(refs) == 0 {
		return 0, 0, edges, "", fmt.Errorf("reference pool for %s: %v", mint, err)
	}
	// The first reference pool that traded in the 15 minutes before open:
	// a quiet pool's TWAP would be its last trade carried forward.
	from := open - 86_400
	var pool string
	var s pricing.Series
	for _, r := range refs {
		cs, _, err := d.CG.MinuteCandles(ctx, r.Address, mint, from, open-60)
		if err != nil {
			return 0, 0, edges, "", err
		}
		x := pricing.NewSeries(toPricing(cs), from, open-60)
		if x.TradedIn(open-900, open) {
			pool, s = r.Address, x
			break
		}
	}
	if pool == "" {
		return 0, 0, edges, "", fmt.Errorf("no reference pool of %s traded in the 15 minutes before %d", mint, open)
	}
	p, ok := s.TWAP(open, 5)
	if !ok || p <= 0 {
		return 0, 0, edges, "", fmt.Errorf("no 5-minute TWAP for %s at %d", pool, open)
	}
	f, ok := pricing.FeaturesAt(s, open, from-1)
	if !ok || f.Sigma <= 0 {
		return 0, 0, edges, "", fmt.Errorf("not enough minute candles for sigma on %s", pool)
	}
	sig := f.Sigma * math.Sqrt(15)
	for i, k := range []float64{-1.5, -1, -0.5, 0, 0.5, 1, 1.5} {
		edges[i] = p * math.Exp(k*sig)
	}
	return p, sig, edges, RangeSourcePrefix + pool + "/ohlcv/minute?token=" + mint, nil
}

const RangeSourcePrefix = "/onchain/networks/solana/pools/"

// RangePool is the pool a round's ranges were set on, from its source path.
func RangePool(src string) string {
	if len(src) <= len(RangeSourcePrefix) {
		return ""
	}
	rest := src[len(RangeSourcePrefix):]
	for i, c := range rest {
		if c == '/' {
			return rest[:i]
		}
	}
	return ""
}

// PredictEligible applies SPEC 6A to the token's deepest reference pool:
// TVL >= $250k and 24h volume >= $500k.
func (d *Deps) PredictEligible(ctx context.Context, mint string) (bool, coingecko.Pool, error) {
	refs, err := d.TokenRefPools(ctx, mint, 10*time.Minute)
	if err != nil || len(refs) == 0 {
		return false, coingecko.Pool{}, err
	}
	p := refs[0]
	return p.ReserveUSD.V >= 250_000 && p.VolumeUSD.H24.V >= 500_000, p, nil
}
