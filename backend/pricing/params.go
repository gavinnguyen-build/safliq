// Package pricing is the one pricing implementation (CLAUDE.md invariant 3):
// the position model of SPEC 5 and the premium and APR of SPEC 6. Live
// quotes, cmd/gate and cmd/backtest all call Quote. Every function here is
// pure: data fetching lives in package market.
package pricing

// Params holds every pricing constant. Defaults returns the starting values;
// retune them only from cmd/backtest output and say so next to the value.
type Params struct {
	// Position (SPEC 10: Spot strategy, at most 60 bins in total;
	// SPEC 11: devnet pools use bin step 80-100 bps).
	BinStepBps int // spec: 80-100 bps devnet bin step; 80 chosen so X = 20% is feasible
	BinsBelow  int // bins below the active bin; the active bin holds USDC (SDK Spot rule)
	BinsAbove  int // bins above the active bin, holding the token

	// Cover (SPEC 5.2).
	K2Frac float64 // spec default: K2 = 0.2 * P0. G0 fallback: 0.3

	// Fair premium (SPEC 6.2).
	WindowStepSec  int64   // spec: 15-minute step between historical windows
	TWAPMinutes    int     // spec: 15-minute TWAP (SPEC 5.3)
	DeadMinActive  int     // spec: dead if fewer than 3 of the last 15 candles traded (SPEC 5.4)
	OwnFullWindows float64 // spec: w = min(1, n_own / 2000) * 0.5
	OwnMaxWeight   float64 // spec: 0.5

	// Rug surcharge (SPEC 6.3), per day, additive, capped.
	RugMintAuthority float64 // spec: +1%
	RugTop10Over50   float64 // spec: +1%
	RugTop10Over70   float64 // spec: +2% (replaces the +1%)
	RugAgeUnder24h   float64 // spec: +2%
	RugAgeUnder72h   float64 // spec: +1%
	RugLowGTScore    float64 // spec: +1% when gt_score < 30
	RugNetSelling    float64 // spec: +1% when 1h net selling > 5% of TVL
	RugGTScoreMin    float64 // spec: 30
	RugNetSellFrac   float64 // spec: 5% of TVL
	RugCapPerDay     float64 // spec: capped at 10% per day

	// Premium (SPEC 6.4).
	Margin         float64 // spec: m = 0.20
	MinPremiumFrac float64 // spec: floor 0.003 * C

	// APR (SPEC 6.5).
	DecayMin float64 // spec: clamp(..., 0.25, 1)
	DecayMax float64

	// Eligibility (SPEC 6.1).
	MinTVLUSD        float64 // spec: TVL >= $50k
	MinVolume24hUSD  float64 // spec: 24h volume >= $100k
	MinAgeHours      float64 // spec: pool age >= 6 hours
	MinCandleHours   float64 // spec: at least 6 hours of minute candles
	CohortMinWindows int     // interpretation: below this, the cohort merges TVL buckets (see cohort.go)
}

func Defaults() Params {
	return Params{
		BinStepBps: 80,
		BinsBelow:  29, // active + 29 below + 30 above = 60 bins
		BinsAbove:  30,

		K2Frac: 0.2,

		WindowStepSec:  15 * 60,
		TWAPMinutes:    15,
		DeadMinActive:  3,
		OwnFullWindows: 2000,
		OwnMaxWeight:   0.5,

		RugMintAuthority: 0.01,
		RugTop10Over50:   0.01,
		RugTop10Over70:   0.02,
		RugAgeUnder24h:   0.02,
		RugAgeUnder72h:   0.01,
		RugLowGTScore:    0.01,
		RugNetSelling:    0.01,
		RugGTScoreMin:    30,
		RugNetSellFrac:   0.05,
		RugCapPerDay:     0.10,

		Margin:         0.20,
		MinPremiumFrac: 0.003,

		DecayMin: 0.25,
		DecayMax: 1,

		MinTVLUSD:        50_000,
		MinVolume24hUSD:  100_000,
		MinAgeHours:      6,
		MinCandleHours:   6,
		CohortMinWindows: 200,
	}
}
