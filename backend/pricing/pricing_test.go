package pricing

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

type vectors struct {
	PayoutUnits []struct {
		Coverage uint64 `json:"coverage"`
		K1       uint64 `json:"k1"`
		K2       uint64 `json:"k2"`
		Price    uint64 `json:"price"`
		Payout   uint64 `json:"payout"`
	} `json:"payout_units"`
	Position struct {
		P0            float64 `json:"p0"`
		AmountUSD     float64 `json:"amount_usd"`
		BinStepBps    int     `json:"bin_step_bps"`
		BinsBelow     int     `json:"bins_below"`
		BinsAbove     int     `json:"bins_above"`
		Bins          []Bin   `json:"bins"`
		SwapUSD       float64 `json:"swap_usd"`
		V0            float64 `json:"v0"`
		Q             float64 `json:"q"`
		Lower         float64 `json:"lower"`
		MinDeductible float64 `json:"min_deductible"`
		ValueAt       []struct {
			Price float64 `json:"price"`
			Value float64 `json:"value"`
		} `json:"value_at"`
	} `json:"position"`
	Cover struct {
		Deductible float64 `json:"deductible"`
		K2Frac     float64 `json:"k2_frac"`
		K1         float64 `json:"k1"`
		K2         float64 `json:"k2"`
		Coverage   float64 `json:"coverage"`
		PayoutAt   []struct {
			Price  float64 `json:"price"`
			Payout float64 `json:"payout"`
		} `json:"payout_at"`
	} `json:"cover"`
	Premium struct {
		Own []struct {
			Ratio   float64 `json:"ratio"`
			InRange float64 `json:"in_range"`
			Dead    bool    `json:"dead"`
		} `json:"own"`
		Cohort []struct {
			Ratio float64 `json:"ratio"`
		} `json:"cohort"`
		FairOwn    float64 `json:"fair_own"`
		FairCohort float64 `json:"fair_cohort"`
		OwnWeight  float64 `json:"own_weight"`
		Fair       float64 `json:"fair"`
		FloorUSD   float64 `json:"floor_usd"`
		Clean      struct {
			Premium   float64 `json:"premium"`
			RugPerDay float64 `json:"rug_per_day"`
			Margin    float64 `json:"margin"`
		} `json:"clean"`
		Risky struct {
			Flags     int     `json:"flags"`
			NetBuy1h  float64 `json:"net_buy_1h"`
			TVL       float64 `json:"tvl"`
			RugPerDay float64 `json:"rug_per_day"`
			RugUSD    float64 `json:"rug_usd"`
			Premium   float64 `json:"premium"`
		} `json:"risky"`
	} `json:"premium"`
	APR struct {
		Volume24h    float64 `json:"volume_24h"`
		Volume6h     float64 `json:"volume_6h"`
		FeeRate      float64 `json:"fee_rate"`
		TVL          float64 `json:"tvl"`
		QuoteReserve float64 `json:"quote_reserve"`
		TermHours    float64 `json:"term_hours"`
		HoldDays     float64 `json:"hold_days"`
		FairAPR      float64 `json:"fair_apr"`
		MarginAPR    float64 `json:"margin_apr"`
		FeeUSD       float64 `json:"fee_usd"`
		FeeAPR       float64 `json:"fee_apr"`
		HeadlineAPR  float64 `json:"headline_apr"`
		EntryCost    float64 `json:"entry_cost"`
		PremiumAPR   float64 `json:"premium_apr"`
		EntryCostAPR float64 `json:"entry_cost_apr"`
		NetAPR       float64 `json:"net_apr"`
	} `json:"apr"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("../../vectors/pricing.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %.12g, want %.12g", name, got, want)
	}
}

func TestPayoutUnitsVectors(t *testing.T) {
	v := loadVectors(t)
	if len(v.PayoutUnits) < 8 {
		t.Fatalf("only %d payout vectors loaded", len(v.PayoutUnits))
	}
	for _, c := range v.PayoutUnits {
		got, err := PayoutUnits(c.Coverage, c.K1, c.K2, c.Price)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.Payout {
			t.Errorf("payout(%d,%d,%d,%d) = %d, want %d", c.Coverage, c.K1, c.K2, c.Price, got, c.Payout)
		}
	}
	if _, err := PayoutUnits(1, 5, 5, 1); err == nil {
		t.Error("k2 == k1 must be rejected")
	}
}

func TestPositionVectors(t *testing.T) {
	v := loadVectors(t).Position
	pos, swap, err := SpotPosition(v.P0, v.AmountUSD, v.BinStepBps, v.BinsBelow, v.BinsAbove)
	if err != nil {
		t.Fatal(err)
	}
	if len(pos.Bins) != len(v.Bins) {
		t.Fatalf("bins = %d, want %d", len(pos.Bins), len(v.Bins))
	}
	for i, b := range v.Bins {
		near(t, "bin price", pos.Bins[i].Price, b.Price)
		near(t, "bin x", pos.Bins[i].X, b.X)
		near(t, "bin y", pos.Bins[i].Y, b.Y)
	}
	near(t, "swap", swap, v.SwapUSD)
	near(t, "V0", pos.V0(), v.V0)
	near(t, "Q", pos.Q(), v.Q)
	near(t, "L", pos.Lower(), v.Lower)
	near(t, "Loss(L)/V0", pos.MinDeductible(), v.MinDeductible)
	for _, c := range v.ValueAt {
		near(t, "V(P)", pos.Value(c.Price), c.Value)
	}
}

func TestCoverVectors(t *testing.T) {
	vs := loadVectors(t)
	p := vs.Position
	pos, _, _ := SpotPosition(p.P0, p.AmountUSD, p.BinStepBps, p.BinsBelow, p.BinsAbove)
	c, err := NewCover(pos, vs.Cover.Deductible, vs.Cover.K2Frac)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "K1", c.K1, vs.Cover.K1)
	near(t, "K2", c.K2, vs.Cover.K2)
	near(t, "C", c.C, vs.Cover.Coverage)
	for _, pa := range vs.Cover.PayoutAt {
		near(t, "payout", c.Payout(pa.Price), pa.Payout)
	}
	// Promise (SPEC 5.2): above K2, loss net of payout never exceeds X*V0.
	for p := c.K2; p <= pos.Upper()*1.2; p += 0.001 {
		loss := c.V0 - pos.Value(p) - c.Payout(p)
		if loss > c.X*c.V0+1e-9 {
			t.Fatalf("at P=%.3f loss %.6f exceeds X*V0 %.6f", p, loss, c.X*c.V0)
		}
	}
	if _, err := NewCover(pos, 0.2, 0.2); err != ErrDeductibleTooLow {
		t.Errorf("X below Loss(L)/V0: err = %v", err)
	}
}

func vectorMarket(vs vectors) (Params, Market, Request, []Window, []Window) {
	p := Defaults()
	pp := vs.Position
	p.BinStepBps, p.BinsBelow, p.BinsAbove = pp.BinStepBps, pp.BinsBelow, pp.BinsAbove
	p.K2Frac = vs.Cover.K2Frac
	var own, cohort []Window
	for _, w := range vs.Premium.Own {
		own = append(own, Window{Ratio: w.Ratio, Dead: w.Dead, InRange: w.InRange})
	}
	for _, w := range vs.Premium.Cohort {
		cohort = append(cohort, Window{Ratio: w.Ratio})
	}
	top, nb := 40.0, 1000.0
	a := vs.APR
	m := Market{P0: pp.P0, TVLUSD: a.TVL, Volume24hUSD: a.Volume24h, Volume6hUSD: a.Volume6h,
		FeeRate: a.FeeRate, QuoteReserveUSD: a.QuoteReserve, NetBuy1hUSD: &nb, Top10Pct: &top}
	r := Request{AmountUSD: pp.AmountUSD, X: vs.Cover.Deductible, TermHours: a.TermHours, HoldDays: a.HoldDays}
	return p, m, r, own, cohort
}

func TestPremiumAndAPRVectors(t *testing.T) {
	vs := loadVectors(t)
	p, m, r, own, cohort := vectorMarket(vs)
	q, err := Price(p, m, r, own, cohort)
	if err != nil {
		t.Fatal(err)
	}
	pr := vs.Premium
	near(t, "fair_own", q.FairOwn, pr.FairOwn)
	near(t, "fair_cohort", q.FairCohort, pr.FairCohort)
	near(t, "w", q.OwnWeight, pr.OwnWeight)
	near(t, "fair", q.Fair, pr.Fair)
	near(t, "R clean", q.RugPerDay, pr.Clean.RugPerDay)
	near(t, "premium clean", q.Premium, pr.Clean.Premium)
	a := vs.APR
	near(t, "fee_usd", q.FeeUSD, a.FeeUSD)
	near(t, "fee_apr", q.FeeAPR, a.FeeAPR)
	near(t, "headline", q.HeadlineAPR, a.HeadlineAPR)
	near(t, "entry_cost", q.EntryCost, a.EntryCost)
	near(t, "premium_apr", q.PremiumAPR, a.PremiumAPR)
	near(t, "entry_apr", q.EntryAPR, a.EntryCostAPR)
	near(t, "net_apr", q.NetAPR, a.NetAPR)
	near(t, "margin", q.MarginUSD, pr.Clean.Margin)
	near(t, "fair_apr", q.FairAPR, a.FairAPR)
	near(t, "margin_apr", q.MarginAPR, a.MarginAPR)
	near(t, "fair+rug+margin = premium", q.FairAPR+q.RugAPR+q.MarginAPR+q.FloorAPR, q.PremiumAPR)

	// Risky token: every rug flag on. The vectors check the surcharge
	// formula with the spec's starting rates, not the defaults (which are 0
	// for flags unobservable historically, M2).
	p.RugMintAuthority, p.RugTop10Over50, p.RugTop10Over70, p.RugNetSelling = 0.005, 0.005, 0.01, 0.005
	m.MintAuthority, m.Top10Pct = true, nil
	nb := pr.Risky.NetBuy1h
	m.NetBuy1hUSD = &nb
	m.TVLUSD = pr.Risky.TVL
	q, err = Price(p, m, r, own, cohort)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "R risky", q.RugPerDay, pr.Risky.RugPerDay)
	near(t, "R*C", q.RugUSD, pr.Risky.RugUSD)
	near(t, "premium risky", q.Premium, pr.Risky.Premium)
	if len(q.RugFlags) != pr.Risky.Flags {
		t.Errorf("flags = %v, want %d", q.RugFlags, pr.Risky.Flags)
	}
}

func TestPremiumFloorAndCap(t *testing.T) {
	vs := loadVectors(t)
	p, m, r, _, _ := vectorMarket(vs)
	flat := []Window{{Ratio: 1}, {Ratio: 1.1}}
	q, err := Price(p, m, r, flat, flat)
	if err != nil {
		t.Fatal(err)
	}
	if !q.PremiumMin || math.Abs(q.Premium-vs.Premium.FloorUSD) > 1e-12 {
		t.Errorf("floor: premium %.6f, floor applied %v", q.Premium, q.PremiumMin)
	}
	near(t, "floor_apr", q.FloorAPR, q.PremiumAPR)
	p.RugMintAuthority = 0.5
	_, r2 := RugSurcharge(p, Market{MintAuthority: true})
	if r2 != p.RugCapPerDay {
		t.Errorf("cap: R = %v", r2)
	}
}

func TestSeriesAndWindows(t *testing.T) {
	// 3 days of minutes; price 1 for 2 days, then the pool goes silent.
	from := int64(1_800_000_000) / 900 * 900
	var cs []Candle
	for i := 0; i < 2*1440; i++ {
		cs = append(cs, Candle{TS: from + int64(i)*60, Close: 1, Volume: 100})
	}
	s := NewSeries(cs, from, from+3*86_400-60)
	if v, ok := s.TWAP(from+900, 15); !ok || v != 1 {
		t.Fatalf("TWAP = %v %v", v, ok)
	}
	if !s.TradedIn(from+86_400, from+86_400+60) || s.TradedIn(from+2*86_400, from+3*86_400) {
		t.Fatal("TradedIn")
	}
	ws := Windows(s, WindowSpec{TermSec: 86_400, StepSec: 900, TWAPMinutes: 15, DeadAfter: 86_400,
		CreatedAt: from, MinAgeSec: 6 * 3600, MinHistSec: 6 * 3600, MinVol24h: 0, RangeLo: 0.8, RangeHi: 1.2})
	if len(ws) == 0 {
		t.Fatal("no windows")
	}
	// The series ends 3 days after from; trades stop at 2 days. A window
	// ending at e is dead only if no trade in [e, e+24h) and that day is
	// inside the series: e = 2 days exactly. Windows ending in (1d, 2d)
	// see a later trade and are live; later ends have unknown labels.
	var dead, live int
	for _, w := range ws {
		end := w.Start + 86_400
		if w.Dead {
			dead++
			if w.Ratio != 0 || end != from+2*86_400 {
				t.Fatalf("dead window end %d ratio %v", end-from, w.Ratio)
			}
		} else {
			live++
			if w.Ratio != 1 || end >= from+2*86_400 {
				t.Fatalf("live window end %d ratio %v", end-from, w.Ratio)
			}
		}
	}
	if dead != 1 || live == 0 {
		t.Fatalf("dead %d live %d", dead, live)
	}
	// Quiet is not dead: a pool silent for 20h then trading again.
	var cq []Candle
	for i := 0; i < 4*1440; i++ {
		if i >= 2*1440 && i < 2*1440+20*60 {
			continue
		}
		cq = append(cq, Candle{TS: from + int64(i)*60, Close: 1, Volume: 1})
	}
	sq := NewSeries(cq, from, from+4*86_400-60)
	for _, w := range Windows(sq, WindowSpec{TermSec: 86_400, StepSec: 900, TWAPMinutes: 15, DeadAfter: 86_400,
		CreatedAt: from, MinAgeSec: 0, MinHistSec: 0, MinVol24h: 0, RangeLo: 0.8, RangeHi: 1.2}) {
		if w.Dead {
			t.Fatalf("quiet pool window at %d labeled dead", w.Start-from)
		}
	}
	if AgeBucket(23) != 0 || AgeBucket(24) != 1 || AgeBucket(72) != 2 || AgeBucket(14*24) != 3 {
		t.Error("age buckets")
	}
	if TVLBucket(99_999) != 0 || TVLBucket(100_000) != 1 || TVLBucket(1_000_000) != 2 {
		t.Error("tvl buckets")
	}
}

func TestHardBlocks(t *testing.T) {
	no, yes, unk := "no", "yes", "unknown"
	for _, hp := range []*string{&no, &unk, nil} {
		if b := HardBlocks(TokenSafety{IsHoneypot: hp, MintChecked: true}); len(b) != 0 {
			t.Fatalf("clean token blocked (honeypot %v): %v", hp, b)
		}
	}
	cases := []TokenSafety{
		{IsHoneypot: &yes, MintChecked: true},
		{IsHoneypot: &no, MintChecked: true, FreezeAuthority: true},
		{IsHoneypot: &no, MintChecked: true, TransferFee: true},
		{IsHoneypot: &no, MintChecked: true, TransferHook: true},
		{IsHoneypot: &no, MintChecked: false},
	}
	for i, c := range cases {
		if len(HardBlocks(c)) == 0 {
			t.Errorf("case %d not blocked", i)
		}
	}
	if MarketHours([]string{"Solana Ecosystem", "Tokenized Stocks"}) != "Tokenized Stocks" || MarketHours([]string{"Meme"}) != "" {
		t.Error("market hours")
	}
	if len(Ineligible(Defaults(), 1e6, 1e6, 100, 100, "Tokenized Stocks")) != 1 || len(Ineligible(Defaults(), 1e6, 1e6, 100, 100, "")) != 0 {
		t.Error("ineligible market hours")
	}
}
