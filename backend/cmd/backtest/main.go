// Command backtest is SPEC 6.8: it prices historical windows of the
// survivorship-free sample (SPEC 6.2) with the same pricing.Price call as a
// live quote and compares premiums with the payouts that happened.
//
// Split by time: windows whose label was known before the split time (the
// first 70% of the sample's span) are the training set; windows starting
// after it are the test set. A test window is priced with its pool's own
// windows that were fully labeled before its start, and the training cohort
// of its age bucket.
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/backtest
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
	LossRat  float64 `json:"loss_ratio"`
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
		a.LossRat = a.Payouts / a.Premiums
	}
}

type relBin struct {
	Lo, Hi     float64
	N          int
	PredSum    float64
	Realized   int
	Predicted  float64 `json:"predicted"`
	RealizedFr float64 `json:"realized"`
}

func main() {
	term := flag.Float64("term", 24, "cover term T in hours")
	mode := flag.String("sample", "onchain", "sample: onchain or young")
	trainFrac := flag.Float64("train", 0.7, "training share of the sample's time span")
	amount := flag.Float64("amount", 1000, "position size in USD")
	out := flag.String("out", "data/calibration.json", "JSON output for the web app")
	flag.Parse()

	ctx := context.Background()
	cg, err := coingecko.New(coingecko.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer cg.Close()
	params := pricing.Defaults()
	d := &market.Deps{CG: cg, Chain: chain.New(os.Getenv("MAINNET_RPC_URL")), Params: params}
	so := market.DefaultSampleOptions()
	so.Mode = *mode
	so.Log = func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	t0 := time.Now()
	s, err := d.LoadOrBuildSample(ctx, filepath.Join("data", fmt.Sprintf("sample_%s_%gh.json", *mode, *term)), *term, 12*time.Hour, so)
	if err != nil {
		log.Fatalf("sample: %v", err)
	}
	calls, hits := cg.Stats()
	fmt.Printf("sample ready in %s (CoinGecko calls %d, cache hits %d, RPC calls %d)\n", time.Since(t0).Round(time.Second), calls, hits, chain.Calls.Load())

	// Sample report: size and dead rate per age bucket.
	everElig, errs := 0, 0
	for _, p := range s.Pools {
		if p.EverElig {
			everElig++
		}
		if p.Error != "" {
			errs++
		}
	}
	fmt.Printf("\nsample (%s): %s\n", s.Mode, s.RangeNote)
	if s.Mode == "onchain" {
		fmt.Printf("  lb_pair accounts on-chain %d, known to CoinGecko %d, created in range %d, sampled %d\n", s.ListedLbPairs, s.KnownToCG, s.CreatedInRange, s.Sampled)
	}
	fmt.Printf("  pools kept %d (ever eligible %d, with fetch errors %d), left out for market hours %d, tokens without CoinGecko data %d\n",
		len(s.Pools), everElig, errs, len(s.Excluded), s.NoTokenData)
	type bstat struct {
		n, dead int
		pools   map[string]bool
	}
	bs := make([]bstat, 4)
	for i := range bs {
		bs[i].pools = map[string]bool{}
	}
	for _, w := range s.Windows {
		b := pricing.AgeBucket(w.AgeHours)
		bs[b].n++
		bs[b].pools[w.Pool] = true
		if w.Dead {
			bs[b].dead++
		}
	}
	for b, st := range bs {
		rate := 0.0
		if st.n > 0 {
			rate = float64(st.dead) / float64(st.n)
		}
		priced := "priced"
		if !s.Priced(b) {
			priced = "NOT PRICED"
		}
		fmt.Printf("  age %-5s pools %4d  windows %6d  dead %5.1f%%  %s\n", bucketNames[b], len(st.pools), st.n, rate*100, priced)
	}

	// Time split.
	if len(s.Windows) == 0 {
		log.Fatal("no windows in the sample")
	}
	ws := append([]pricing.CohortWindow(nil), s.Windows...)
	sort.Slice(ws, func(i, j int) bool { return ws[i].Start < ws[j].Start })
	lo, hi := ws[0].Start, ws[len(ws)-1].Start
	split := lo + int64(float64(hi-lo)**trainFrac)
	termSec := int64(*term * 3600)
	known := func(w pricing.Window) int64 { return w.Start + termSec + params.DeadLookaheadSec } // label known by then
	var train, test []pricing.CohortWindow
	for _, w := range ws {
		switch {
		case known(w.Window) <= split:
			train = append(train, w)
		case w.Start >= split:
			test = append(test, w)
		}
	}
	fmt.Printf("\nsplit at %s: training %d windows (labels known before the split), test %d windows\n",
		time.Unix(split, 0).UTC().Format(time.RFC3339), len(train), len(test))

	// Rug surcharge uplift (SPEC 6.3): no flag is observable historically.
	fmt.Println("rug surcharge: mint authority, top-10 holders and 1h net selling (vs TVL) cannot be observed historically; R = 0 for each, shown as warnings (params.go)")

	cohort := make([][]pricing.Window, 4)
	for _, w := range train {
		b := pricing.AgeBucket(w.AgeHours)
		cohort[b] = append(cohort[b], w.Window)
	}
	byPool := map[string][]pricing.Window{}
	for _, w := range ws {
		byPool[w.Pool] = append(byPool[w.Pool], w.Window)
	}

	xs := []float64{0.2, 0.3, 0.4}
	overall := make([]agg, len(xs))
	perBucket := make([][]agg, len(xs))
	for i := range perBucket {
		perBucket[i] = make([]agg, 4)
	}
	bins := []relBin{{Lo: 0, Hi: 0.02}, {Lo: 0.02, Hi: 0.05}, {Lo: 0.05, Hi: 0.1}, {Lo: 0.1, Hi: 0.2}, {Lo: 0.2, Hi: 0.4}, {Lo: 0.4, Hi: 1.01}}
	type navPt struct {
		T   int64   `json:"t"`
		NAV float64 `json:"pnl"`
	}
	var nav []navPt
	var pnl float64
	skipped := map[string]int{}
	m := pricing.Market{P0: 1, TVLUSD: 1e6, Volume24hUSD: 0, Volume6hUSD: 0, QuoteReserveUSD: 1e6}
	for _, w := range test {
		b := pricing.AgeBucket(w.AgeHours)
		if !s.Priced(b) || len(cohort[b]) == 0 {
			skipped["bucket not priced or no training cohort"]++
			continue
		}
		var own []pricing.Window
		for _, o := range byPool[w.Pool] {
			if known(o) <= w.Start {
				own = append(own, o)
			}
		}
		for i, x := range xs {
			q, err := pricing.Price(params, m, pricing.Request{AmountUSD: *amount, X: x, TermHours: *term, HoldDays: params.DefaultHoldDays}, own, cohort[b])
			if err != nil {
				skipped[err.Error()]++
				continue
			}
			pay := q.Cover.Payout(m.P0 * w.Ratio)
			overall[i].add(q.Premium, pay)
			perBucket[i][b].add(q.Premium, pay)
			if x == 0.3 {
				for k := range bins {
					if q.PayoutProb >= bins[k].Lo && q.PayoutProb < bins[k].Hi {
						bins[k].N++
						bins[k].PredSum += q.PayoutProb
						if pay > 0 {
							bins[k].Realized++
						}
					}
				}
				// Underwriter P&L: premium net of the top app-fee tier (10%), minus payouts.
				pnl += q.Premium*0.9 - pay
				nav = append(nav, navPt{T: w.Start, NAV: pnl})
			}
		}
	}
	for i := range xs {
		overall[i].done()
		for b := range perBucket[i] {
			perBucket[i][b].done()
		}
	}
	for k := range bins {
		if bins[k].N > 0 {
			bins[k].Predicted = bins[k].PredSum / float64(bins[k].N)
			bins[k].RealizedFr = float64(bins[k].Realized) / float64(bins[k].N)
		}
	}

	fmt.Println("\nLoss ratio on the test split (payouts / premiums):")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "X\toverall\t<1d\t1-3d\t3-14d\t>14d\twindows\tpaid\t")
	for i, x := range xs {
		row := fmt.Sprintf("%.0f%%\t%.3f", x*100, overall[i].LossRat)
		for b := 0; b < 4; b++ {
			a := perBucket[i][b]
			if a.N == 0 {
				row += "\t-"
			} else {
				row += fmt.Sprintf("\t%.3f (%d)", a.LossRat, a.N)
			}
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t\n", row, overall[i].N, overall[i].Paid)
	}
	tw.Flush()
	fmt.Println("\nReliability at X = 30% (predicted payout probability vs realized frequency):")
	for _, b := range bins {
		if b.N > 0 {
			fmt.Printf("  [%.2f, %.2f)  n=%6d  predicted %.3f  realized %.3f\n", b.Lo, math.Min(b.Hi, 1), b.N, b.Predicted, b.RealizedFr)
		}
	}
	if len(skipped) > 0 {
		fmt.Println("skipped test windows:", skipped)
	}

	// Pass condition (SPEC 6.8): overall within 0.6-0.9 and no bucket above 1.0, at each X.
	pass := true
	for i := range xs {
		lr := overall[i].LossRat
		if overall[i].N == 0 || lr < 0.6 || lr > 0.9 {
			pass = false
		}
		for b := 0; b < 4; b++ {
			if perBucket[i][b].N > 0 && perBucket[i][b].LossRat > 1.0 {
				pass = false
			}
		}
	}
	verdict := "FAIL"
	if pass {
		verdict = "PASS"
	}
	fmt.Printf("\nM2 condition (loss ratio 0.6-0.9 overall and no age bucket > 1.0, at X = 20/30/40%%): %s\n", verdict)

	// Thin the NAV curve to at most ~500 points.
	if step := len(nav) / 500; step > 1 {
		var thin []navPt
		for i := 0; i < len(nav); i += step {
			thin = append(thin, nav[i])
		}
		nav = append(thin, nav[len(nav)-1])
	}
	calls, hits = cg.Stats()
	res := map[string]any{
		"generated_at": time.Now().UTC(), "term_hours": *term, "train_fraction": *trainFrac, "split_at": time.Unix(split, 0).UTC(),
		"sample": map[string]any{"mode": s.Mode, "range": s.RangeNote, "listed_lb_pairs": s.ListedLbPairs, "known_to_coingecko": s.KnownToCG,
			"created_in_range": s.CreatedInRange, "sampled": s.Sampled, "pools": len(s.Pools), "ever_eligible": everElig,
			"excluded_market_hours": len(s.Excluded), "priced_buckets": s.PricedBuckets, "built_at": s.BuiltAt, "sources": s.Sources},
		"buckets": func() []map[string]any {
			var o []map[string]any
			for b, st := range bs {
				o = append(o, map[string]any{"bucket": bucketNames[b], "pools": len(st.pools), "windows": st.n, "dead_windows": st.dead, "priced": s.Priced(b)})
			}
			return o
		}(),
		"train_windows": len(train), "test_windows": len(test),
		"loss_ratio": func() []map[string]any {
			var o []map[string]any
			for i, x := range xs {
				o = append(o, map[string]any{"x": x, "overall": overall[i], "by_bucket": perBucket[i]})
			}
			return o
		}(),
		"reliability_x30": bins, "underwriter_pnl_x30": nav, "rug_surcharge": "no flag observable historically; R = 0 (SPEC 6.3)",
		"verdict": verdict, "coingecko_calls": calls, "cache_hits": hits,
	}
	_ = os.MkdirAll(filepath.Dir(*out), 0o755)
	b, _ := json.MarshalIndent(res, "", " ")
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", *out)
}
