package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// CohortPool is one sampled pool and what it contributed.
type CohortPool struct {
	Address   string    `json:"address"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	TVLNow    float64   `json:"tvl_now_usd"`
	Peak24h   float64   `json:"peak_24h_volume_usd"` // from hourly candles
	Windows   int       `json:"windows"`
	Dead      int       `json:"dead_windows"`
}

// Cohort is the sample that prices the cohort part of the fair premium.
type Cohort struct {
	TermHours float64                `json:"term_hours"`
	BuiltAt   time.Time              `json:"built_at"`
	Scanned   int                    `json:"pools_scanned"`
	Excluded  []string               `json:"excluded_market_hours"` // pools left out: asset with market hours (SPEC 6.1)
	Pools     []CohortPool           `json:"pools"`
	Windows   []pricing.CohortWindow `json:"windows"`
	Sources   []string               `json:"sources"`
}

// CohortOptions controls the sample. Young pools (created up to YoungDays
// ago) contribute their whole history; older pools their last OldHistory.
type CohortOptions struct {
	YoungDays   int
	OldDays     []int // creation-age slices (days) for older pools
	PagesPerDay int
	OldHistory  time.Duration
	TVLFloorUSD float64 // below this now, the pool joins every TVL bucket
	Log         func(format string, a ...any)
}

func DefaultCohortOptions() CohortOptions {
	return CohortOptions{
		YoungDays:   15,
		OldDays:     daysRange(15, 60), // every creation day: 8 sampled days left the >14d bucket with 2 pools
		PagesPerDay: 10,
		OldHistory:  7 * 24 * time.Hour,
		TVLFloorUSD: 10_000,
		Log:         func(string, ...any) {},
	}
}

// BuildCohort samples Meteora DLMM pools by creation time through megafilter
// with no filter on current activity, so pools that died since are included
// (SPEC 6.2). A pool enters the sample if its hourly candles ever show
// $100k of volume in 24 hours (the volume rule of SPEC 6.1); its windows
// then only start at times it met the candle-checkable eligibility rules.
// Pools whose token has market hours are left out: they are out of scope
// for cover (SPEC 6.1), so their history does not price in-scope pools.
func (d *Deps) BuildCohort(ctx context.Context, termHours float64, o CohortOptions) (*Cohort, error) {
	now := d.now()
	c := &Cohort{TermHours: termHours, BuiltAt: now.UTC()}
	type cand struct {
		p   coingecko.Pool
		old bool
	}
	var cands []cand
	seen := map[string]bool{}
	scan := func(day int, old bool) error {
		for page := 1; page <= o.PagesPerDay; page++ {
			q := url.Values{
				"dexes": {coingecko.DexMeteoraDLMM}, "sort": {"pool_created_at_desc"},
				"pool_created_hour_min": {strconv.Itoa(day * 24)}, "pool_created_hour_max": {strconv.Itoa(day*24 + 24)},
				"page": {strconv.Itoa(page)},
			}
			ps, err := d.CG.Megafilter(ctx, q)
			if err != nil {
				return err
			}
			if page == 1 && day%5 == 0 {
				c.Sources = append(c.Sources, "/onchain/pools/megafilter?"+q.Encode())
			}
			for _, p := range ps {
				if !seen[p.Address] {
					seen[p.Address] = true
					cands = append(cands, cand{p, old})
				}
			}
			if len(ps) < 20 {
				break
			}
		}
		return nil
	}
	for day := 0; day < o.YoungDays; day++ {
		if err := scan(day, false); err != nil {
			return nil, err
		}
	}
	for _, day := range o.OldDays {
		if err := scan(day, true); err != nil {
			return nil, err
		}
	}
	c.Scanned = len(cands)
	o.Log("cohort: %d pools scanned, screening with hourly candles", len(cands))

	spec := Spec(d.Params, termHours, 0)
	for i, k := range cands {
		p := k.p
		side, mint := tokenSide(p)
		hc, _, err := d.CG.HourCandles(ctx, p.Address, side, 1000, 0)
		if err != nil {
			return nil, fmt.Errorf("cohort screen %s: %w", p.Address, err)
		}
		peak := peak24(hc)
		if peak < d.Params.MinVolume24hUSD {
			continue
		}
		if cat, err := d.marketHours(ctx, mint); err != nil {
			return nil, fmt.Errorf("cohort market hours %s: %w", p.Address, err)
		} else if cat != "" {
			c.Excluded = append(c.Excluded, p.Address+" "+p.Name+" ("+cat+")")
			continue
		}
		from := p.PoolCreatedAt.Unix()
		if k.old {
			from = now.Add(-o.OldHistory).Unix()
		} else if lim := now.Add(-time.Duration(o.YoungDays) * 24 * time.Hour).Unix(); from < lim {
			from = lim
		}
		cs, _, err := d.CG.MinuteCandles(ctx, p.Address, side, from, now.Unix())
		if err != nil {
			return nil, fmt.Errorf("cohort candles %s: %w", p.Address, err)
		}
		s := pricing.NewSeries(toPricing(cs), from, now.Unix())
		spec.CreatedAt = p.PoolCreatedAt.Unix()
		ws := pricing.Windows(s, spec)
		tvlB := -1
		if p.ReserveUSD.Valid && p.ReserveUSD.V >= o.TVLFloorUSD {
			tvlB = pricing.TVLBucket(p.ReserveUSD.V)
		}
		cp := CohortPool{Address: p.Address, Name: p.Name, CreatedAt: p.PoolCreatedAt, TVLNow: p.ReserveUSD.V, Peak24h: peak, Windows: len(ws)}
		for _, w := range ws {
			if w.Dead {
				cp.Dead++
			}
			c.Windows = append(c.Windows, pricing.CohortWindow{Window: w, Pool: p.Address, TVLBucket: tvlB})
		}
		c.Pools = append(c.Pools, cp)
		if (i+1)%100 == 0 {
			o.Log("cohort: screened %d/%d, kept %d pools, %d windows", i+1, len(cands), len(c.Pools), len(c.Windows))
		}
	}
	o.Log("cohort: kept %d of %d pools, %d windows, %d left out for market hours", len(c.Pools), len(cands), len(c.Windows), len(c.Excluded))
	return c, nil
}

// marketHours returns the token's market-hours category, or "".
func (d *Deps) marketHours(ctx context.Context, mint string) (string, error) {
	t, err := d.CG.TokenInfo(ctx, mint)
	if err != nil {
		return "", err
	}
	if t.CoinID == nil || *t.CoinID == "" {
		return "", nil
	}
	co, err := d.CG.Coin(ctx, *t.CoinID)
	if err != nil {
		return "", err
	}
	return pricing.MarketHours(co.Categories), nil
}

func peak24(hc []coingecko.Candle) float64 {
	var best, sum float64
	for i := range hc {
		sum += hc[i].Volume
		if i >= 24 {
			sum -= hc[i-24].Volume
		}
		if sum > best {
			best = sum
		}
	}
	return best
}

// LoadOrBuildCohort reuses a cohort file younger than maxAge.
func (d *Deps) LoadOrBuildCohort(ctx context.Context, path string, termHours float64, maxAge time.Duration, o CohortOptions) (*Cohort, error) {
	if b, err := os.ReadFile(path); err == nil {
		var c Cohort
		if json.Unmarshal(b, &c) == nil && c.TermHours == termHours && d.now().Sub(c.BuiltAt) < maxAge {
			return &c, nil
		}
	}
	c, err := d.BuildCohort(ctx, termHours, o)
	if err != nil {
		return nil, err
	}
	if dir := filepath.Dir(path); dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	b, _ := json.Marshal(c)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return nil, err
	}
	return c, nil
}

func daysRange(from, to int) []int {
	var out []int
	for d := from; d <= to; d++ {
		out = append(out, d)
	}
	return out
}
