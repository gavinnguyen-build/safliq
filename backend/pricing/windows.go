package pricing

import "math"

// Candle is a closed one-minute bar; TS is the bar's start in unix seconds.
type Candle struct {
	TS     int64
	Close  float64
	Volume float64
}

// Series is a minute grid from Start: minute i covers [Start+60i, Start+60i+60).
// CoinGecko's include_empty_intervals=true fills zero-volume bars only
// between trades, not after the last one (checked live, SPEC 17), so a
// minute with no bar is a minute with no trade: its volume is 0 and its
// close is the last traded close. Close is NaN before the first trade.
type Series struct {
	Start  int64
	Close  []float64
	Volume []float64
}

// NewSeries lays candles (any order) on the minute grid [from, to].
func NewSeries(cs []Candle, from, to int64) Series {
	from, to = from/60*60, to/60*60
	if to < from {
		return Series{Start: from}
	}
	n := int((to-from)/60) + 1
	s := Series{Start: from, Close: make([]float64, n), Volume: make([]float64, n)}
	raw := make([]float64, n)
	for i := range raw {
		raw[i] = math.NaN()
	}
	for _, c := range cs {
		i := int((c.TS/60*60 - from) / 60)
		if i < 0 || i >= n {
			continue
		}
		raw[i] = c.Close
		s.Volume[i] += c.Volume
	}
	last := math.NaN()
	for i := 0; i < n; i++ {
		if !math.IsNaN(raw[i]) && raw[i] > 0 {
			last = raw[i]
		}
		s.Close[i] = last
	}
	return s
}

func (s Series) End() int64 { return s.Start + int64(len(s.Close)-1)*60 }

// idx is the index of the bar starting at ts, or -1 outside the grid.
func (s Series) idx(ts int64) int {
	if ts < s.Start || ts%60 != 0 {
		return -1
	}
	i := int((ts - s.Start) / 60)
	if i >= len(s.Close) {
		return -1
	}
	return i
}

// TWAP is the mean close of the n bars ending at t, i.e. bars starting at
// t-60n .. t-60 (SPEC 5.3). ok is false when any bar has no price yet.
func (s Series) TWAP(t int64, n int) (float64, bool) {
	first := s.idx(t - int64(60*n))
	last := s.idx(t - 60)
	if first < 0 || last < 0 {
		return 0, false
	}
	var sum float64
	for i := first; i <= last; i++ {
		if math.IsNaN(s.Close[i]) {
			return 0, false
		}
		sum += s.Close[i]
	}
	return sum / float64(n), true
}

// TradedIn reports whether any bar starting in [from, to) has volume.
func (s Series) TradedIn(from, to int64) bool {
	if from < s.Start {
		from = s.Start
	}
	for ts := (from + 59) / 60 * 60; ts < to; ts += 60 {
		i := s.idx(ts)
		if i < 0 {
			break
		}
		if s.Volume[i] > 0 {
			return true
		}
	}
	return false
}

// VolumeSum is the total volume of the bars in [t-dur, t).
func (s Series) VolumeSum(t, dur int64) float64 {
	from := t - dur
	if from < s.Start {
		from = s.Start
	}
	var v float64
	for ts := from / 60 * 60; ts < t; ts += 60 {
		if i := s.idx(ts); i >= 0 {
			v += s.Volume[i]
		}
	}
	return v
}

// FirstTrade is the start of the first bar with a price, or -1.
func (s Series) FirstTrade() int64 {
	for i, c := range s.Close {
		if !math.IsNaN(c) {
			return s.Start + int64(i)*60
		}
	}
	return -1
}

// Window is one historical outcome (SPEC 6.2).
type Window struct {
	Start   int64   `json:"start"`
	Ratio   float64 `json:"ratio"` // TWAP15(t+T)/TWAP15(t), 0 if dead
	Dead    bool    `json:"dead"`
	InRange float64 `json:"in_range"` // share of minutes inside [lo, hi]·TWAP15(t)
	// Context for cohort bucketing and calibration.
	AgeHours  float64 `json:"age_hours"`
	Vol24hUSD float64 `json:"vol24h_usd"`
}

// WindowSpec says which windows to build from a series.
type WindowSpec struct {
	TermSec     int64
	StepSec     int64
	TWAPMinutes int
	DeadAfter   int64   // historical dead label: no trade at all in this long after the end (SPEC 5.4)
	CreatedAt   int64   // pool creation time, unix seconds
	MinAgeSec   int64   // eligibility at t: pool age (SPEC 6.1)
	MinHistSec  int64   // eligibility at t: minute-candle history (SPEC 6.1)
	MinVol24h   float64 // eligibility at t: trailing 24h volume (SPEC 6.1)
	RangeLo     float64 // L/P0, for in_range
	RangeHi     float64 // U/P0
}

// Windows builds every window that starts on the step grid, ends inside the
// series, and starts at a time the pool would have met the eligibility rules
// that can be checked from candles (age, history, 24h volume; historical TVL
// is not available). A window ends dead when the pool has no trade at all
// in the DeadAfter seconds after its end (SPEC 5.4 historical label). A
// window whose end is followed by no trade yet but less than DeadAfter of
// data is skipped: its label is not known yet.
func Windows(s Series, w WindowSpec) []Window {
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
	var out []Window
	for t := start; t+w.TermSec <= s.End()+60; t += w.StepSec {
		vol24 := s.VolumeSum(t, 86_400)
		if vol24 < w.MinVol24h {
			continue
		}
		p0, ok := s.TWAP(t, w.TWAPMinutes)
		if !ok || p0 <= 0 {
			continue
		}
		end := t + w.TermSec
		win := Window{Start: t, AgeHours: float64(t-w.CreatedAt) / 3600, Vol24hUSD: vol24}
		if !s.TradedIn(end, end+w.DeadAfter) {
			if end+w.DeadAfter > s.End()+60 {
				continue // no trade yet, but the lookahead is not over
			}
			win.Dead = true
		} else {
			p1, ok := s.TWAP(end, w.TWAPMinutes)
			if !ok {
				continue
			}
			win.Ratio = p1 / p0
		}
		win.InRange = inRange(s, t, end, p0*w.RangeLo, p0*w.RangeHi)
		out = append(out, win)
	}
	return out
}

func inRange(s Series, from, to int64, lo, hi float64) float64 {
	n, in := 0, 0
	for ts := from; ts < to; ts += 60 {
		i := s.idx(ts)
		if i < 0 || math.IsNaN(s.Close[i]) {
			continue
		}
		n++
		if c := s.Close[i]; c >= lo && c <= hi {
			in++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(in) / float64(n)
}

// Age buckets (SPEC 6.2): <1 day, 1-3 days, 3-14 days, >14 days.
func AgeBucket(hours float64) int {
	switch {
	case hours < 24:
		return 0
	case hours < 72:
		return 1
	case hours < 14*24:
		return 2
	default:
		return 3
	}
}

// TVL buckets (SPEC 6.2): <$100k, $100k-$1M, >$1M.
func TVLBucket(usd float64) int {
	switch {
	case usd < 100_000:
		return 0
	case usd < 1_000_000:
		return 1
	default:
		return 2
	}
}
