// Command validate is the one-shot Cover v2 validation (SPEC 6.8): per tier
// and tenor, fit the state cells on windows whose outcome was known before
// Dec 6 00:00 UTC, then price every window starting Dec 6-13 with the same
// pricing.QuoteCover call as a live quote and compare premiums with payouts.
//
// Nothing here is tuned after the result is seen. Primary loss ratio: the
// proportional cover at c = 30% of a $1,000 default-range position, before
// subsidy, over windows that were not "Cover paused" (the cover a user could
// have bought). The all-windows figure is reported next to it.
//
// Run 2 (user decision 2026-12-13, option 2): settlement is token-level
// (SPEC 5.3, 5.4). Outcomes use the token's reference pools plus the pool
// itself; dead means no trade in any of them for the 60 minutes before the
// end. An explicit Core sample is added. Same split, run once.
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/validate
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

var bucketNames = []string{"<1d", "1-3d", "3-14d", ">14d"}

type agg struct {
	N        int     `json:"windows"`
	Paid     int     `json:"windows_paid"`
	Premiums float64 `json:"premiums"`
	Payouts  float64 `json:"payouts"`
	LR       float64 `json:"loss_ratio"`
}

func (a *agg) add(prem, pay float64) {
	a.N++
	a.Premiums += prem
	a.Payouts += pay
	if pay > 0 {
		a.Paid++
	}
}
func (a *agg) done() {
	if a.Premiums > 0 {
		a.LR = a.Payouts / a.Premiums
	}
}

type decile struct {
	N         int     `json:"windows"`
	Predicted float64 `json:"predicted_mean_loss"`
	Realized  float64 `json:"realized_mean_loss"`
}

type result struct {
	Tier        string          `json:"tier"`
	Tenor       string          `json:"tenor"`
	TenorSec    int64           `json:"tenor_sec"`
	Sold        agg             `json:"sold"` // not paused
	All         agg             `json:"all_windows"`
	ByBucket    map[string]*agg `json:"by_age_bucket"` // sold
	Paused      int             `json:"paused_windows"`
	PausedShare float64         `json:"paused_share"`
	NotPriced   int             `json:"not_priced_windows"`
	Deciles     []decile        `json:"reliability_deciles"`
	MeanK       float64         `json:"mean_k"`
	FloorShare  float64         `json:"floor_share"`
	Pass        bool            `json:"pass"`
	Why         string          `json:"why,omitempty"`
	CellsUsed   map[string]int  `json:"cells_used"`
	Pools       int             `json:"pools"`
	pools       map[string]bool
	preds       [][2]float64
}

func main() {
	splitS := flag.String("split", "2026-12-06T00:00:00Z", "fit on outcomes known before this time")
	testEndS := flag.String("test-end", "2026-12-14T00:00:00Z", "test windows start before this time")
	c := flag.Float64("c", 0.30, "coverage share for the loss ratio")
	amount := flag.Float64("amount", 1000, "position size in USD")
	out := flag.String("out", "data/calibration_v3.json", "JSON output for the Calibration page")
	samplePath := flag.String("sample-file", "data/sample_v3.json", "sample cache")
	flag.Parse()
	split, _ := time.Parse(time.RFC3339, *splitS)
	testEnd, _ := time.Parse(time.RFC3339, *testEndS)

	ctx := context.Background()
	cg, err := coingecko.New(coingecko.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer cg.Close()
	p := pricing.Defaults()
	d := &market.Deps{CG: cg, Chain: chain.New(os.Getenv("MAINNET_RPC_URL")), Params: p}
	so := market.DefaultSampleOptions()
	so.Mode = "onchain"
	so.ExtraFrom = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	so.ExtraTo = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	// Core sample over the same dates as the 30-90-day cohort's history.
	so.CoreFrom = time.Now().UTC().Add(-90 * 24 * time.Hour).Truncate(24 * time.Hour)
	so.CorePerToken = 2
	so.CoreMinReserveUSD = 250_000
	so.Log = func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	t0 := time.Now()
	s, err := d.LoadOrBuildSample(ctx, *samplePath, 24, 48*time.Hour, so)
	if err != nil {
		log.Fatalf("sample: %v", err)
	}
	calls, hits := cg.Stats()
	fmt.Printf("sample ready in %s (CoinGecko calls %d, cache hits %d, RPC calls %d)\n\n", time.Since(t0).Round(time.Second), calls, hits, chain.Calls.Load())

	// Sample report.
	fmt.Printf("sample: %s\n  plus %s: %d pools\n  plus %s: %d pools\n", s.RangeNote, s.ExtraRange, s.ExtraPools, s.CoreRange, s.CorePools)
	fmt.Printf("  address list %d, known to CoinGecko %d, sampled %d, kept %d, left out for market hours %d, fetch errors %d\n",
		s.ListedLbPairs, s.KnownToCG, s.Sampled, len(s.Pools), len(s.Excluded), s.Errors)
	everElig, core := 0, 0
	for _, sp := range s.Pools {
		if sp.EverElig {
			everElig++
		}
		if sp.Core && sp.EverElig {
			core++
		}
	}
	coreSamp := 0
	for _, sp := range s.Pools {
		if sp.CoreSamp && sp.EverElig {
			coreSamp++
		}
	}
	fmt.Printf("  ever eligible %d (Core token %d, from the Core sample %d), state windows %d\n", everElig, core, coreSamp, len(s.StateWindows))
	{
		var src = map[int8]int{}
		for _, w := range s.StateWindows {
			if o := w.Out[1]; o.OK && !o.Dead {
				src[o.Src]++
			}
		}
		fmt.Printf("  6h settlement source: reference pool 1 %d, reference pool 2 %d, the pool itself %d\n", src[0], src[1], src[-1])
	}
	ws := s.StateWindows
	{
		var n, dead [4]int
		pools := [4]map[string]bool{{}, {}, {}, {}}
		for _, w := range ws {
			b := pricing.AgeBucket(w.AgeHours)
			if o := w.Out[1]; o.OK { // 6h outcome for the dead-rate line
				n[b]++
				if o.Dead {
					dead[b]++
				}
			}
			pools[b][w.Pool] = true
		}
		for b := range n {
			fmt.Printf("  age %-6s pools %4d  windows(6h) %6d  dead %5.1f%%\n", bucketNames[b], len(pools[b]), n[b], 100*frac(dead[b], n[b]))
		}
	}

	// Reference position and its curve (scale-invariant: one curve for all).
	pos, _, err := pricing.SpotPosition(1, *amount, p.BinStepBps, p.BinsBelow, p.BinsAbove)
	if err != nil {
		log.Fatal(err)
	}
	curve := pricing.CurveFromPosition(pos)
	v0 := pos.V0()

	// Training: outcomes known before the split. Volatility terciles from
	// the training windows (1h outcome known, the largest set).
	var trainAny []pricing.StateWindow
	for _, w := range ws {
		if w.Out[0].OK && w.KnownAt(0, 0) < split.Unix() {
			trainAny = append(trainAny, w)
		}
	}
	cuts := pricing.VolCuts(trainAny)
	fmt.Printf("\nsplit: fit on outcomes known before %s (%d windows); test on windows starting %s to %s\n",
		split.Format(time.RFC3339), len(trainAny), split.Format(time.DateOnly), testEnd.Add(-time.Second).Format(time.DateOnly))
	fmt.Printf("volatility terciles (std of 1-minute log returns, 24h): %.5f / %.5f\n", cuts[0], cuts[1])

	models := make([]*pricing.CellModel, pricing.NTenors)
	exps := make([]*pricing.Experience, pricing.NTenors)
	for ti := range pricing.Tenors {
		var train []pricing.StateWindow
		for _, w := range ws {
			if w.Out[ti].OK && w.KnownAt(ti, 0) < split.Unix() {
				train = append(train, w)
			}
		}
		m := pricing.FitCells(train, ti, cuts, p.CellMinWindows)
		models[ti] = m
		memo := map[string]float64{}
		el := func(l pricing.CellLookup) float64 {
			if v, ok := memo[l.Level]; ok {
				return v
			}
			v := l.MeanLoss(curve)
			memo[l.Level] = v
			return v
		}
		// Experience events: every window with a known outcome, predicted
		// by the training cells. Only events known before a quote count.
		var ev []pricing.ExpEvent
		for _, w := range ws {
			o := w.Out[ti]
			if !o.OK {
				continue
			}
			l := m.Lookup(pricing.StateOf(w.Features, cuts))
			if !l.OK {
				continue
			}
			ev = append(ev, pricing.ExpEvent{Known: w.KnownAt(ti, 0), Realized: curve.LossShare(o.Ratio), Predicted: el(l)})
		}
		exps[ti] = pricing.NewExperience(ev)
		_ = el
	}

	// Test.
	res := map[[2]int]*result{}
	get := func(tier, ti int) *result {
		k := [2]int{tier, ti}
		if res[k] == nil {
			res[k] = &result{Tier: pricing.TierNames[tier], Tenor: fmt.Sprintf("%dh", pricing.Tenors[ti]/3600), TenorSec: pricing.Tenors[ti],
				ByBucket: map[string]*agg{}, CellsUsed: map[string]int{}, pools: map[string]bool{}}
		}
		return res[k]
	}
	var kSum = map[[2]int]float64{}
	var floors = map[[2]int]int{}
	for _, w := range ws {
		if w.Start < split.Unix() || w.Start >= testEnd.Unix() {
			continue
		}
		tier := pricing.Tier(pricing.TierInput{AgeHours: w.AgeHours, Core: w.Core})
		for ti := 0; ti <= pricing.TierMaxTenor[tier]; ti++ {
			o := w.Out[ti]
			if !o.OK {
				continue
			}
			r := get(tier, ti)
			l := models[ti].Lookup(pricing.StateOf(w.Features, cuts))
			if !l.OK {
				r.NotPriced++
				continue
			}
			k, _ := exps[ti].K(w.Start, p.KLookbackSec, p.KLo, p.KHi)
			q, err := pricing.QuoteCover(p, pricing.CoverInput{C: *c, V0: v0, Curve: curve, Cell: l, K: k})
			if err != nil {
				log.Fatalf("quote: %v", err)
			}
			pay := q.Coverage * curve.LossShare(o.Ratio)
			r.All.add(q.Premium, pay)
			if paused, _ := pricing.Paused(p, w.Drop1h, nil, nil); paused {
				r.Paused++
				continue
			}
			r.Sold.add(q.Premium, pay)
			b := bucketNames[pricing.AgeBucket(w.AgeHours)]
			if r.ByBucket[b] == nil {
				r.ByBucket[b] = &agg{}
			}
			r.ByBucket[b].add(q.Premium, pay)
			r.CellsUsed[l.Level]++
			r.pools[w.Pool] = true
			r.preds = append(r.preds, [2]float64{q.EL, curve.LossShare(o.Ratio)})
			kSum[[2]int{tier, ti}] += k
			if q.FloorApplied {
				floors[[2]int{tier, ti}]++
			}
		}
	}

	// Finish, decide, print.
	var keys [][2]int
	for k := range res {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] > keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	tw := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Println("\nLoss ratio of the proportional cover at c = 30%, before subsidy (payouts / premiums), test Dec 6-13:")
	fmt.Fprintln(tw, "tier\ttenor\tsold windows\tpools\tLR sold\tLR all\tpaid\tpaused\tnot priced\tmean k\tfloor\tby age bucket (sold)\tverdict\t")
	for _, k := range keys {
		r := res[k]
		r.Sold.done()
		r.All.done()
		var bs []string
		worst := 0.0
		for _, b := range bucketNames {
			if a := r.ByBucket[b]; a != nil {
				a.done()
				bs = append(bs, fmt.Sprintf("%s %.2f (%d)", b, a.LR, a.N))
				worst = math.Max(worst, a.LR)
			}
		}
		r.PausedShare = frac(r.Paused, r.All.N)
		r.Pools = len(r.pools)
		if r.Sold.N > 0 {
			r.MeanK = kSum[k] / float64(r.Sold.N)
			r.FloorShare = float64(floors[k]) / float64(r.Sold.N)
		}
		r.Deciles = deciles(r.preds)
		switch {
		case r.Sold.N == 0:
			r.Why = "no priced test windows"
		case r.Sold.LR > 0.9:
			r.Why = fmt.Sprintf("loss ratio %.2f > 0.9", r.Sold.LR)
		case worst > 1.0:
			r.Why = fmt.Sprintf("an age bucket at %.2f > 1.0", worst)
		default:
			r.Pass = true
		}
		v := "PASS"
		if !r.Pass {
			v = "FAIL: " + r.Why
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%.3f\t%.3f\t%d\t%.1f%%\t%d\t%.2f\t%.0f%%\t%s\t%s\t\n", r.Tier, r.Tenor, r.Sold.N, r.Pools, r.Sold.LR, r.All.LR,
			r.Sold.Paid, 100*r.PausedShare, r.NotPriced, r.MeanK, 100*r.FloorShare, strings.Join(bs, ", "), v)
	}
	tw.Flush()

	fmt.Println("\nReliability by decile of predicted mean loss (predicted -> realized, mean loss share of V0):")
	for _, k := range keys {
		r := res[k]
		var parts []string
		for _, dd := range r.Deciles {
			parts = append(parts, fmt.Sprintf("%.4f->%.4f", dd.Predicted, dd.Realized))
		}
		fmt.Printf("  %-11s %-3s %s\n", r.Tier, r.Tenor, strings.Join(parts, "  "))
	}

	// Tenor per tier: the longest passing tenor at or below the cap, walking
	// down (a failing tenor falls to the next shorter one).
	fmt.Println("\nCover tenor per tier (longest passing tenor, falling to the next shorter one on failure):")
	decided := map[string]any{}
	anyPass := false
	for tier := pricing.TierCore; tier >= pricing.TierNew; tier-- {
		got := map[string]any{"tenor": "no cover"}
		line := "no cover (LP stays open)"
		for ti := pricing.TierMaxTenor[tier]; ti >= 0; ti-- {
			if r := res[[2]int{tier, ti}]; r != nil && r.Pass {
				anyPass = true
				got = map[string]any{"tenor": r.Tenor, "tenor_sec": r.TenorSec, "test_pools": r.Pools, "loss_ratio": r.Sold.LR}
				line = fmt.Sprintf("%s (LR %.2f, %d test pools)", r.Tenor, r.Sold.LR, r.Pools)
				if r.Pools < 10 {
					got["coverage_cap_usd"] = 100
					line += ", coverage capped at $100 per market (fewer than 10 test pools)"
				}
				break
			}
		}
		decided[pricing.TierNames[tier]] = got
		fmt.Printf("  %-11s %s\n", pricing.TierNames[tier], line)
	}
	if !anyPass {
		fmt.Println("  no tier passed: cover ships as Experimental, coverage capped at $100 per market, measured loss ratio shown")
	}

	// Cells.
	fmt.Println("\nState cells (training windows per cell, by tenor; merge below 300):")
	for ti, m := range models {
		var parts []string
		for _, cs := range m.Summary {
			parts = append(parts, fmt.Sprintf("%s:%d", cs.Key, cs.N))
		}
		fmt.Printf("  %dh  %s\n", pricing.Tenors[ti]/3600, strings.Join(parts, " "))
	}

	var list []*result
	for _, k := range keys {
		list = append(list, res[k])
	}
	doc := map[string]any{
		"version": "v2-token", "experimental": !anyPass, "settlement": "token-level: reference pools (market.RefPools) plus the pool itself; dead = no trade in any for 60 minutes before the end", "generated_at": time.Now().UTC(), "split": split, "test_end": testEnd,
		"c": *c, "amount_usd": *amount, "vol_cuts": cuts, "cell_min_windows": p.CellMinWindows,
		"k":       map[string]any{"lo": p.KLo, "hi": p.KHi, "lookback_days": p.KLookbackSec / 86400},
		"sample":  map[string]any{"range": s.RangeNote, "extra": s.ExtraRange, "extra_pools": s.ExtraPools, "core": s.CoreRange, "core_pools": s.CorePools, "pools": len(s.Pools), "ever_eligible": everElig, "state_windows": len(ws), "sources": s.Sources},
		"results": list, "tenor_by_tier": decided,
		"v1": map[string]any{"result": "failed", "loss_ratio_x20_30_40": []float64{1.664, 1.873, 1.948}, "predicted_vs_realized": []float64{0.033, 0.182},
			"young_loss_ratio_range": []float64{0.36, 0.46}, "source": "docs/m2/backtest-onchain-2026-12-13.txt"},
		"v2_pool_level": map[string]any{"result": "superseded (pool-level dead rule)", "source": "docs/m2/validate-v2-2026-12-13.txt",
			"tenor_by_tier": map[string]string{"Core": "no test windows", "Established": "12h (LR 0.36, 4 pools)", "Emerging": "fail (LR 10.42 at 1h, 5.91 at 6h)", "New": "fail (LR 1.03 at 1h)"}},
	}
	b, _ := json.MarshalIndent(doc, "", " ")
	_ = os.MkdirAll(filepath.Dir(*out), 0o755)
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\nwrote %s\n", *out)
}

func frac(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// deciles sorts (predicted, realized) pairs by predicted and averages each tenth.
func deciles(ps [][2]float64) []decile {
	if len(ps) == 0 {
		return nil
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i][0] < ps[j][0] })
	var out []decile
	for d := 0; d < 10; d++ {
		lo, hi := d*len(ps)/10, (d+1)*len(ps)/10
		if hi <= lo {
			continue
		}
		var dd decile
		for _, x := range ps[lo:hi] {
			dd.Predicted += x[0]
			dd.Realized += x[1]
		}
		dd.N = hi - lo
		dd.Predicted /= float64(dd.N)
		dd.Realized /= float64(dd.N)
		out = append(out, dd)
	}
	return out
}
