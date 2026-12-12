// Command gate is gate G0 (SPEC 6.9): about 30 real trending and new
// Meteora DLMM pools, with fee APR, premium and net APR after cover at
// X = 20/30/40%. Every number is from mainnet CoinGecko data.
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/gate
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/market"
	"safliq/backend/meteora"
	"safliq/backend/mintcheck"
	"safliq/backend/pricing"
)

func main() {
	n := flag.Int("n", 30, "number of pools")
	term := flag.Float64("term", 24, "term in hours")
	k2 := flag.Float64("k2", 0.2, "K2 as a fraction of P0")
	amount := flag.Float64("amount", 1000, "LP amount in USD")
	out := flag.String("out", "data/gate.json", "JSON output")
	diagHP := flag.Bool("diag-honeypot-unknown", false, "DIAGNOSTIC ONLY: do not block is_honeypot == \"unknown\" (SPEC 6.1 blocks it)")
	deadMin := flag.Int("dead-min", 3, "dead-pool rule: minimum active bars of the last 15 (SPEC 5.4: 3; 0 = rule off, DIAGNOSTIC)")
	cohortFile := flag.String("cohort", "", "cohort cache file (default data/cohort_<term>h.json)")
	flag.Parse()

	ctx := context.Background()
	cg, err := coingecko.New(coingecko.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer cg.Close()
	params := pricing.Defaults()
	params.K2Frac = *k2
	params.DeadMinActive = *deadMin
	if *deadMin != 3 {
		fmt.Printf("DIAGNOSTIC RUN: dead-pool rule uses %d active bars of 15 (SPEC 5.4: 3).\n", *deadMin)
	}
	d := &market.Deps{CG: cg, Mints: mintcheck.New(os.Getenv("MAINNET_RPC_URL")), Fees: meteora.New(), Params: params, DiagAllowHoneypotUnknown: *diagHP}
	if *diagHP {
		fmt.Println("DIAGNOSTIC RUN: is_honeypot == \"unknown\" is NOT treated as a block. This departs from SPEC 6.1.")
	}

	// Pool list: Meteora DLMM pools from trending, then new ones.
	var list []coingecko.Pool
	seen := map[string]bool{}
	add := func(p coingecko.Pool, why string) {
		if p.DexID == coingecko.DexMeteoraDLMM && !seen[p.Address] && len(list) < *n {
			seen[p.Address] = true
			list = append(list, p)
		}
	}
	trending := 0
	for page := 1; page <= 10 && len(list) < *n; page++ {
		ps, err := cg.TrendingPools(ctx, page, "24h")
		if err != nil {
			log.Fatalf("trending page %d: %v", page, err)
		}
		for _, p := range ps {
			add(p, "trending")
		}
	}
	trending = len(list)
	newCount := 0
	for page := 1; page <= 10 && len(list) < *n; page++ {
		ps, err := cg.NewPools(ctx, page)
		if err != nil {
			log.Fatalf("new_pools page %d: %v", page, err)
		}
		for _, p := range ps {
			add(p, "new")
		}
	}
	newCount = len(list) - trending
	// new_pools holds no Meteora DLMM pool in practice (checked live), so
	// the newest active Meteora DLMM pools come from megafilter.
	mf := 0
	for page := 1; page <= 10 && len(list) < *n; page++ {
		ps, err := cg.Megafilter(ctx, url.Values{"dexes": {coingecko.DexMeteoraDLMM}, "sort": {"pool_created_at_desc"},
			"h24_volume_usd_min": {"100000"}, "pool_created_hour_max": {"336"}, "page": {fmt.Sprint(page)}})
		if err != nil {
			log.Fatalf("megafilter page %d: %v", page, err)
		}
		for _, p := range ps {
			add(p, "megafilter")
		}
		if len(ps) == 0 {
			break
		}
	}
	mf = len(list) - trending - newCount
	fmt.Printf("pools: %d (trending %d, new_pools %d, megafilter newest %d)\n", len(list), trending, newCount, mf)

	cf := *cohortFile
	if cf == "" {
		cf = filepath.Join("data", fmt.Sprintf("cohort_%gh_dead%d.json", *term, *deadMin))
	}
	co := market.DefaultCohortOptions()
	co.Log = func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	cohort, err := d.LoadOrBuildCohort(ctx, cf, *term, 6*time.Hour, co)
	if err != nil {
		log.Fatalf("cohort: %v", err)
	}
	deadPools := 0
	for _, p := range cohort.Pools {
		if p.Dead > 0 {
			deadPools++
		}
	}
	fmt.Printf("cohort: %d pools scanned, %d kept, %d with dead windows, %d windows\n\n", cohort.Scanned, len(cohort.Pools), deadPools, len(cohort.Windows))

	xs := []float64{0.20, 0.30, 0.40}
	type row struct {
		Pool, Name, Token, Status, Reason string
		AgeH, TVL, Vol24, FeeRate         float64
		Headline, FeeAPR                  float64
		InRange                           float64
		NOwn, NCohort                     int
		CohortRule                        string
		Quotes                            map[string]*pricing.Quote
		Errors                            map[string]string
	}
	var rows []row
	for _, p := range list {
		v := d.Build(ctx, p)
		r := row{Pool: p.Address, Name: p.Name, Token: v.Symbol, AgeH: v.AgeHours, TVL: p.ReserveUSD.V, Vol24: p.VolumeUSD.H24.V,
			Quotes: map[string]*pricing.Quote{}, Errors: map[string]string{}}
		switch {
		case v.Blocked():
			var rs []string
			for _, b := range v.Blocks {
				rs = append(rs, b.Code)
			}
			r.Status, r.Reason = "Blocked", strings.Join(rs, ",")
		case len(v.Errors) > 0:
			r.Status, r.Reason = "Error", strings.Join(v.Errors, "; ")
		case !v.Eligible():
			r.Status, r.Reason = "Cover unavailable", strings.Join(v.Ineligible, "; ")
		default:
			r.Status = "Eligible"
		}
		if v.Fee != nil {
			r.FeeRate = v.Fee.Rate()
		}
		if r.Status == "Eligible" {
			own := v.OwnWindows(params, *term)
			ageB, tvlB := pricing.AgeBucket(v.AgeHours), pricing.TVLBucket(v.Market.TVLUSD)
			coh, rule := pricing.SelectCohort(cohort.Windows, ageB, tvlB, params.CohortMinWindows)
			r.NOwn, r.NCohort, r.CohortRule = len(own), len(coh), rule
			for _, x := range xs {
				q, err := pricing.Price(params, v.Market, pricing.Request{AmountUSD: *amount, X: x, TermHours: *term}, own, coh)
				key := fmt.Sprintf("%.0f", x*100)
				if err != nil {
					r.Errors[key] = err.Error()
					continue
				}
				r.Quotes[key] = &q
				r.Headline, r.FeeAPR, r.InRange = q.HeadlineAPR, q.FeeAPR, q.InRange
			}
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Status < rows[j].Status })

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "pool\ttoken\tage h\tTVL $k\tvol24 $k\tfee %\theadline APR\tfee APR\tin range\tn own\tn cohort\tprem/day X20\tX30\tX40\tnet APR X20\tX30\tX40\tstatus\t")
	pct := func(f float64) string { return fmt.Sprintf("%.1f%%", f*100) }
	passN, eligN := 0, 0
	for _, r := range rows {
		name := r.Name
		if len(name) > 22 {
			name = name[:22]
		}
		cells := []string{name, r.Token, fmt.Sprintf("%.0f", r.AgeH), fmt.Sprintf("%.0f", r.TVL/1000), fmt.Sprintf("%.0f", r.Vol24/1000)}
		if r.Status != "Eligible" {
			cells = append(cells, fmt.Sprintf("%.2f", r.FeeRate*100), "", "", "", "", "", "", "", "", "", "", "", r.Status+": "+trim(r.Reason, 60))
			fmt.Fprintln(tw, strings.Join(cells, "\t")+"\t")
			continue
		}
		eligN++
		cells = append(cells, fmt.Sprintf("%.2f", r.FeeRate*100), pct(r.Headline), pct(r.FeeAPR), pct(r.InRange), fmt.Sprint(r.NOwn), fmt.Sprint(r.NCohort))
		pos := false
		var prem, net []string
		for _, x := range []string{"20", "30", "40"} {
			q := r.Quotes[x]
			if q == nil {
				prem, net = append(prem, "n/a"), append(net, trim(r.Errors[x], 14))
				continue
			}
			prem = append(prem, pct(q.Premium/q.V0))
			net = append(net, pct(q.NetAPR))
			if q.NetAPR > 0 {
				pos = true
			}
		}
		if pos {
			passN++
		}
		st := "Eligible, not worth LPing"
		if pos {
			st = "Eligible, protectable"
		}
		cells = append(cells, prem...)
		cells = append(cells, net...)
		cells = append(cells, st+" ["+r.CohortRule+"]")
		fmt.Fprintln(tw, strings.Join(cells, "\t")+"\t")
	}
	tw.Flush()

	share := 0.0
	if eligN > 0 {
		share = float64(passN) / float64(eligN)
	}
	verdict := "FAIL"
	if eligN > 0 && share >= 0.20 {
		verdict = "PASS"
	}
	fmt.Printf("\nG0 (term %gh, K2 = %.1f*P0, $%.0f): %d of %d eligible pools have net APR > 0 at some X = %.0f%%. Rule: >= 20%%. %s\n",
		*term, *k2, *amount, passN, eligN, share*100, verdict)

	_ = os.MkdirAll(filepath.Dir(*out), 0o755)
	b, _ := json.MarshalIndent(map[string]any{"term_hours": *term, "k2_frac": *k2, "amount_usd": *amount, "at": time.Now().UTC(),
		"rows": rows, "pass": passN, "eligible": eligN, "verdict": verdict, "cohort_pools": len(cohort.Pools), "cohort_windows": len(cohort.Windows)}, "", " ")
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", *out)
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
