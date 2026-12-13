package market

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/poollist"
	"safliq/backend/pricing"
)

// Sample is the survivorship-free cohort sample (SPEC 6.2). It is never
// "pools alive today": in on-chain mode every DLMM lb_pair address comes from
// getProgramAccounts, so pools that died are in it whatever CoinGecko's
// lists show today.
type Sample struct {
	Mode      string    `json:"mode"` // "onchain" or "young"
	TermHours float64   `json:"term_hours"`
	BuiltAt   time.Time `json:"built_at"`

	// Universe and selection, for the report.
	ListedLbPairs  int    `json:"listed_lb_pairs"`    // on-chain list size (onchain mode)
	KnownToCG      int    `json:"known_to_coingecko"` // of those, pools /pools/multi returns
	CreatedInRange int    `json:"created_in_range"`   // created inside the sampling range
	Sampled        int    `json:"sampled"`
	RangeNote      string `json:"range"`

	// PricedBuckets are the age buckets this sample prices without bias. A
	// pool in another bucket is "Cover unavailable: insufficient unbiased
	// history" (SPEC 6.1).
	PricedBuckets []int `json:"priced_buckets"`

	Pools       []SamplePool           `json:"pools"`
	Excluded    []string               `json:"excluded_market_hours"`
	NoTokenData int                    `json:"tokens_without_coingecko_data"` // treated as no coin id (24/7)
	Errors      int                    `json:"pools_with_errors"`
	Windows     []pricing.CohortWindow `json:"windows"`
	// StateWindows are the Cover v2 windows (SPEC 6.2): state at start and
	// outcomes for every tenor of the ladder.
	StateWindows []pricing.StateWindow `json:"state_windows,omitempty"`
	ExtraRange   string                `json:"extra_range,omitempty"`
	ExtraPools   int                   `json:"extra_pools,omitempty"`
	CoreRange    string                `json:"core_range,omitempty"`
	CorePools    int                   `json:"core_pools,omitempty"`
	// Settlement is token-level (SPEC 5.3, 5.4): the reference pools used
	// per sampled pool, for the report.
	RefPools map[string][]string `json:"ref_pools,omitempty"`
	Sources  []string            `json:"sources"`
}

// SamplePool is one sampled pool and what it contributed. A pool that was
// never eligible contributes no window but still counts in the sample.
type SamplePool struct {
	Address   string    `json:"address"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	TVLNow    float64   `json:"tvl_now_usd"`
	EverElig  bool      `json:"ever_eligible"`
	Windows   int       `json:"windows"`
	Dead      int       `json:"dead_windows"`
	Error     string    `json:"error,omitempty"`
	Core      bool      `json:"core,omitempty"`
	Extra     bool      `json:"extra,omitempty"`       // from the extra creation range
	CoreSamp  bool      `json:"core_sample,omitempty"` // from the explicit Core sample
	StateWins int       `json:"state_windows,omitempty"`
}

func (s *Sample) Priced(bucket int) bool {
	for _, b := range s.PricedBuckets {
		if b == bucket {
			return true
		}
	}
	return false
}

type SampleOptions struct {
	Mode            string // "onchain" (needs an RPC with getProgramAccounts) or "young"
	ListPath        string // on-chain address list cache (fetched once)
	MeteoraListPath string // fallback address list (Meteora, addresses only), cached once
	IndexPath       string // address -> pool_created_at cache (fetched once per address)
	CreatedMinDays  int    // onchain: sample pools created between these ages
	CreatedMaxDays  int
	MaxPools        int // onchain: deterministic sample size from the range (>= 300 per M2)
	YoungDays       int // young: creation days 0..YoungDays-1, which megafilter still lists in full
	// ExtraFrom/ExtraTo add every pool created in [ExtraFrom, ExtraTo) from
	// the same full address list (SPEC 6.8 v2 validation: Nov 20 - Dec 10).
	ExtraFrom, ExtraTo time.Time
	// CoreFrom, when set, adds the main Meteora DLMM pools of the Core tokens
	// (market.CorePools), with history from CoreFrom only.
	CoreFrom          time.Time
	CorePerToken      int
	CoreMinReserveUSD float64
	Workers           int
	Log               func(format string, a ...any)
}

func DefaultSampleOptions() SampleOptions {
	return SampleOptions{
		Mode: "onchain", ListPath: "data/lbpair_list.json", MeteoraListPath: "data/meteora_pool_list.json", IndexPath: "data/pool_index.json",
		CreatedMinDays: 30, CreatedMaxDays: 90, MaxPools: 600,
		YoungDays: 6, Workers: 6, Log: func(string, ...any) {},
	}
}

// indexEntry caches what /pools/multi says about an address (static data).
type indexEntry struct {
	Known     bool      `json:"k"`
	CreatedAt time.Time `json:"c,omitempty"`
	Name      string    `json:"n,omitempty"`
	Base      string    `json:"b,omitempty"`
	Quote     string    `json:"q,omitempty"`
}

// BuildSample builds the sample for a cover term.
func (d *Deps) BuildSample(ctx context.Context, termHours float64, o SampleOptions) (*Sample, error) {
	now := d.now()
	s := &Sample{Mode: o.Mode, TermHours: termHours, BuiltAt: now.UTC()}
	var pools []coingecko.Pool
	extraSet := map[string]bool{}
	coreSet := map[string]bool{}
	switch o.Mode {
	case "onchain":
		list, err := d.Chain.ListLbPairs(ctx, o.ListPath)
		if err != nil {
			// No RPC served getProgramAccounts: fall back to Meteora's pool
			// list, addresses only (SPEC 7 exception). Every address is still
			// owner-checked over RPC below; no Meteora number is used.
			o.Log("sample: getProgramAccounts failed (%v); using the Meteora pool list for addresses", err)
			list, err = poollist.Meteora(ctx, o.MeteoraListPath, o.Log)
			if err != nil {
				return nil, fmt.Errorf("pool list: getProgramAccounts failed and %w", err)
			}
		}
		s.ListedLbPairs = len(list.Addresses)
		s.Sources = append(s.Sources, list.Source)
		o.Log("sample: %d lb_pair accounts on-chain (list fetched %s)", len(list.Addresses), list.FetchedAt.Format(time.RFC3339))
		idx, err := d.poolIndex(ctx, list.Addresses, o)
		if err != nil {
			return nil, err
		}
		lo, hi := now.Add(-time.Duration(o.CreatedMaxDays)*24*time.Hour), now.Add(-time.Duration(o.CreatedMinDays)*24*time.Hour)
		var inRange []string
		for _, a := range list.Addresses {
			e := idx[a]
			if e.Known {
				s.KnownToCG++
				if e.CreatedAt.After(lo) && e.CreatedAt.Before(hi) {
					inRange = append(inRange, a)
				}
			}
		}
		s.CreatedInRange = len(inRange)
		var extra []string
		if !o.ExtraFrom.IsZero() {
			for _, a := range list.Addresses {
				if e := idx[a]; e.Known && !e.CreatedAt.Before(o.ExtraFrom) && e.CreatedAt.Before(o.ExtraTo) {
					extra = append(extra, a)
				}
			}
			sort.Strings(extra)
			s.ExtraRange = fmt.Sprintf("every pool created %s to %s (full address list)", o.ExtraFrom.Format(time.DateOnly), o.ExtraTo.Format(time.DateOnly))
			s.ExtraPools = len(extra)
		}
		// Deterministic sample: order by a hash of the address, take MaxPools.
		sort.Slice(inRange, func(i, j int) bool { return hash(inRange[i]) < hash(inRange[j]) })
		if len(inRange) > o.MaxPools {
			inRange = inRange[:o.MaxPools]
		}
		for _, a := range append(inRange, extra...) {
			e := idx[a]
			pools = append(pools, coingecko.Pool{Address: a, Name: e.Name, PoolCreatedAt: e.CreatedAt,
				BaseTokenID: "solana_" + e.Base, QuoteTokenID: "solana_" + e.Quote})
		}
		for _, a := range extra {
			extraSet[a] = true
		}
		if !o.CoreFrom.IsZero() {
			cps, srcs, err := d.CorePools(ctx, o.CorePerToken, o.CoreMinReserveUSD)
			if err != nil {
				return nil, fmt.Errorf("core sample: %w", err)
			}
			have := map[string]bool{}
			for _, p := range pools {
				have[p.Address] = true
			}
			for _, p := range cps {
				coreSet[p.Address] = true
				if !have[p.Address] {
					pools = append(pools, p)
				}
			}
			s.Sources = append(s.Sources, srcs...)
			s.CorePools = len(cps)
			s.CoreRange = fmt.Sprintf("main Meteora DLMM pools of the Core tokens (up to %d per token, reserve >= $%.0f), history from %s", o.CorePerToken, o.CoreMinReserveUSD, o.CoreFrom.Format(time.DateOnly))
			o.Log("sample: %d Core pools added", len(cps))
		}
		s.RangeNote = fmt.Sprintf("pools created %d-%d days ago, any current state, full history from creation", o.CreatedMinDays, o.CreatedMaxDays)
		s.PricedBuckets = []int{0, 1, 2, 3}
	case "young":
		// megafilter lists pools in full only while they are young (checked
		// 2026-12-13: ~65/day at 0-5 days, far fewer later), so only those
		// creation days are survivorship-free. >14d is not priced.
		seen := map[string]bool{}
		for day := 0; day < o.YoungDays; day++ {
			for page := 1; page <= 20; page++ {
				q := url.Values{"dexes": {coingecko.DexMeteoraDLMM}, "sort": {"pool_created_at_desc"},
					"pool_created_hour_min": {strconv.Itoa(day * 24)}, "pool_created_hour_max": {strconv.Itoa(day*24 + 24)}, "page": {strconv.Itoa(page)}}
				ps, err := d.CG.Megafilter(ctx, q)
				if err != nil {
					return nil, err
				}
				if page == 1 {
					s.Sources = append(s.Sources, "/onchain/pools/megafilter?"+q.Encode())
				}
				for _, p := range ps {
					if !seen[p.Address] {
						seen[p.Address] = true
						pools = append(pools, p)
					}
				}
				if len(ps) < 20 {
					break
				}
			}
		}
		s.CreatedInRange = len(pools)
		s.RangeNote = fmt.Sprintf("pools created 0-%d days ago (megafilter lists these in full), full history; >14d not priced", o.YoungDays)
		s.PricedBuckets = []int{0, 1, 2}
	default:
		return nil, fmt.Errorf("sample mode %q", o.Mode)
	}
	s.Sampled = len(pools)
	o.Log("sample: %d pools to process (%s)", len(pools), s.RangeNote)

	// Drop non-DLMM pools (SPEC 6.1) in one batched read.
	addrs := make([]string, len(pools))
	for i, p := range pools {
		addrs[i] = p.Address
	}
	if _, errs, err := d.Chain.LbPairs(ctx, addrs); err != nil {
		return nil, fmt.Errorf("sample lb_pair check: %w", err)
	} else {
		kept := pools[:0]
		for _, p := range pools {
			if e := errs[p.Address]; e == nil {
				kept = append(kept, p)
			}
		}
		pools = kept
	}

	// Market hours (SPEC 6.1), batched: coin ids from /tokens/multi, then
	// categories from /coins/{id} for tokens that have one.
	mints := make([]string, 0, len(pools))
	for _, p := range pools {
		_, m := tokenSide(p)
		mints = append(mints, m)
	}
	td, err := d.CG.TokensMulti(ctx, uniqStrings(mints))
	if err != nil {
		return nil, fmt.Errorf("sample token data: %w", err)
	}
	cats := map[string]string{}
	core := map[string]bool{}
	for _, m := range uniqStrings(mints) {
		core[m] = pricing.IsCore(m, nil, nil)
		t, ok := td[m]
		if !ok {
			s.NoTokenData++
			continue
		}
		if t.CoinID == nil || *t.CoinID == "" {
			continue
		}
		co, err := d.CG.Coin(ctx, *t.CoinID)
		if err != nil {
			return nil, fmt.Errorf("sample coin %s: %w", *t.CoinID, err)
		}
		cats[m] = pricing.MarketHours(co.Categories)
		core[m] = pricing.IsCore(m, co.Categories, co.Rank)
	}

	spec := Spec(d.Params, termHours, 0)
	type result struct {
		sp       SamplePool
		ws       []pricing.CohortWindow
		sw       []pricing.StateWindow
		refs     []string
		excluded string
		err      error
	}
	res := make([]result, len(pools))
	var wg sync.WaitGroup
	next := make(chan int)
	workers := max(1, o.Workers)
	var done int64
	var mu sync.Mutex
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				p := pools[i]
				r := result{sp: SamplePool{Address: p.Address, Name: p.Name, CreatedAt: p.PoolCreatedAt}}
				side, mint := tokenSide(p)
				if cat := cats[mint]; cat != "" {
					r.excluded = p.Address + " " + p.Name + " (" + cat + ")"
				} else {
					var notBefore int64
					if coreSet[p.Address] {
						notBefore = o.CoreFrom.Unix()
					}
					r.sp, r.ws, r.sw, r.refs, r.err = d.poolHistory(ctx, p, side, mint, termHours, spec, now, core[mint], notBefore)
					r.sp.Core, r.sp.Extra, r.sp.CoreSamp = core[mint], extraSet[p.Address], coreSet[p.Address]
				}
				res[i] = r
				mu.Lock()
				done++
				if done%50 == 0 {
					o.Log("sample: processed %d/%d pools", done, len(pools))
				}
				mu.Unlock()
			}
		}()
	}
	for i := range pools {
		next <- i
	}
	close(next)
	wg.Wait()
	for _, r := range res {
		if r.err != nil {
			// Surface the failure on the pool; it contributes no window.
			r.sp.Error = r.err.Error()
			s.Errors++
			s.Pools = append(s.Pools, r.sp)
			continue
		}
		if r.excluded != "" {
			s.Excluded = append(s.Excluded, r.excluded)
			continue
		}
		s.Pools = append(s.Pools, r.sp)
		if len(r.refs) > 0 {
			if s.RefPools == nil {
				s.RefPools = map[string][]string{}
			}
			s.RefPools[r.sp.Address] = r.refs
		}
		s.Windows = append(s.Windows, r.ws...)
		s.StateWindows = append(s.StateWindows, r.sw...)
	}
	o.Log("sample: %d pools kept, %d windows, %d left out for market hours", len(s.Pools), len(s.Windows), len(s.Excluded))
	return s, nil
}

// poolHistory finds the hours the pool was eligible from its hourly candles
// (trailing 24h volume and age at that hour, data before it only), then
// fetches minute candles only around those hours and builds the windows.
func (d *Deps) poolHistory(ctx context.Context, p coingecko.Pool, side, mint string, termHours float64, spec pricing.WindowSpec, now time.Time, core bool, notBefore int64) (SamplePool, []pricing.CohortWindow, []pricing.StateWindow, []string, error) {
	sp := SamplePool{Address: p.Address, Name: p.Name, CreatedAt: p.PoolCreatedAt}
	created := p.PoolCreatedAt.Unix()
	hc, err := d.hourHistory(ctx, p.Address, side, max(created, notBefore))
	if err != nil {
		return sp, nil, nil, nil, fmt.Errorf("hour candles %s: %w", p.Address, err)
	}
	// Trailing 24h volume at each hour start, from bars strictly before it.
	vol := map[int64]float64{}
	for _, c := range hc {
		vol[c.TS/3600*3600] += c.Volume
	}
	first, last := int64(-1), int64(-1)
	var sum float64
	start := created / 3600 * 3600
	for h := start; h <= now.Unix(); h += 3600 {
		sum += vol[h-3600]
		sum -= vol[h-3600-86_400]
		if h-created >= spec.MinAgeSec && sum >= spec.MinVol24h && (notBefore == 0 || h >= notBefore+86_400+3600) {
			if first < 0 {
				first = h
			}
			last = h
		}
	}
	if first < 0 {
		return sp, nil, nil, nil, nil // never eligible: no window, still in the sample
	}
	sp.EverElig = true
	from := first - 86_400 - 3600
	if from < created {
		from = created
	}
	to := last + int64(termHours*3600) + spec.DeadAfter + 3600
	if to > now.Unix() {
		to = now.Unix()
	}
	cs, _, err := d.CG.MinuteCandles(ctx, p.Address, side, from, to)
	if err != nil {
		return sp, nil, nil, nil, fmt.Errorf("minute candles %s: %w", p.Address, err)
	}
	settle, refs, err := d.settleSeries(ctx, p.Address, mint, from, to)
	if err != nil {
		return sp, nil, nil, nil, err
	}
	s := pricing.NewSeries(toPricing(cs), from, to)
	spec.CreatedAt = created
	ws := pricing.Windows(s, spec)
	out := make([]pricing.CohortWindow, 0, len(ws))
	for _, w := range ws {
		if w.Dead {
			sp.Dead++
		}
		out = append(out, pricing.CohortWindow{Window: w, Pool: p.Address})
	}
	sp.Windows = len(ws)
	sw := pricing.StateWindows(s, spec, p.Address, core, settle, d.Params.DeadNoPriceSec)
	sp.StateWins = len(sw)
	return sp, out, sw, refs, nil
}

// hourHistory pages hourly candles back to the pool's creation.
func (d *Deps) hourHistory(ctx context.Context, pool, side string, created int64) ([]coingecko.Candle, error) {
	var all []coingecko.Candle
	before := int64(0)
	for page := 0; page < 10; page++ {
		hc, _, err := d.CG.HourCandles(ctx, pool, side, 1000, before)
		if err != nil {
			return nil, err
		}
		all = append(all, hc...)
		if len(hc) < 1000 || hc[0].TS <= created {
			break
		}
		before = hc[0].TS - 3600 // before_timestamp is inclusive
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TS < all[j].TS })
	return all, nil
}

// poolIndex returns pool_created_at (and tokens) for every address, from a
// disk cache filled through /pools/multi, 50 addresses per call. Addresses
// CoinGecko does not know are recorded as unknown and not asked again.
func (d *Deps) poolIndex(ctx context.Context, addrs []string, o SampleOptions) (map[string]indexEntry, error) {
	idx := map[string]indexEntry{}
	if b, err := os.ReadFile(o.IndexPath); err == nil {
		_ = json.Unmarshal(b, &idx)
	}
	var need []string
	for _, a := range addrs {
		if _, ok := idx[a]; !ok {
			need = append(need, a)
		}
	}
	o.Log("sample: pool index has %d entries, %d addresses to look up (%d calls)", len(idx), len(need), (len(need)+coingecko.MaxMultiPools-1)/coingecko.MaxMultiPools)
	save := func() error {
		_ = os.MkdirAll(filepath.Dir(o.IndexPath), 0o755)
		b, _ := json.Marshal(idx)
		return os.WriteFile(o.IndexPath, b, 0o644)
	}
	for i := 0; i < len(need); i += coingecko.MaxMultiPools {
		chunk := need[i:min(i+coingecko.MaxMultiPools, len(need))]
		got, err := d.CG.PoolsMulti(ctx, chunk)
		if err != nil {
			_ = save()
			return nil, fmt.Errorf("pool index: %w", err)
		}
		for _, a := range chunk {
			if p, ok := got[a]; ok {
				idx[a] = indexEntry{Known: true, CreatedAt: p.PoolCreatedAt, Name: p.Name, Base: p.BaseMint(), Quote: p.QuoteMint()}
			} else {
				idx[a] = indexEntry{Known: false}
			}
		}
		if (i/coingecko.MaxMultiPools)%200 == 199 {
			o.Log("sample: pool index %d/%d", i+len(chunk), len(need))
			if err := save(); err != nil {
				return nil, err
			}
		}
	}
	return idx, save()
}

func uniqStrings(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// LoadOrBuildSample reuses a sample file younger than maxAge built in the
// same mode for the same term.
func (d *Deps) LoadOrBuildSample(ctx context.Context, path string, termHours float64, maxAge time.Duration, o SampleOptions) (*Sample, error) {
	if b, err := os.ReadFile(path); err == nil {
		var s Sample
		if json.Unmarshal(b, &s) == nil && s.TermHours == termHours && s.Mode == o.Mode && d.now().Sub(s.BuiltAt) < maxAge {
			return &s, nil
		}
	}
	s, err := d.BuildSample(ctx, termHours, o)
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	b, _ := json.Marshal(s)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

// marketHours returns the token's market-hours category, or "".
func (d *Deps) marketHours(ctx context.Context, mint string) (string, error) {
	t, err := d.CG.TokenInfo(ctx, mint)
	if err != nil {
		return "", err
	}
	if t.CoinID == nil || *t.CoinID == "" {
		return "", nil
	}
	co, err := d.CG.Coin(ctx, *t.CoinID)
	if err != nil {
		return "", err
	}
	return pricing.MarketHours(co.Categories), nil
}
