package pricing

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

func TestProportionalPayoutVectors(t *testing.T) {
	b, err := os.ReadFile("../../vectors/cover.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Curve    [16]uint32 `json:"curve"`
		Coverage uint64     `json:"coverage"`
		Entry    uint64     `json:"entry"`
		Cases    []struct {
			Price, Payout uint64
		} `json:"cases"`
		C1 struct{ Coverage, Price, Payout uint64 } `json:"c1pct"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	c := Curve(v.Curve)
	for _, k := range v.Cases {
		got, err := ProportionalPayout(v.Coverage, v.Entry, k.Price, c)
		if err != nil || got != k.Payout {
			t.Errorf("price %d: got %d (%v), want %d", k.Price, got, err, k.Payout)
		}
	}
	if got, _ := ProportionalPayout(v.C1.Coverage, v.Entry, v.C1.Price, c); got != v.C1.Payout {
		t.Errorf("c=1%%: got %d want %d", got, v.C1.Payout)
	}
	bad := c
	bad[3], bad[4] = bad[4], bad[3]
	if _, err := ProportionalPayout(1, 10, 5, bad); err == nil {
		t.Error("non-monotone curve accepted")
	}
}

func TestCurveFromSpotPosition(t *testing.T) {
	p := Defaults()
	pos, _, err := SpotPosition(2.5, 1000, p.BinStepBps, p.BinsBelow, p.BinsAbove)
	if err != nil {
		t.Fatal(err)
	}
	c := CurveFromPosition(pos)
	if !c.Valid() {
		t.Fatalf("curve invalid: %v", c)
	}
	// Below the range the position is all token: V = Q·P, so v(r) is linear in r.
	q, v0 := pos.Q(), pos.V0()
	for _, r := range []float64{0.2, 0.5, 0.7} {
		want := q * 2.5 * r / v0
		if got := c.ValueShare(r); math.Abs(got-want) > 1e-5 {
			t.Errorf("v(%.1f) = %.6f, want %.6f", r, got, want)
		}
	}
	if c.LossShare(0) != 1 || c.LossShare(1.2) != 0 {
		t.Error("dead pool must lose everything, above P0 nothing")
	}
}

func TestQuoteCover(t *testing.T) {
	p := Defaults()
	var c Curve
	for j := range c {
		c[j] = uint32(j * PPM / 15)
	}
	c[15] = PPM
	cell := CellLookup{OK: true, Level: "1/*/*", N: 300, Ratios: []float64{1, 1, 0.5, 0}} // loss 0, 0, 0.5, 1 -> mean 0.375
	q, err := QuoteCover(p, CoverInput{C: 0.3, V0: 1000, Curve: c, Cell: cell, K: 1.2, RakeAvail: 1000})
	if err != nil {
		t.Fatal(err)
	}
	// EL = 1.2*0.375 = 0.45; expected payout = 300*0.45 = 135; gross = 162; subsidy = 67.5; premium = 94.5
	if math.Abs(q.EL-0.45) > 1e-5 || math.Abs(q.Gross-162) > 1e-3 || math.Abs(q.Subsidy-67.5) > 1e-3 || math.Abs(q.Premium-94.5) > 1e-3 {
		t.Fatalf("got %+v", q)
	}
	// No rake: no subsidy.
	q, _ = QuoteCover(p, CoverInput{C: 0.3, V0: 1000, Curve: c, Cell: cell, K: 1.2})
	if q.Subsidy != 0 || math.Abs(q.Premium-162) > 1e-3 {
		t.Fatalf("no rake: %+v", q)
	}
	// Floor.
	q, _ = QuoteCover(p, CoverInput{C: 0.01, V0: 10, Curve: c, Cell: CellLookup{OK: true, Ratios: []float64{1}}, K: 1})
	if !q.FloorApplied || q.Premium != 0.10 {
		t.Fatalf("floor: %+v", q)
	}
	if _, err := QuoteCover(p, CoverInput{C: 0.31, V0: 1000, Curve: c, Cell: cell, K: 1}); err == nil {
		t.Error("c above 30% accepted")
	}
	if _, err := QuoteCover(p, CoverInput{C: 0.3, V0: 1000, Curve: c, Cell: CellLookup{}, K: 1}); err != ErrNotPriced {
		t.Error("unpriced cell accepted")
	}
}

func TestCellMergeAndExperience(t *testing.T) {
	var ws []StateWindow
	add := func(age, sigma, trend float64, n int) {
		for i := 0; i < n; i++ {
			w := StateWindow{Features: Features{AgeHours: age, Sigma: sigma, Trend: trend}}
			w.Out[0] = Outcome{Ratio: 0.9, OK: true}
			ws = append(ws, w)
		}
	}
	add(30, 0.01, 2, 300)  // 1/0/1: full cell
	add(30, 0.01, 0.5, 50) // 1/0/0: merges to 1/0/*
	add(30, 0.05, 2, 10)   // 1/2/1 and 1/2/*: merge to 1/*/*
	add(5, 0.01, 2, 10)    // bucket 0: not priced
	m := FitCells(ws, 0, [2]float64{0.02, 0.04}, 300)
	cases := map[State]string{{1, 0, 1}: "1/0/1", {1, 0, 0}: "1/0/*", {1, 2, 1}: "1/*/*"}
	for st, want := range cases {
		if l := m.Lookup(st); !l.OK || l.Level != want {
			t.Errorf("%v: got %+v want %s", st, l.Level, want)
		}
	}
	if l := m.Lookup(State{0, 0, 1}); l.OK {
		t.Error("bucket with 10 windows priced")
	}
	e := NewExperience([]ExpEvent{{Known: 10, Realized: 3, Predicted: 1}, {Known: 20, Realized: 0, Predicted: 1}, {Known: 100, Realized: 50, Predicted: 1}})
	if k, n := e.K(30, 25, 0.8, 3); n != 2 || k != 1.5 {
		t.Errorf("k=%v n=%d", k, n)
	}
	if k, _ := e.K(101, 5, 0.8, 3); k != 3 {
		t.Errorf("clamp hi: %v", k)
	}
	if k, n := e.K(5, 5, 0.8, 3); k != 1 || n != 0 {
		t.Errorf("empty: %v", k)
	}
}

func TestTiers(t *testing.T) {
	big, small := 2e6, 100e3
	cases := []struct {
		in   TierInput
		want int
	}{
		{TierInput{AgeHours: 10}, TierNew},
		{TierInput{AgeHours: 100}, TierEmerging},
		{TierInput{AgeHours: 20 * 24}, TierEstablished},
		{TierInput{AgeHours: 20 * 24, Flags: true}, TierEmerging},
		{TierInput{AgeHours: 40 * 24, Core: true}, TierCore},
		{TierInput{AgeHours: 40 * 24, Core: true, TVLUSD: &small}, TierEmerging},
		{TierInput{AgeHours: 40 * 24, Core: true, TVLUSD: &big}, TierCore},
		{TierInput{AgeHours: 20 * 24, Core: true}, TierEstablished},
	}
	for _, c := range cases {
		if got := Tier(c.in); got != c.want {
			t.Errorf("%+v: got %s want %s", c.in, TierNames[got], TierNames[c.want])
		}
	}
}

func TestPredictSplitVector(t *testing.T) {
	b, _ := os.ReadFile("../../vectors/cover.json")
	var v struct {
		P struct {
			Losing  uint64   `json:"losing"`
			Winning []uint64 `json:"winning"`
			Pays    []uint64 `json:"winner_payouts"`
			Rake    uint64   `json:"rake"`
		} `json:"predict_split"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	pays, rake, err := PredictSplit(v.P.Losing, v.P.Winning)
	if err != nil || rake != v.P.Rake || pays[0] != v.P.Pays[0] || pays[1] != v.P.Pays[1] {
		t.Fatalf("got %v %d %v", pays, rake, err)
	}
	// Dust goes to the rake: 3 winners of 1 on L = 10 -> shares floor(8*10/30) = 2 each, rake 4.
	pays, rake, _ = PredictSplit(10, []uint64{1, 1, 1})
	if rake != 4 || pays[0] != 3 {
		t.Fatalf("dust: %v %d", pays, rake)
	}
	if _, _, err := PredictSplit(10, nil); err == nil {
		t.Fatal("no winner must refund")
	}
}

func TestStateWindows(t *testing.T) {
	// 3 days of minute bars at price 1 (with a tiny wiggle so sigma > 0),
	// $200/min volume, then a 50% drop on day 3, then no trade at all.
	var cs []Candle
	created := int64(0)
	for m := int64(0); m < 3*1440; m++ {
		p := 1 + 0.001*float64(m%2)
		if m >= 2*1440+600 {
			p = 0.5
		}
		cs = append(cs, Candle{TS: m * 60, Close: p, Volume: 200})
	}
	end := int64(5 * 86400)
	s := NewSeries(cs, 0, end)
	spec := WindowSpec{StepSec: 900, TWAPMinutes: 15, DeadAfter: 86400, CreatedAt: created,
		MinAgeSec: 6 * 3600, MinHistSec: 6 * 3600, MinVol24h: 100_000}
	ws := StateWindows(s, spec, "P", true, nil, 3600)
	if len(ws) == 0 {
		t.Fatal("no windows")
	}
	var sawDrop, sawDead bool
	for _, w := range ws {
		if w.AgeHours < 70 && (w.Sigma <= 0 || w.Trend <= 0) {
			t.Fatalf("features: %+v", w.Features)
		}
		if w.Start == 2*86400 { // 1h window, before the drop at minute 2*1440+600
			if o := w.Out[0]; !o.OK || math.Abs(o.Ratio-1) > 0.01 {
				t.Errorf("flat 1h: %+v", o)
			}
			// Token-level rule: the last trade is inside the 60 minutes
			// before the end, so this window is alive at the dropped price.
			if o := w.Out[3]; !o.OK || o.Dead || math.Abs(o.Ratio-0.5) > 0.01 {
				t.Errorf("24h ending as trading stops is not dead: %+v", o)
			}
		}
		if w.Start == 2*86400-7*3600 {
			if o := w.Out[3]; !o.OK || o.Dead || math.Abs(o.Ratio-0.5) > 0.01 {
				t.Errorf("24h across the drop: %+v", o)
			}
		}
		if w.Start == 2*86400+600*60+30*60 && w.Drop1h < -0.4 {
			sawDrop = true
		}
		for _, o := range w.Out {
			if o.Dead {
				sawDead = true
			}
		}
	}
	if !sawDrop {
		t.Error("1h drop not seen 30 minutes after the fall")
	}
	if !sawDead {
		t.Error("no dead outcome although trading stops for 2 days")
	}
}

func TestSettleOutcomeTokenLevel(t *testing.T) {
	// The pool stops trading at minute 120; the token's reference pool keeps
	// trading at a flat price. The token is not dead: settle on the reference.
	var own, ref []Candle
	for m := int64(0); m < 600; m++ {
		if m < 120 {
			own = append(own, Candle{TS: m * 60, Close: 2, Volume: 10})
		}
		ref = append(ref, Candle{TS: m * 60, Close: 1, Volume: 10})
	}
	so, sr := NewSeries(own, 0, 600*60), NewSeries(ref, 0, 600*60)
	o := SettleOutcome([]Series{sr, so}, 60*60, 400*60, 15, 3600)
	if !o.OK || o.Dead || o.Ratio != 1 || o.Src != 0 {
		t.Fatalf("ref alive: %+v", o)
	}
	// No reference: the own pool alone has been silent for over 60 minutes.
	o = SettleOutcome([]Series{so}, 60*60, 400*60, 15, 3600)
	if !o.OK || !o.Dead {
		t.Fatalf("own silent: %+v", o)
	}
	// Own pool traded within the last 60 minutes: alive, ratio from itself.
	o = SettleOutcome([]Series{so}, 30*60, 150*60, 15, 3600)
	if !o.OK || o.Dead || o.Ratio != 1 || o.Src != -1 {
		t.Fatalf("own recent: %+v", o)
	}
}
