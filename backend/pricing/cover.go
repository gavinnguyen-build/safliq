package pricing

import (
	"errors"
	"math"
	"math/big"
)

// Proportional cover (SPEC 5.2). The vault pays c of the position's loss
// against V0 at expiry. The position's value is the quoter-signed 16-point
// curve v_j = V(P0·j/15)/V0 in parts per million, interpolated linearly.

const (
	CurvePoints = 16
	PPM         = 1_000_000
)

// Curve holds v_j for j = 0..15: v_0 = 0, v_15 = 1e6, non-decreasing.
type Curve [CurvePoints]uint32

// CurveFromPosition samples V(P)/V0 at P0·j/15, rounding down.
func CurveFromPosition(pos Position) Curve {
	v0 := pos.V0()
	var c Curve
	for j := 1; j < CurvePoints-1; j++ {
		v := math.Floor(pos.Value(pos.P0*float64(j)/15) / v0 * PPM)
		c[j] = uint32(math.Max(0, math.Min(PPM, v)))
		if c[j] < c[j-1] {
			c[j] = c[j-1]
		}
	}
	c[CurvePoints-1] = PPM
	return c
}

// Valid checks the program's curve rules (SPEC 8.5 step 4).
func (c Curve) Valid() bool {
	if c[0] != 0 || c[CurvePoints-1] != PPM {
		return false
	}
	for j := 1; j < CurvePoints; j++ {
		if c[j] < c[j-1] {
			return false
		}
	}
	return true
}

// ValueShare is v(P0·r)/1e6, the float form of the settlement interpolation.
func (c Curve) ValueShare(r float64) float64 {
	if r >= 1 {
		return 1
	}
	if r <= 0 {
		return 0
	}
	x := r * 15
	j := int(math.Floor(x))
	f := x - float64(j)
	v := float64(c[j]) + (float64(c[j+1])-float64(c[j]))*f
	return v / PPM
}

// LossShare is the loss as a share of V0 at price ratio r = P/P0: the
// payout per unit of coverage. Dead pools settle at r = 0 and lose 1.
func (c Curve) LossShare(r float64) float64 { return 1 - c.ValueShare(r) }

// ProportionalPayout is the exact settlement formula shared with the program
// and the web app (CLAUDE.md invariant 2, SPEC 5.2), in on-chain units:
//
//	price >= entry:            0
//	j = floor(15·price / entry)
//	v = v_j + floor( (v_{j+1} − v_j) · (15·price − j·entry) / entry )
//	payout = floor( coverage · (1e6 − v) / 1e6 )
//
// 128-bit (big.Int) intermediates.
func ProportionalPayout(coverage, entry, price uint64, c Curve) (uint64, error) {
	if entry == 0 {
		return 0, errors.New("entry price is zero")
	}
	if !c.Valid() {
		return 0, errors.New("invalid curve")
	}
	if price >= entry {
		return 0, nil
	}
	b := func(v uint64) *big.Int { return new(big.Int).SetUint64(v) }
	x := new(big.Int).Mul(b(price), b(15))
	j := new(big.Int).Quo(x, b(entry)).Uint64() // 0..14 since price < entry
	rem := new(big.Int).Sub(x, new(big.Int).Mul(b(j), b(entry)))
	dv := b(uint64(c[j+1] - c[j]))
	add := new(big.Int).Quo(new(big.Int).Mul(dv, rem), b(entry))
	v := uint64(c[j]) + add.Uint64()
	num := new(big.Int).Mul(b(coverage), b(PPM-v))
	num.Quo(num, b(PPM))
	if !num.IsUint64() {
		return 0, errors.New("payout overflow")
	}
	return num.Uint64(), nil
}

// Tiers (SPEC 6.1).
const (
	TierNew = iota
	TierEmerging
	TierEstablished
	TierCore
)

var TierNames = [...]string{"New", "Emerging", "Established", "Core"}

// Tenors is the ladder 1h, 6h, 12h, 24h (SPEC 6.1).
var Tenors = [...]int64{3600, 6 * 3600, 12 * 3600, 24 * 3600}

const NTenors = len(Tenors)

// TierMaxTenor is the index into Tenors of each tier's maximum (SPEC 6.1):
// New 1h, Emerging 6h, Established 12h, Core 12h with a 24h trial.
var TierMaxTenor = [...]int{0, 1, 2, 3}

// TierInput says what is known about a pool when its tier is assigned. TVL
// is nil and Flags false in the backtest: TVL has no history and the flags
// are current state only, so a window's tier comes from age and Core status
// alone (SPEC 6.1, decided Dec 13).
type TierInput struct {
	AgeHours float64
	Core     bool     // SOL, a liquid staking token, or CoinGecko top 200 by market cap
	TVLUSD   *float64 // nil: not applied
	Flags    bool     // any warning flag on (live only)
}

func Tier(in TierInput) int {
	tvlAtLeast := func(v float64) bool { return in.TVLUSD == nil || *in.TVLUSD >= v }
	switch {
	case in.AgeHours < 72:
		return TierNew
	case in.Core && in.AgeHours > 30*24 && tvlAtLeast(1_000_000):
		return TierCore
	case in.AgeHours > 14*24 && tvlAtLeast(250_000) && !in.Flags:
		return TierEstablished
	default:
		return TierEmerging
	}
}

// IsCore applies the Core token rule: SOL, a liquid staking token (CoinGecko
// category "Liquid Staking Tokens"), or market cap rank <= 200.
// SOLMint is the wrapped SOL mint.
const SOLMint = "So11111111111111111111111111111111111111112"

func IsCore(mint string, categories []string, rank *int) bool {
	if mint == SOLMint {
		return true
	}
	for _, c := range categories {
		if c == "Liquid Staking Tokens" {
			return true
		}
	}
	return rank != nil && *rank > 0 && *rank <= 200
}

// Paused is the "Cover paused" rule (SPEC 6.3): in the last hour the price
// fell more than 10%, or net selling exceeded 5% of TVL. netSell1h and tvl
// are nil when unknown (always in the backtest: net selling is live-only).
func Paused(p Params, drop1h float64, netSell1h, tvl *float64) (bool, string) {
	if drop1h < -p.PauseDrop1h {
		return true, "price fell more than 10% in the last hour"
	}
	if netSell1h != nil && tvl != nil && *tvl > 0 && *netSell1h > p.PauseNetSellFrac**tvl {
		return true, "1h net selling exceeded 5% of TVL"
	}
	return false, ""
}

// CoverInput is everything a cover quote needs (SPEC 6.4).
type CoverInput struct {
	C         float64 // coverage share, 0.01..0.30
	V0        float64 // position value at entry, USD
	Curve     Curve
	Cell      CellLookup // the quote's state cell, from the fitted model
	K         float64    // experience factor k_T (6.2)
	RakeAvail float64    // rake balance available for subsidy, USD
	QBelow    *float64   // Predict-implied P(below range), shown only (β = 0)
}

// CoverQuote keeps every component so the API and the backtest can show it.
type CoverQuote struct {
	C            float64  `json:"c"`
	V0           float64  `json:"v0"`
	Coverage     float64  `json:"coverage"` // c · V0, locked at purchase
	ELCell       float64  `json:"el_cell"`  // mean loss share in the cell
	PCell        float64  `json:"p_loss_cell"`
	CellLevel    string   `json:"cell_level"`
	CellN        int      `json:"cell_windows"`
	K            float64  `json:"k"`
	EL           float64  `json:"el"` // k · EL_cell (β = 0)
	ExpPayout    float64  `json:"expected_payout"`
	Gross        float64  `json:"gross_premium"`
	Subsidy      float64  `json:"subsidy"`
	Premium      float64  `json:"premium"` // what the user pays
	FloorApplied bool     `json:"floor_applied"`
	AppFee       float64  `json:"app_fee"`
	QBelow       *float64 `json:"q_below_market,omitempty"`
}

// QuoteCover is the one cover pricing function (CLAUDE.md invariant 3):
//
//	EL      = k · EL_cell                       (β = 0)
//	gross   = c · V0 · EL · (1 + m)
//	subsidy = min(SubsidyShare · c · V0 · EL, rake available)
//	premium = max(gross − subsidy, floor)
func QuoteCover(p Params, in CoverInput) (CoverQuote, error) {
	if in.C < p.MinC-1e-12 || in.C > p.MaxC+1e-12 {
		return CoverQuote{}, errors.New("coverage share outside 1%-30%")
	}
	if in.V0 <= 0 {
		return CoverQuote{}, errors.New("position value must be positive")
	}
	if !in.Cell.OK {
		return CoverQuote{}, ErrNotPriced
	}
	el := in.Cell.MeanLoss(in.Curve)
	q := CoverQuote{C: in.C, V0: in.V0, Coverage: in.C * in.V0, ELCell: el, PCell: in.Cell.LossProb(in.Curve),
		CellLevel: in.Cell.Level, CellN: in.Cell.N, K: in.K, QBelow: in.QBelow}
	q.EL = in.K * el
	q.ExpPayout = q.Coverage * q.EL
	q.Gross = q.ExpPayout * (1 + p.Margin)
	q.Subsidy = math.Max(0, math.Min(p.SubsidyShare*q.ExpPayout, in.RakeAvail))
	q.Premium = q.Gross - q.Subsidy
	if q.Premium < p.MinPremiumUSD {
		q.Premium, q.FloorApplied = p.MinPremiumUSD, true
		q.Subsidy = math.Max(0, q.Gross-q.Premium)
	}
	q.AppFee = q.Premium * p.AppFeeShare
	return q, nil
}

var ErrNotPriced = errors.New("insufficient unbiased history")
