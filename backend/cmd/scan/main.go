// Command scan runs the Explore universe scan (SPEC 7) and logs what it
// costs: CoinGecko calls, cache hits, RPC calls and wall time, for a cold
// scan (an empty cache file) and a warm refresh right after it. It prints
// the protectable list.
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/scan -cold
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

func main() {
	cold := flag.Bool("cold", false, "measure a cold scan on a fresh cache file, then a warm refresh")
	mode := flag.String("sample", "onchain", "cohort sample: onchain or young")
	n := flag.Int("n", 300, "pools in the universe")
	out := flag.String("out", "data/scan.json", "JSON output")
	flag.Parse()
	ctx := context.Background()

	// The sample is built (or loaded) on the main cache; it is not part of
	// a scan's cost.
	mainCG, err := coingecko.New(coingecko.Options{})
	if err != nil {
		log.Fatal(err)
	}
	params := pricing.Defaults()
	rpc := chain.New(os.Getenv("MAINNET_RPC_URL"))
	so := market.DefaultSampleOptions()
	so.Mode = *mode
	so.Log = func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	sd := &market.Deps{CG: mainCG, Chain: rpc, Params: params}
	sample, err := sd.LoadOrBuildSample(ctx, filepath.Join("data", fmt.Sprintf("sample_%s_24h.json", *mode)), 24, 12*time.Hour, so)
	if err != nil {
		log.Fatalf("sample: %v", err)
	}
	fmt.Printf("sample: %s, %d pools, %d windows, priced buckets %v\n", sample.Mode, len(sample.Pools), len(sample.Windows), sample.PricedBuckets)

	cg := mainCG
	if *cold {
		mainCG.Close()
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("safliq-cold-%d.db", time.Now().UnixNano()))
		defer os.Remove(tmp)
		cg, err = coingecko.New(coingecko.Options{CachePath: tmp})
		if err != nil {
			log.Fatal(err)
		}
		rpc = chain.New(os.Getenv("MAINNET_RPC_URL")) // empty RPC cache too
	}
	defer cg.Close()
	d := &market.Deps{CG: cg, Chain: rpc, Params: params}
	o := market.DefaultScanOptions()
	o.MaxPools = *n
	rpcCalls := func() int64 { return chain.Calls.Load() }

	label := "scan"
	if *cold {
		label = "cold scan"
	}
	sc, err := d.RunScan(ctx, sample, o, rpcCalls)
	if err != nil {
		log.Fatalf("%s: %v", label, err)
	}
	report(label, sc)
	if *cold {
		warm, err := d.RunScan(ctx, sample, o, rpcCalls)
		if err != nil {
			log.Fatalf("warm refresh: %v", err)
		}
		report("warm refresh", warm)
	}
	printList(sc)

	b, _ := json.MarshalIndent(sc, "", " ")
	_ = os.MkdirAll(filepath.Dir(*out), 0o755)
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", *out)
}

func report(label string, sc *market.Scan) {
	counts := map[string]int{}
	for _, e := range sc.Entries {
		counts[e.Status]++
	}
	fmt.Printf("%s: %d pools (%d dropped: not DLMM), CoinGecko calls %d, cache hits %d, RPC calls %d, wall %s; %v\n",
		label, len(sc.Entries), len(sc.DroppedDLMM), sc.Calls, sc.CacheHits, sc.RPCCalls, sc.Wall.Round(time.Second), counts)
}

func printList(sc *market.Scan) {
	pct := func(f float64) string { return fmt.Sprintf("%.1f%%", f*100) }
	fmt.Println("\nPriced pools (Explore order: net APR after cover at X = 30%, H = 7 days):")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "pool\tage h\tTVL $k\tvol24 $k\tfee %\tfee APR\tfair\tsurcharge\tmargin\tentry\tnet X20\tX30\tX40\theat\tstatus\twarnings\t")
	for _, e := range sc.Entries {
		if len(e.Quotes) == 0 {
			continue
		}
		v := e.View
		name := v.Pool.Name
		if len(name) > 22 {
			name = name[:22]
		}
		q := e.Quotes["30"]
		if q == nil {
			q = e.Best
		}
		row := fmt.Sprintf("%s\t%.0f\t%.0f\t%.0f\t%.2f\t%s\t%s\t%s\t%s\t%s", name, v.AgeHours, v.Market.TVLUSD/1000, v.Market.Volume24hUSD/1000,
			v.Market.FeeRate*100, pct(q.FeeAPR), pct(q.FairAPR), pct(q.RugAPR), pct(q.MarginAPR), pct(q.EntryAPR))
		for _, x := range []string{"20", "30", "40"} {
			if qq := e.Quotes[x]; qq != nil {
				row += "\t" + pct(qq.NetAPR)
			} else {
				row += "\t-"
			}
		}
		fmt.Fprintf(tw, "%s\t%.0f\t%s\t%s\t\n", row, e.Heat.Score, e.Status, strings.Join(q.RugFlags, ","))
	}
	tw.Flush()
	fmt.Println("\nOther pools by status:")
	for _, st := range []string{market.StatusBlocked, market.StatusUnavailable, market.StatusError} {
		var names []string
		for _, e := range sc.Entries {
			if e.Status == st {
				names = append(names, e.View.Pool.Name+" ("+strings.Join(e.Reasons, "; ")+")")
			}
		}
		if len(names) > 0 {
			fmt.Printf("  %s (%d): %s\n", st, len(names), trim(strings.Join(names, " | "), 1500))
		}
	}
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
