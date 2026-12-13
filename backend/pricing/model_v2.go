package pricing

import "math"

// CoverModel is the fitted Cover v2 model (SPEC 6.2): volatility terciles and
// state cells per tenor, fitted on windows whose outcome was known before
// Split, and the experience events every window yields. cmd/validate and the
// live quote both use FitCoverModel, so the validated model is the model in
// production (CLAUDE.md invariant 3).
type CoverModel struct {
	Split  int64
	Cuts   [2]float64
	Models [NTenors]*CellModel
	Exp    [NTenors]*Experience
	Curve  Curve // reference curve for the experience events
}

// FitCoverModel fits on outcomes known before split. Experience events are
// every window with a known outcome, predicted by the training cells; a
// quote at t only uses events known before t (Experience.K).
func FitCoverModel(p Params, ws []StateWindow, split int64, curve Curve) *CoverModel {
	m := &CoverModel{Split: split, Curve: curve}
	var trainAny []StateWindow
	for _, w := range ws {
		if w.Out[0].OK && w.KnownAt(0, 0) < split {
			trainAny = append(trainAny, w)
		}
	}
	m.Cuts = VolCuts(trainAny)
	for ti := range Tenors {
		var train []StateWindow
		for _, w := range ws {
			if w.Out[ti].OK && w.KnownAt(ti, 0) < split {
				train = append(train, w)
			}
		}
		cm := FitCells(train, ti, m.Cuts, p.CellMinWindows)
		m.Models[ti] = cm
		memo := map[string]float64{}
		var ev []ExpEvent
		for _, w := range ws {
			o := w.Out[ti]
			if !o.OK {
				continue
			}
			l := cm.Lookup(StateOf(w.Features, m.Cuts))
			if !l.OK {
				continue
			}
			pred, ok := memo[l.Level]
			if !ok {
				pred = l.MeanLoss(curve)
				memo[l.Level] = pred
			}
			ev = append(ev, ExpEvent{Known: w.KnownAt(ti, 0), Realized: curve.LossShare(o.Ratio), Predicted: pred})
		}
		m.Exp[ti] = NewExperience(ev)
	}
	return m
}

// TenorIndex returns the ladder index of a tenor in seconds, or -1.
func TenorIndex(sec int64) int {
	for i, t := range Tenors {
		if t == sec {
			return i
		}
	}
	return -1
}

// PlanInput is everything a live plan needs (SPEC 4, 6).
type PlanInput struct {
	Market    Market
	AmountUSD float64
	C         float64 // 0: no cover
	TenorSec  int64   // validated tenor for the tier; 0: no cover
	HoldDays  float64
	Features  Features // state now, from the pool's own minute candles
	InRange   float64  // share of time in range, own history (SPEC 6.5)
	Now       int64
	RakeUSD   float64 // available rake balance for subsidies
	// PriceTenorSec is the ladder tenor whose fitted model prices the cover
	// when TenorSec is not on the ladder: the 10-minute replay demo term is
	// priced with the 1h model (a longer tenor, so a higher expected loss).
	PriceTenorSec int64
	// Replay: the demo replay market (SPEC 12). Pool TVL and reserves at the
	// replayed time are not in OHLCV, so fees and entry cost are not estimated.
	Replay bool
}

// Plan is a live plan with every component.
type Plan struct {
	Position Position `json:"-"`
	V0       float64  `json:"v0_usd"`
	SwapUSD  float64  `json:"swap_usd"`
	Lower    float64  `json:"range_lower"`
	Upper    float64  `json:"range_upper"`
	Bins     int      `json:"bins"`
	Curve    Curve    `json:"v_curve"`

	State State       `json:"state"`
	Cell  CellLookup  `json:"-"`
	Level string      `json:"cell_level,omitempty"`
	CellN int         `json:"cell_windows,omitempty"`
	K     float64     `json:"k,omitempty"`
	Cover *CoverQuote `json:"cover,omitempty"`
	Why   string      `json:"no_cover_reason,omitempty"`

	Decay       float64 `json:"decay"`
	InRange     float64 `json:"in_range"`
	FeeUSD      float64 `json:"expected_fees_per_tenor"`
	FeeAPR      float64 `json:"fee_apr"`
	HeadlineAPR float64 `json:"headline_apr"`
	SwapFeeUSD  float64 `json:"safliq_swap_fee_usd"` // 0.15% of the entry swap
	EntryCost   float64 `json:"entry_cost"`
	PremiumAPR  float64 `json:"premium_apr"`
	EntryAPR    float64 `json:"entry_cost_apr"`
	NetAPR      float64 `json:"net_apr_after_cover"`
	EarnPerDay  float64 `json:"earn_per_day_usd"`

	Scenarios []Scenario `json:"scenarios"`
}

// Scenario is the loss at a price move, with and without cover.
type Scenario struct {
	Move      float64 `json:"move"`
	LossUSD   float64 `json:"loss_usd"`
	PayoutUSD float64 `json:"payout_usd"`
	NetUSD    float64 `json:"net_loss_usd"`
}

// LivePlan prices a plan with the fitted model. Cover is quoted only when
// C > 0 and TenorSec is a validated tenor; otherwise the plan is LP only.
func LivePlan(p Params, cm *CoverModel, in PlanInput) (Plan, error) {
	m := in.Market
	if m.P0 <= 0 || in.AmountUSD <= 0 || in.HoldDays <= 0 {
		return Plan{}, errNotPriced("invalid plan input")
	}
	pos, swap, err := SpotPosition(m.P0, in.AmountUSD, p.BinStepBps, p.BinsBelow, p.BinsAbove)
	if err != nil {
		return Plan{}, err
	}
	pl := Plan{Position: pos, V0: pos.V0(), SwapUSD: swap, Lower: pos.Lower(), Upper: pos.Upper(), Bins: len(pos.Bins), Curve: CurveFromPosition(pos), InRange: in.InRange}
	tenor := in.TenorSec
	if tenor <= 0 {
		tenor = Tenors[0] // fee yield is shown per hour of the shortest tenor when there is no cover
	}
	hours := float64(tenor) / 3600
	days := hours / 24

	// Fees (SPEC 6.5).
	volH := m.Volume6hUSD / 6
	if m.Volume24hUSD > 0 {
		pl.Decay = clamp(volH/(m.Volume24hUSD/24), p.DecayMin, p.DecayMax)
	} else {
		pl.Decay = p.DecayMin
	}
	pl.FeeUSD = volH * pl.Decay * hours * m.FeeRate * pl.V0 / (m.TVLUSD + pl.V0) * in.InRange
	pl.FeeAPR = pl.FeeUSD / pl.V0 * 365 / days
	if m.TVLUSD > 0 {
		pl.HeadlineAPR = m.Volume24hUSD * m.FeeRate / m.TVLUSD * 365
	}
	// Entry cost (SPEC 6.6) with the 0.15% Safliq swap fee on both legs.
	exit := swap
	impIn := swap / (m.QuoteReserveUSD + swap)
	impOut := exit / (m.QuoteReserveUSD + exit)
	pl.SwapFeeUSD = swap * p.SwapFee
	pl.EntryCost = swap*(m.FeeRate+p.SwapFee+impIn) + exit*(m.FeeRate+p.SwapFee+impOut)
	pl.EntryAPR = pl.EntryCost / pl.V0 * 365 / in.HoldDays
	if in.Replay {
		pl.FeeUSD, pl.FeeAPR, pl.HeadlineAPR, pl.EntryCost, pl.EntryAPR = 0, 0, 0, 0, 0
	}

	// Cover (SPEC 6.2-6.4).
	pt := in.TenorSec
	if in.PriceTenorSec > 0 {
		pt = in.PriceTenorSec
	}
	ti := TenorIndex(pt)
	switch {
	case in.C <= 0:
		pl.Why = "no cover requested"
	case ti < 0:
		pl.Why = "no validated cover tenor for this tier"
	case cm == nil:
		pl.Why = "cover model not loaded"
	default:
		pl.State = StateOf(in.Features, cm.Cuts)
		l := cm.Models[ti].Lookup(pl.State)
		pl.Cell, pl.Level, pl.CellN = l, l.Level, l.N
		if !l.OK {
			pl.Why = "Cover unavailable: insufficient unbiased history"
			break
		}
		k, _ := cm.Exp[ti].K(in.Now, p.KLookbackSec, p.KLo, p.KHi)
		pl.K = k
		q, err := QuoteCover(p, CoverInput{C: in.C, V0: pl.V0, Curve: pl.Curve, Cell: l, K: k, RakeAvail: in.RakeUSD})
		if err != nil {
			return pl, err
		}
		pl.Cover = &q
		pl.PremiumAPR = q.Premium / pl.V0 * 365 / days
	}
	pl.NetAPR = pl.FeeAPR - pl.PremiumAPR - pl.EntryAPR
	pl.EarnPerDay = pl.NetAPR * pl.V0 / 365
	for _, mv := range []float64{-0.2, -0.4, -0.6} {
		r := 1 + mv
		loss := pl.V0 * pl.Curve.LossShare(r)
		pay := 0.0
		if pl.Cover != nil {
			pay = pl.Cover.Coverage * pl.Curve.LossShare(r)
		}
		pl.Scenarios = append(pl.Scenarios, Scenario{Move: mv, LossUSD: loss, PayoutUSD: pay, NetUSD: loss - pay})
	}
	return pl, nil
}

type errNotPriced string

func (e errNotPriced) Error() string { return string(e) }

var _ = math.Abs
