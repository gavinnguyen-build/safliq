package pricing

import (
	"fmt"
	"math"
	"sort"
)

// State features and windows for Cover v2 (SPEC 6.2). Every feature at t
// uses minute bars that start before t only.

// Features are a pool's state at time t.
type Features struct {
	AgeHours float64 `json:"age_h"`
	Sigma    float64 `json:"sigma"`  // std of 1-minute log returns over the 24h before t
	Trend    float64 `json:"trend"`  // volume_1h / (volume_24h / 24)
	Drop1h   float64 `json:"drop1h"` // close before t / close 60 minutes earlier − 1
}

// FeaturesAt computes the state at t from a minute series. ok is false when
// fewer than 60 returns exist in the lookback.
func FeaturesAt(s Series, t, created int64) (Features, bool) {
	f := Features{AgeHours: float64(t-created) / 3600}
	from := t - 86_400
	if from < s.Start {
		from = s.Start
	}
	var n int
	var sum, sum2 float64
	prev := math.NaN()
	for ts := from / 60 * 60; ts < t; ts += 60 {
		i := s.idx(ts)
		if i < 0 {
			continue
		}
		c := s.Close[i]
		if math.IsNaN(c) || c <= 0 {
			continue
		}
		if !math.IsNaN(prev) {
			r := math.Log(c / prev)
			sum += r
			sum2 += r * r
			n++
		}
		prev = c
	}
	if n < 60 {
		return f, false
	}
	mean := sum / float64(n)
	f.Sigma = math.Sqrt(math.Max(0, sum2/float64(n)-mean*mean))
	v24 := s.VolumeSum(t, 86_400)
	if v24 > 0 {
		f.Trend = s.VolumeSum(t, 3600) / (v24 / 24)
	}
	last, ok1 := s.closeBefore(t)
	back, ok2 := s.closeBefore(t - 3600)
	if ok1 && ok2 && back > 0 {
		f.Drop1h = last/back - 1
	}
	return f, true
}

// closeBefore is the close of the bar that ends at t (starts at t-60).
func (s Series) closeBefore(t int64) (float64, bool) {
	i := s.idx(t/60*60 - 60)
	if i < 0 || math.IsNaN(s.Close[i]) {
		return 0, false
	}
	return s.Close[i], true
}

// Outcome is one window's result for one tenor (SPEC 5.3, 5.4: token-level
// settlement, decided 2026-12-13).
type Outcome struct {
	Ratio float64 `json:"r"`           // token TWAP15(t+T) / TWAP15(t); 0 if dead
	Dead  bool    `json:"d"`           // the token had no trade in any source for the 60 minutes before t+T
	OK    bool    `json:"ok"`          // label known within the data
	Src   int8    `json:"s,omitempty"` // price source used: index into the settle sources; -1 = the pool itself
}

// StateWindow is one historical window with its state at start and its
// outcome for every tenor of the ladder.
type StateWindow struct {
	Pool  string `json:"pool"`
	Start int64  `json:"t"`
	Core  bool   `json:"core"`
	Features
	Out [NTenors]Outcome `json:"out"`
}

// KnownAt is when the outcome for tenor i is certain. With token-level
// settlement the label needs no lookahead past expiry (the dead check looks
// back 60 minutes), so this is the end of the window plus `after`.
func (w StateWindow) KnownAt(i int, after int64) int64 {
	return w.Start + Tenors[i] + after
}

// StateWindows builds windows on the step grid at the times the pool met the
// eligibility rules checkable from candles (as Windows does), with features
// from the pool's own series and outcomes from the token's price.
//
// settle holds the token's USD price series from its reference pools
// (market.RefPools), most preferred first; the pool's own series is the last
// source. The token is dead at the end of a window when no source traded in
// the noPrice seconds before it; then the ratio is 0. Otherwise the ratio is
// TWAP15(end) / TWAP15(t) on the first source that traded in that lookback
// and has both TWAPs. Every series must cover the same minute range as s.
func StateWindows(s Series, w WindowSpec, pool string, core bool, settle []Series, noPrice int64) []StateWindow {
	first := s.FirstTrade()
	if first < 0 || len(s.Close) == 0 {
		return nil
	}
	start := first + w.MinHistSec
	if c := w.CreatedAt + w.MinAgeSec; c > start {
		start = c
	}
	if min := s.Start + int64(60*w.TWAPMinutes); min > start {
		start = min
	}
	start = (start + w.StepSec - 1) / w.StepSec * w.StepSec
	srcs := append(append([]Series{}, settle...), s)
	var out []StateWindow
	for t := start; t+Tenors[0] <= s.End()+60; t += w.StepSec {
		if s.VolumeSum(t, 86_400) < w.MinVol24h {
			continue
		}
		if p0, ok := s.TWAP(t, w.TWAPMinutes); !ok || p0 <= 0 {
			continue
		}
		f, ok := FeaturesAt(s, t, w.CreatedAt)
		if !ok {
			continue
		}
		sw := StateWindow{Pool: pool, Start: t, Core: core, Features: f}
		any := false
		for i, T := range Tenors {
			end := t + T
			if end > s.End()+60 {
				continue
			}
			sw.Out[i] = SettleOutcome(srcs, t, end, w.TWAPMinutes, noPrice)
			any = any || sw.Out[i].OK
		}
		if any {
			out = append(out, sw)
		}
	}
	return out
}

// SettleOutcome applies the token-level settlement rule to one window. The
// last source is the pool itself (Src -1).
func SettleOutcome(srcs []Series, t, end int64, twapMin int, noPrice int64) Outcome {
	alive := false
	for _, src := range srcs {
		if src.TradedIn(end-noPrice, end) {
			alive = true
			break
		}
	}
	if !alive {
		return Outcome{Dead: true, OK: true}
	}
	for j, src := range srcs {
		if !src.TradedIn(end-noPrice, end) {
			continue
		}
		p0, ok0 := src.TWAP(t, twapMin)
		p1, ok1 := src.TWAP(end, twapMin)
		if ok0 && ok1 && p0 > 0 {
			k := int8(j)
			if j == len(srcs)-1 {
				k = -1
			}
			return Outcome{Ratio: p1 / p0, OK: true, Src: k}
		}
	}
	return Outcome{}
}

// ---- State cells (SPEC 6.2) ----

// State is the discrete cell of a window or a live quote.
type State struct {
	AgeB  int
	VolT  int // 0 low, 1 mid, 2 high
	Trend int // 0 falling, 1 rising
}

func StateOf(f Features, cuts [2]float64) State {
	st := State{AgeB: AgeBucket(f.AgeHours)}
	switch {
	case f.Sigma < cuts[0]:
		st.VolT = 0
	case f.Sigma < cuts[1]:
		st.VolT = 1
	default:
		st.VolT = 2
	}
	if f.Trend >= 1 {
		st.Trend = 1
	}
	return st
}

// VolCuts are the terciles of sigma over the given (training) windows.
func VolCuts(ws []StateWindow) [2]float64 {
	if len(ws) == 0 {
		return [2]float64{}
	}
	xs := make([]float64, len(ws))
	for i, w := range ws {
		xs[i] = w.Sigma
	}
	sort.Float64s(xs)
	return [2]float64{xs[len(xs)/3], xs[2*len(xs)/3]}
}

// CellModel holds the training windows' outcome ratios per cell, at the
// three merge levels, for one tenor. Ratios are kept (not a mean) so any
// position curve can be priced from them.
type CellModel struct {
	Tenor   int64                `json:"tenor_sec"`
	Cuts    [2]float64           `json:"vol_cuts"`
	MinN    int                  `json:"min_windows"`
	Full    map[string][]float64 `json:"-"` // age/vol/trend
	AgeVol  map[string][]float64 `json:"-"` // age/vol
	Age     map[string][]float64 `json:"-"` // age
	Summary []CellSummary        `json:"cells"`
}

type CellSummary struct {
	Key string `json:"cell"`
	N   int    `json:"windows"`
}

func keyFull(s State) string   { return fmt.Sprintf("%d/%d/%d", s.AgeB, s.VolT, s.Trend) }
func keyAgeVol(s State) string { return fmt.Sprintf("%d/%d/*", s.AgeB, s.VolT) }
func keyAge(s State) string    { return fmt.Sprintf("%d/*/*", s.AgeB) }

// FitCells groups the training windows of tenor index ti into cells.
func FitCells(train []StateWindow, ti int, cuts [2]float64, minN int) *CellModel {
	m := &CellModel{Tenor: Tenors[ti], Cuts: cuts, MinN: minN,
		Full: map[string][]float64{}, AgeVol: map[string][]float64{}, Age: map[string][]float64{}}
	for _, w := range train {
		o := w.Out[ti]
		if !o.OK {
			continue
		}
		st := StateOf(w.Features, cuts)
		m.Full[keyFull(st)] = append(m.Full[keyFull(st)], o.Ratio)
		m.AgeVol[keyAgeVol(st)] = append(m.AgeVol[keyAgeVol(st)], o.Ratio)
		m.Age[keyAge(st)] = append(m.Age[keyAge(st)], o.Ratio)
	}
	for _, mp := range []map[string][]float64{m.Full, m.AgeVol, m.Age} {
		for k, v := range mp {
			m.Summary = append(m.Summary, CellSummary{k, len(v)})
		}
	}
	sort.Slice(m.Summary, func(i, j int) bool { return m.Summary[i].Key < m.Summary[j].Key })
	return m
}

// CellLookup is the cell a quote fell into after merging.
type CellLookup struct {
	OK     bool
	Level  string // the cell key used, e.g. "2/1/*"
	N      int
	Ratios []float64
}

// Lookup merges a cell with fewer than MinN windows into its parent: drop
// volume trend, then volatility. An age bucket below MinN is not priced.
func (m *CellModel) Lookup(st State) CellLookup {
	for _, c := range []struct {
		mp map[string][]float64
		k  string
	}{{m.Full, keyFull(st)}, {m.AgeVol, keyAgeVol(st)}, {m.Age, keyAge(st)}} {
		if rs := c.mp[c.k]; len(rs) >= m.MinN {
			return CellLookup{OK: true, Level: c.k, N: len(rs), Ratios: rs}
		}
	}
	return CellLookup{Level: keyAge(st), N: len(m.Age[keyAge(st)])}
}

// MeanLoss is the mean loss share over the cell for a position curve.
func (c CellLookup) MeanLoss(cv Curve) float64 {
	if len(c.Ratios) == 0 {
		return 0
	}
	var s float64
	for _, r := range c.Ratios {
		s += cv.LossShare(r)
	}
	return s / float64(len(c.Ratios))
}

// LossProb is the share of the cell's windows with any loss.
func (c CellLookup) LossProb(cv Curve) float64 {
	if len(c.Ratios) == 0 {
		return 0
	}
	n := 0
	for _, r := range c.Ratios {
		if cv.LossShare(r) > 0 {
			n++
		}
	}
	return float64(n) / float64(len(c.Ratios))
}

// ---- Experience factor (SPEC 6.2) ----

// ExpEvent is one ended window: when its outcome became known, its realized
// loss share and the loss share the cells predicted for it.
type ExpEvent struct {
	Known     int64
	Realized  float64
	Predicted float64
}

// Experience answers k_T queries over a time-sorted event list.
type Experience struct {
	ev     []ExpEvent
	cr, cp []float64 // prefix sums
}

func NewExperience(ev []ExpEvent) *Experience {
	sort.Slice(ev, func(i, j int) bool { return ev[i].Known < ev[j].Known })
	e := &Experience{ev: ev, cr: make([]float64, len(ev)+1), cp: make([]float64, len(ev)+1)}
	for i, x := range ev {
		e.cr[i+1] = e.cr[i] + x.Realized
		e.cp[i+1] = e.cp[i] + x.Predicted
	}
	return e
}

// K is clamp(Σ realized / Σ predicted, lo, hi) over events known in
// [t − lookback, t); 1 when there is none.
func (e *Experience) K(t, lookback int64, lo, hi float64) (float64, int) {
	i := sort.Search(len(e.ev), func(i int) bool { return e.ev[i].Known >= t-lookback })
	j := sort.Search(len(e.ev), func(i int) bool { return e.ev[i].Known >= t })
	if j <= i {
		return 1, 0
	}
	r, p := e.cr[j]-e.cr[i], e.cp[j]-e.cp[i]
	if p <= 0 {
		return 1, j - i
	}
	return clamp(r/p, lo, hi), j - i
}
