package pricing

import (
	"errors"
	"math"
	"math/big"
)

// Bin is one DLMM bin of a static position: price p_i (USD per token),
// initial token amount x_i and initial USDC amount y_i.
type Bin struct {
	Price float64 `json:"price"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
}

// Position is a static DLMM position (SPEC 5.1).
type Position struct {
	Bins []Bin `json:"bins"` // ascending price
	P0   float64
}

// SpotPosition reproduces the Meteora DLMM SDK's Spot allocation
// (toAmountsBothSideByStrategy, StrategyType.Spot, @meteora-ag/dlmm 1.9.14,
// checked in the SDK source): the USDC goes in equal amounts to bins
// [active-below, active], the token to bins [active+1, active+above] with
// weight 1/p_i, so each bin holds the same USD value at its own price.
//
// amountUSD is split so both sides get value in proportion to their bin
// count: the swapped part (bins above) buys amountUSD*above/(n) of token at P0.
// Bin prices follow DLMM: p_i = P0 * (1 + binStep/10000)^(i - active).
func SpotPosition(p0, amountUSD float64, binStepBps, below, above int) (Position, float64, error) {
	if p0 <= 0 || amountUSD <= 0 || binStepBps <= 0 || below < 0 || above < 0 {
		return Position{}, 0, errors.New("spot position: invalid input")
	}
	n := below + 1 + above
	step := 1 + float64(binStepBps)/10_000
	swapUSD := amountUSD * float64(above) / float64(n)
	usdc := amountUSD - swapUSD
	tokens := swapUSD / p0

	bins := make([]Bin, 0, n)
	var invSum float64
	for i := 1; i <= above; i++ {
		invSum += 1 / (p0 * math.Pow(step, float64(i)))
	}
	for i := -below; i <= above; i++ {
		p := p0 * math.Pow(step, float64(i))
		b := Bin{Price: p}
		if i <= 0 {
			b.Y = usdc / float64(below+1)
		} else {
			b.X = tokens * (1 / p) / invSum
		}
		bins = append(bins, b)
	}
	return Position{Bins: bins, P0: p0}, swapUSD, nil
}

// Value is V(P) from SPEC 5.1, fees excluded:
//
//	V(P) = Σ_{p_i > P} (x_i + y_i/p_i)·P + Σ_{p_i ≤ P} (y_i + x_i·p_i)
func (pos Position) Value(p float64) float64 {
	var v float64
	for _, b := range pos.Bins {
		if b.Price > p {
			v += (b.X + b.Y/b.Price) * p
		} else {
			v += b.Y + b.X*b.Price
		}
	}
	return v
}

// Q is the token amount held once price is at or below the range:
// Q = Σ (x_i + y_i/p_i).
func (pos Position) Q() float64 {
	var q float64
	for _, b := range pos.Bins {
		q += b.X + b.Y/b.Price
	}
	return q
}

func (pos Position) Lower() float64 { return pos.Bins[0].Price }
func (pos Position) Upper() float64 { return pos.Bins[len(pos.Bins)-1].Price }
func (pos Position) V0() float64    { return pos.Value(pos.P0) }

// MinDeductible is Loss(L)/V0, the smallest X the cover allows (SPEC 5.2).
func (pos Position) MinDeductible() float64 {
	v0 := pos.V0()
	return (v0 - pos.Value(pos.Lower())) / v0
}

// Cover holds the cover terms of SPEC 5.2 in float USD.
type Cover struct {
	X  float64 `json:"deductible"`
	K1 float64 `json:"k1"`
	K2 float64 `json:"k2"`
	C  float64 `json:"coverage"` // maximum payout, USD
	Q  float64 `json:"q"`
	V0 float64 `json:"v0"`
}

var ErrDeductibleTooLow = errors.New("deductible below Loss(L)/V0")
var ErrNoCover = errors.New("K1 is not above K2: no cover possible at this deductible")

// NewCover computes K1 = (1-X)·V0/Q, K2 = k2Frac·P0, C = Q·(K1-K2).
func NewCover(pos Position, x, k2Frac float64) (Cover, error) {
	if x < pos.MinDeductible()-1e-12 {
		return Cover{}, ErrDeductibleTooLow
	}
	v0, q := pos.V0(), pos.Q()
	k1 := (1 - x) * v0 / q
	k2 := k2Frac * pos.P0
	if k1 <= k2 {
		return Cover{}, ErrNoCover
	}
	return Cover{X: x, K1: k1, K2: k2, C: q * (k1 - k2), Q: q, V0: v0}, nil
}

// Payout is C·clamp((K1-P)/(K1-K2), 0, 1), float version used for pricing.
func (c Cover) Payout(p float64) float64 {
	f := (c.K1 - p) / (c.K1 - c.K2)
	if f <= 0 {
		return 0
	}
	if f >= 1 {
		return c.C
	}
	return c.C * f
}

// PayoutUnits is the exact settlement formula shared with the program and
// the web app (CLAUDE.md invariant 2):
//
//	coverage * clamp(k1 - price, 0, k1 - k2) / (k1 - k2)
//
// with a 128-bit intermediate, rounded down. All inputs are onchain units.
func PayoutUnits(coverage, k1, k2, price uint64) (uint64, error) {
	if k2 >= k1 {
		return 0, errors.New("k2 must be below k1")
	}
	if price >= k1 {
		return 0, nil
	}
	diff := k1 - price
	span := k1 - k2
	if diff > span {
		diff = span
	}
	num := new(big.Int).Mul(new(big.Int).SetUint64(coverage), new(big.Int).SetUint64(diff))
	num.Quo(num, new(big.Int).SetUint64(span))
	if !num.IsUint64() {
		return 0, errors.New("payout overflow")
	}
	return num.Uint64(), nil
}
