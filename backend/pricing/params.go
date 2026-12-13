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
	WindowStepSec    int64   // spec: 15-minute step between historical windows
	TWAPMinutes      int     // spec: 15-minute TWAP (SPEC 5.3)
	DeadLookaheadSec int64   // v1 only (SPEC 5.4 before Dec 13): dead if no trade at all in the 24h after the window
	DeadNoPriceSec   int64   // spec 5.4 (user decision 2026-12-13): the token is dead when it has no trade in any of its sources for the 60 minutes before expiry
	RefPoolsPerToken int     // spec 5.3: settle on the token's reference pools (market.RefPools), at most this many plus the pool itself
	OwnFullWindows   float64 // spec: w = min(1, n_own / 2000) * 0.5
	OwnMaxWeight     float64 // spec: 0.5

	// Rug surcharge (SPEC 6.3), per day, additive, capped. Pool age is not
	// a surcharge: the cohort age bucket prices it. Each R is the flag's
	// measured uplift on the backtest training split; a flag that cannot be
	// observed historically gets R = 0 and stays on the quote as a warning.
	RugMintAuthority float64 // 0: unobservable historically (mint account is current state only; M2 rule). Spec starting value was +0.5%
	RugTop10Over50   float64 // 0: unobservable historically (holders are current state only). Spec starting value +0.5%
	RugTop10Over70   float64 // 0: unobservable historically (holders are current state only). Spec starting value +1%
	RugNetSelling    float64 // 0: unobservable historically (threshold is 5% of TVL; CoinGecko has no TVL history). Spec starting value +0.5%
	RugNetSellFrac   float64 // spec: 5% of TVL
	RugCapPerDay     float64 // spec: capped at 2% per day

	// Premium (SPEC 6.4).
	Margin        float64 // spec: m = 0.20
	MinPremiumUSD float64 // spec: fixed floor $0.10 (transaction cost of writing a cover)

	// Holding period (SPEC 6.5): entry cost is spread over H days.
	DefaultHoldDays float64 // spec: H = 7 days default; Explore assumes 7

	// APR (SPEC 6.5).
	DecayMin float64 // spec: clamp(..., 0.25, 1)
	DecayMax float64

	// Cover v2 (SPEC 5.2, 6.2-6.4, 6.11). Set by the spec (Dec 13), not fitted.
	MinC, MaxC        float64 // spec: coverage share c from 1% to 30%
	CellMinWindows    int     // spec 6.2: a cell with fewer windows merges into its parent
	KLo, KHi          float64 // spec 6.2: experience factor clamp 0.8-3.0
	KLookbackSec      int64   // spec 6.2: windows that ended in the 7 days before the quote
	SubsidyShare      float64 // spec 6.4: subsidy up to 50% of c·V0·EL, from rake only
	AppFeeShare       float64 // spec 6.4: 10% of each premium to the treasury
	SwapFee           float64 // spec 6.6: 0.15% Safliq fee on LP swaps (entry and exit)
	PauseDrop1h       float64 // spec 6.3: cover paused after a 1h price fall over 10%
	PauseNetSellFrac  float64 // spec 6.3: ... or 1h net selling over 5% of TVL (live only)
	RakeShare         float64 // spec 6A: 20% of losing stakes to the vault
	BootstrapNAVShare float64 // spec 6.11: 1% of NAV per day counts as capacity income for 7 days

	// Eligibility (SPEC 6.1).
	MinTVLUSD       float64 // spec: TVL >= $50k
	MinVolume24hUSD float64 // spec: 24h volume >= $100k
	MinAgeHours     float64 // spec: pool age >= 6 hours
	MinCandleHours  float64 // spec: at least 6 hours of minute candles
}

func Defaults() Params {
	return Params{
		BinStepBps: 80,
		BinsBelow:  29, // active + 29 below + 30 above = 60 bins
		BinsAbove:  30,

		K2Frac: 0.2,

		WindowStepSec:    15 * 60,
		TWAPMinutes:      15,
		DeadLookaheadSec: 24 * 3600,
		DeadNoPriceSec:   3600,
		RefPoolsPerToken: 2,
		OwnFullWindows:   2000,
		OwnMaxWeight:     0.5,

		RugMintAuthority: 0,
		RugTop10Over50:   0,
		RugTop10Over70:   0,
		RugNetSelling:    0,
		RugNetSellFrac:   0.05,
		RugCapPerDay:     0.02,

		Margin:        0.20,
		MinPremiumUSD: 0.10,

		DefaultHoldDays: 7,

		MinC: 0.01, MaxC: 0.30,
		CellMinWindows:    300,
		KLo:               0.8,
		KHi:               3.0,
		KLookbackSec:      7 * 86_400,
		SubsidyShare:      0.5,
		AppFeeShare:       0.10,
		SwapFee:           0.0015,
		PauseDrop1h:       0.10,
		PauseNetSellFrac:  0.05,
		RakeShare:         0.20,
		BootstrapNAVShare: 0.01,

		DecayMin: 0.25,
		DecayMax: 1,

		MinTVLUSD:       50_000,
		MinVolume24hUSD: 100_000,
		MinAgeHours:     6,
		MinCandleHours:  6,
	}
}

// ValidatedTenor is the outcome of the one-shot Cover v2 validation, run 2
// (token-level settlement, 2026-12-13, docs/m2/validate-v2-token-2026-12-13.txt),
// applied by the rule fixed before the run: each tier gets its longest
// passing tenor (LR <= 0.9, no age bucket > 1.0); a tier passing on fewer than
// 10 test pools is capped at $100 of coverage per market. Written after the
// result and never tuned against it. The API reads the same values from
// data/calibration_v3.json.
var ValidatedTenor = map[string]struct {
	TenorSec  int64
	CapUSD    float64
	LossRatio float64
	TestPools int
}{
	"Core":        {TenorSec: 86_400, CapUSD: 100, LossRatio: 0.598, TestPools: 7}, // trial 24h: passed at 24h (SPEC 6.1)
	"Established": {TenorSec: 0},                                                   // failed at 12h (0.944), 6h (1.372), 1h (1.963): no cover, LP open
	"Emerging":    {TenorSec: 21_600, LossRatio: 0.474, TestPools: 16},
	"New":         {TenorSec: 3_600, LossRatio: 0.893, TestPools: 42},
}
