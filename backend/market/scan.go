package market

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// ScanOptions controls one pass over the Explore universe (SPEC 7).
type ScanOptions struct {
	MaxPools      int     // megafilter by 24h volume, up to this many
	TrendingPages int     // trending list pages, for the trending rank only
	TermHours     float64 // T (24h)
	HoldDays      float64 // H (7 on Explore)
	AmountUSD     float64 // card shows what $1,000 earns
	Xs            []float64
	Workers       int
}

func DefaultScanOptions() ScanOptions {
	return ScanOptions{MaxPools: 300, TrendingPages: 5, TermHours: 24, HoldDays: 7, AmountUSD: 1000, Xs: []float64{0.2, 0.3, 0.4}, Workers: 8}
}

// Status labels (SPEC 4.1).
const (
	StatusProtectable = "Protectable"
	StatusNotWorth    = "Not worth LPing"
	StatusUnavailable = "Cover unavailable"
	StatusBlocked     = "Blocked"
	StatusError       = "Error"
)

// Entry is one pool in the scan: its view, quotes and heat.
type Entry struct {
	View         *View
	Status       string
	Reasons      []string
	Quotes       map[string]*pricing.Quote // by X in percent ("20", "30", "40")
	Best         *pricing.Quote            // highest net APR among Xs
	Heat         pricing.Heat
	TrendingRank int
	Eval         *Eval // v3 evaluation (tier, tenor, Cover paused, live plan at c = 30%)
}

// Scan is one full pass. Stats say what it cost.
type Scan struct {
	At          time.Time
	Entries     []*Entry
	DroppedDLMM []string // listed under "meteora" but not a DLMM lb_pair (SPEC 6.1)
	Sources     []string
	Calls       int64 // CoinGecko requests sent during this scan
	CacheHits   int64
	RPCCalls    int64
	Wall        time.Duration
}

// RunScan fetches the universe, builds every view and prices eligible pools
// against the survivorship-free sample.
func (d *Deps) RunScan(ctx context.Context, sample *Sample, o ScanOptions, rpcCalls func() int64) (*Scan, error) {
	t0 := time.Now()
	c0, h0 := d.CG.Stats()
	r0 := rpcCalls()
	sc := &Scan{At: d.now().UTC()}

	// 1. Universe: megafilter, Meteora on Solana, by 24h volume.
	var pools []coingecko.Pool
	seen := map[string]bool{}
	for page := 1; len(pools) < o.MaxPools; page++ {
		q := url.Values{"dexes": {coingecko.DexMeteoraDLMM}, "sort": {"h24_volume_usd_desc"}, "page": {strconv.Itoa(page)}}
		ps, err := d.CG.Megafilter(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("megafilter page %d: %w", page, err)
		}
		if page == 1 {
			sc.Sources = append(sc.Sources, "/onchain/pools/megafilter?"+q.Encode())
		}
		for _, p := range ps {
			if !seen[p.Address] && len(pools) < o.MaxPools {
				seen[p.Address] = true
				pools = append(pools, p)
			}
		}
		if len(ps) < 20 {
			break
		}
	}
	// Trending rank (Hot signal only).
	rank := map[string]int{}
	trendN := 0
	for page := 1; page <= o.TrendingPages; page++ {
		ps, err := d.CG.TrendingPools(ctx, page, "24h")
		if err != nil {
			return nil, fmt.Errorf("trending page %d: %w", page, err)
		}
		for _, p := range ps {
			trendN++
			if _, ok := rank[p.Address]; !ok {
				rank[p.Address] = trendN
			}
		}
	}

	// 2. lb_pair owner check, batched (getMultipleAccounts).
	addrs := make([]string, len(pools))
	for i, p := range pools {
		addrs[i] = p.Address
	}
	_, lbErrs, err := d.Chain.LbPairs(ctx, addrs)
	if err != nil {
		return nil, fmt.Errorf("lb_pair batch: %w", err)
	}
	kept := pools[:0]
	for _, p := range pools {
		if e := lbErrs[p.Address]; e != nil && chain.IsNotDLMM(e) {
			sc.DroppedDLMM = append(sc.DroppedDLMM, p.Address+" "+p.Name)
			continue
		}
		kept = append(kept, p)
	}
	pools = kept

	// 3. Pool data, batched (/pools/multi, 50 per call).
	addrs = addrs[:0]
	for _, p := range pools {
		addrs = append(addrs, p.Address)
	}
	full, err := d.CG.PoolsMulti(ctx, addrs)
	if err != nil {
		return nil, fmt.Errorf("pools/multi: %w", err)
	}
	for i, p := range pools {
		if f, ok := full[p.Address]; ok {
			pools[i] = f
		}
	}

	// 4. Mint accounts, batched (getMultipleAccounts). Build reads them from cache.
	var mints []string
	for _, p := range pools {
		_, m := tokenSide(p)
		mints = append(mints, m)
	}
	if _, _, err := d.Chain.Mints(ctx, uniqStrings(mints)); err != nil {
		return nil, fmt.Errorf("mint batch: %w", err)
	}

	// 5. Views (token info, coin categories, candles for eligible pools only).
	entries := make([]*Entry, len(pools))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < max(1, o.Workers); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				v := d.Build(ctx, pools[i])
				entries[i] = &Entry{View: v, Quotes: map[string]*pricing.Quote{}, TrendingRank: rank[pools[i].Address]}
			}
		}()
	}
	for i := range pools {
		next <- i
	}
	close(next)
	wg.Wait()

	// 6. Quotes and status.
	for _, e := range entries {
		if e.View.NotDLMM {
			sc.DroppedDLMM = append(sc.DroppedDLMM, e.View.Pool.Address+" "+e.View.Pool.Name)
			continue
		}
		d.classify(e, sample, o)
		sc.Entries = append(sc.Entries, e)
	}

	// 7. Heat over the whole list (SPEC 6.10). Ranking only, never pricing.
	ins := make([]pricing.HeatInput, len(sc.Entries))
	for i, e := range sc.Entries {
		p := e.View.Pool
		fee := 0.0
		if e.View.Pair != nil {
			fee = e.View.Pair.BaseFee()
		}
		ins[i] = pricing.HeatInput{
			Volume1h: p.VolumeUSD.H1.V, Volume24h: p.VolumeUSD.H24.V, FeeRate: fee, TVL: p.ReserveUSD.V,
			Buyers1h: float64(p.Transactions.H1.Buyers), Buyers24h: float64(p.Transactions.H24.Buyers),
			BuyVolume1h: p.BuyVolumeUSD.H1.V, SellVolume1h: p.SellVolumeUSD.H1.V,
			TrendingRank: e.TrendingRank, TrendingCount: trendN,
		}
	}
	for i, h := range pricing.HeatScores(ins, pricing.DefaultHeatWeights()) {
		sc.Entries[i].Heat = h
	}
	sort.SliceStable(sc.Entries, func(i, j int) bool { return netAPR(sc.Entries[i]) > netAPR(sc.Entries[j]) })

	c1, h1 := d.CG.Stats()
	sc.Calls, sc.CacheHits, sc.RPCCalls = c1-c0, h1-h0, rpcCalls()-r0
	sc.Wall = time.Since(t0)
	return sc, nil
}

func (d *Deps) classify(e *Entry, sample *Sample, o ScanOptions) {
	v := e.View
	switch {
	case v.Blocked():
		e.Status = StatusBlocked
		for _, b := range v.Blocks {
			e.Reasons = append(e.Reasons, b.Reason)
		}
		return
	case len(v.Errors) > 0:
		e.Status, e.Reasons = StatusError, v.Errors
		return
	case len(v.Ineligible) > 0:
		e.Status, e.Reasons = StatusUnavailable, v.Ineligible
		return
	}
	ageB := pricing.AgeBucket(v.AgeHours)
	if sample == nil || !sample.Priced(ageB) {
		e.Status, e.Reasons = StatusUnavailable, []string{"insufficient unbiased history"}
		return
	}
	own := v.OwnWindows(d.Params, o.TermHours)
	coh := pricing.SelectCohort(sample.Windows, ageB)
	if len(coh) == 0 {
		// A priced bucket with no windows in the sample is still unpriced:
		// never fall back to the pool's own history alone.
		e.Status, e.Reasons = StatusUnavailable, []string{"insufficient unbiased history"}
		return
	}
	for _, x := range o.Xs {
		q, err := pricing.Price(d.Params, v.Market, pricing.Request{AmountUSD: o.AmountUSD, X: x, TermHours: o.TermHours, HoldDays: o.HoldDays}, own, coh)
		if err != nil {
			e.Reasons = append(e.Reasons, fmt.Sprintf("X=%.0f%%: %v", x*100, err))
			continue
		}
		qq := q
		e.Quotes[fmt.Sprintf("%.0f", x*100)] = &qq
		if e.Best == nil || qq.NetAPR > e.Best.NetAPR {
			e.Best = &qq
		}
	}
	switch {
	case e.Best == nil:
		e.Status = StatusUnavailable
	case e.Best.NetAPR > 0:
		e.Status = StatusProtectable
	default:
		e.Status = StatusNotWorth
	}
}

// netAPR sorts the list: priced pools by net APR after cover, then the rest.
func netAPR(e *Entry) float64 {
	if q := e.Quotes["30"]; q != nil {
		return q.NetAPR
	}
	if e.Best != nil {
		return e.Best.NetAPR
	}
	return -1e18
}

// MaxQuoteAge is the oldest pool data a Plan quote may use (SPEC 6.7, 7).
const MaxQuoteAge = 60 * time.Second

// QuoteFresh fetches one pool on request and prices it, for the Plan screen.
// Pool data comes through the 60 s cache, and the quote is refused if any
// market number it uses is older than MaxQuoteAge. Hard blocks and
// eligibility are re-checked exactly as in a scan.
func (d *Deps) QuoteFresh(ctx context.Context, addr string, sample *Sample, o ScanOptions) (*Entry, error) {
	v, err := d.Load(WithFresh(ctx), addr)
	if err != nil {
		return nil, err
	}
	if v.NotDLMM {
		return nil, fmt.Errorf("pool %s is not a Meteora DLMM pool", addr)
	}
	now := d.now()
	for k, n := range v.Numbers {
		if !strings.HasPrefix(n.Source, "/onchain/") {
			continue // pool parameters from the lb_pair account, not market data
		}
		if age := now.Sub(n.AsOf); age > MaxQuoteAge {
			return nil, fmt.Errorf("%s is %s old (limit %s); refusing to quote", k, age.Round(time.Second), MaxQuoteAge)
		}
	}
	e := &Entry{View: v, Quotes: map[string]*pricing.Quote{}}
	d.classify(e, sample, o)
	return e, nil
}
