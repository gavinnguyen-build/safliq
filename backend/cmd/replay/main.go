// Command replay inspects a crashed mainnet pool's minute candles to choose
// the demo replay window (SPEC 12), and writes data/replay.json.
//
//	go run ./cmd/replay -pool <addr> -at <unix> [-write]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

func main() {
	pool := flag.String("pool", "", "mainnet DLMM pool")
	at := flag.Int64("at", 0, "unix time of the window start found by the scan")
	before := flag.Int64("before", 3*3600, "seconds of history before -at")
	after := flag.Int64("after", 3*3600, "seconds after -at")
	write := flag.Bool("write", false, "write data/replay.json")
	start := flag.Int64("start", 0, "replay window start (with -write)")
	end := flag.Int64("end", 0, "replay window end (with -write)")
	note := flag.String("note", "", "note for the README")
	flag.Parse()
	ctx := context.Background()
	cg, err := coingecko.New(coingecko.Options{})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer cg.Close()
	d := &market.Deps{CG: cg, Chain: chain.New(os.Getenv("MAINNET_RPC_URL")), Params: pricing.Defaults()}
	p, err := cg.Pool(ctx, *pool)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	v := &market.View{Pool: p}
	_ = v
	side, mint := market.TokenSideOf(p)
	from, to := *at-*before, *at+*after
	cs, prov, err := cg.MinuteCandles(ctx, *pool, side, from, to)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println(p.Name, side, mint, prov.Source, len(cs), "candles")
	s := pricing.NewSeries(market.ToPricing(cs), from, to)
	for t := from + 900; t <= to; t += 300 {
		tw, ok := s.TWAP(t, 15)
		fmt.Printf("%s  twap15 %-12.6g ok=%v traded5m=%v\n", time.Unix(t, 0).UTC().Format("01-02 15:04"), tw, ok, s.TradedIn(t-300, t))
	}
	if *write {
		w := market.ReplayWindow{Pool: *pool, Name: p.Name, Mint: mint, Side: side, Start: *start, End: *end,
			Source: prov.Source, Note: *note}
		b, _ := json.MarshalIndent(w, "", "  ")
		if err := os.WriteFile("data/replay.json", append(b, '\n'), 0o644); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println("wrote data/replay.json")
	}
	_ = d
}
