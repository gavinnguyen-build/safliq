package pricing

import (
	"errors"
	"math"
)

// CohortWindow is a window from another pool, with that pool's TVL bucket.
// TVLBucket is -1 when the pool's TVL is now too low to place it (dead or
// drained pools): such windows count in every TVL bucket. This is our
// reading of SPEC 6.2, which asks for TVL buckets "including dead pools"
// but historical per-window TVL is not available.
type CohortWindow struct {
	Window
	Pool      string `json:"pool"`
	TVLBucket int    `json:"tvl_bucket"`
}

// SelectCohort returns the windows in the quoted pool's age bucket (age at
// window start) and TVL bucket. If fewer than minWindows match, the TVL
// bucket is dropped and only the age bucket is used. rule says which.
func SelectCohort(all []CohortWindow, ageB, tvlB, minWindows int) (ws []Window, rule string) {
	for _, c := range all {
		if AgeBucket(c.AgeHours) == ageB && (c.TVLBucket == tvlB || c.TVLBucket == -1) {
			ws = append(ws, c.Window)
		}
	}
	if len(ws) >= minWindows {
		return ws, "age+tvl"
	}
	ws = ws[:0]
	for _, c := range all {
		if AgeBucket(c.AgeHours) == ageB {
			ws = append(ws, c.Window)
		}
	}
	return ws, "age"
}

// Market is what the quote needs about the mainnet pool and its token at
// quote time. Pointers are nil when CoinGecko returned null; a null holder
// field counts as the flag being on (SPEC 6.3).
type Market struct {
	P0              float64 // 15-minute TWAP now, USD per token
	TVLUSD          float64 // reserve_in_usd
	Volume24hUSD    float64
	Volume6hUSD     float64
	FeeRate         float64 // pool base fee as a fraction (0.003 = 0.3%), from lb_pair
	QuoteReserveUSD float64 // quote-side reserve of the mainnet pool (SPEC 6.6)
	NetBuy1hUSD     *float64

	MintAuthority bool     // mint authority still set (mint account, RPC)
	Top10Pct      *float64 // holders.distribution_percentage.top_10, percent
}

type Request struct {
	AmountUSD float64
	X         float64 // deductible as a fraction of V0
	TermHours float64 // cover term T (24h; renewed daily)
	HoldDays  float64 // holding period H (SPEC 6.5): entry cost is spread over it
}

// Quote is the full result, every component kept so the API can show it.
type Quote struct {
	Request
	Cover
	MinX     float64  `json:"min_deductible"`
	Lower    float64  `json:"range_lower"`
	Upper    float64  `json:"range_upper"`
	Bins     int      `json:"bins"`
	SwapUSD  float64  `json:"swap_usd"`
	Position Position `json:"-"`

	NOwn       int     `json:"n_own"`
	NCohort    int     `json:"n_cohort"`
	OwnWeight  float64 `json:"own_weight"`
	FairOwn    float64 `json:"fair_own"`
	FairCohort float64 `json:"fair_cohort"`
	Fair       float64 `json:"fair"`
	PayoutProb float64 `json:"payout_probability"` // share of windows with a payout
	DeadShare  float64 `json:"dead_share"`

	RugFlags   []string `json:"rug_flags"`
	RugPerDay  float64  `json:"rug_per_day"`
	RugUSD     float64  `json:"rug_usd"`
	MarginUSD  float64  `json:"margin_usd"`
	Premium    float64  `json:"premium"`
	PremiumMin bool     `json:"premium_floor_applied"`

	InRange     float64 `json:"in_range"`
	Decay       float64 `json:"decay"`
	FeeUSD      float64 `json:"expected_fees"`
	FeeAPR      float64 `json:"fee_apr"`
	HeadlineAPR float64 `json:"headline_apr"`
	EntryCost   float64 `json:"entry_cost"`
	PremiumAPR  float64 `json:"premium_apr"`
	EntryAPR    float64 `json:"entry_cost_apr"`
	NetAPR      float64 `json:"net_apr_after_cover"`

	// Cost breakdown, each annualized like the premium (SPEC 6.9 rerun
	// report). FairAPR + RugAPR + MarginAPR = PremiumAPR unless the floor
	// applied; FloorAPR is the floor's top-up in that case.
	FairAPR   float64 `json:"fair_apr"`
	RugAPR    float64 `json:"surcharge_apr"`
	MarginAPR float64 `json:"margin_apr"`
	FloorAPR  float64 `json:"floor_apr"`
}

// Price builds the position, the cover and the premium for one request
// (SPEC 5, 6.2-6.6). own and cohort are windows for the same term.
func Price(p Params, m Market, r Request, own, cohort []Window) (Quote, error) {
	if m.P0 <= 0 || r.AmountUSD <= 0 || r.TermHours <= 0 || r.HoldDays <= 0 {
		return Quote{}, errors.New("price: invalid input")
	}
	pos, swap, err := SpotPosition(m.P0, r.AmountUSD, p.BinStepBps, p.BinsBelow, p.BinsAbove)
	if err != nil {
		return Quote{}, err
	}
	q := Quote{Request: r, Position: pos, SwapUSD: swap, Bins: len(pos.Bins),
		Lower: pos.Lower(), Upper: pos.Upper(), MinX: pos.MinDeductible()}
	cov, err := NewCover(pos, r.X, p.K2Frac)
	if err != nil {
		return q, err
	}
	q.Cover = cov

	// Fair premium (SPEC 6.2).
	q.NOwn, q.NCohort = len(own), len(cohort)
	var probN, deadN, allN int
	mean := func(ws []Window) float64 {
		if len(ws) == 0 {
			return 0
		}
		var s float64
		for _, w := range ws {
			pay := cov.Payout(m.P0 * w.Ratio) // dead windows have Ratio 0
			s += pay
			allN++
			if pay > 0 {
				probN++
			}
			if w.Dead {
				deadN++
			}
		}
		return s / float64(len(ws))
	}
	q.FairOwn = mean(own)
	q.FairCohort = mean(cohort)
	q.OwnWeight = math.Min(1, float64(len(own))/p.OwnFullWindows) * p.OwnMaxWeight
	switch {
	case len(cohort) == 0 && len(own) == 0:
		return q, errors.New("no historical windows: cannot price")
	case len(cohort) == 0:
		// No cohort sample: fall back to own windows alone. Flagged in RugFlags
		// so the caller can see the cohort was missing.
		q.OwnWeight = 1
		q.RugFlags = append(q.RugFlags, "no_cohort_windows")
	}
	q.Fair = q.OwnWeight*q.FairOwn + (1-q.OwnWeight)*q.FairCohort
	if allN > 0 {
		q.PayoutProb = float64(probN) / float64(allN)
		q.DeadShare = float64(deadN) / float64(allN)
	}

	// Rug surcharge (SPEC 6.3).
	flags, perDay := RugSurcharge(p, m)
	q.RugFlags = append(q.RugFlags, flags...)
	q.RugPerDay = perDay
	q.RugUSD = perDay * r.TermHours / 24 * cov.C

	// Premium (SPEC 6.4).
	q.MarginUSD = (q.Fair + q.RugUSD) * p.Margin
	q.Premium = q.Fair + q.RugUSD + q.MarginUSD
	floorTop := 0.0
	if q.Premium < p.MinPremiumUSD {
		floorTop = p.MinPremiumUSD - q.Premium
		q.Premium, q.PremiumMin = p.MinPremiumUSD, true
	}

	// APR (SPEC 6.5).
	termDays := r.TermHours / 24
	q.InRange = meanInRange(own)
	if len(own) == 0 {
		q.InRange = meanInRange(cohort)
	}
	volH := m.Volume6hUSD / 6
	if m.Volume24hUSD > 0 {
		q.Decay = clamp(volH/(m.Volume24hUSD/24), p.DecayMin, p.DecayMax)
	} else {
		q.Decay = p.DecayMin
	}
	v0 := cov.V0
	q.FeeUSD = volH * q.Decay * r.TermHours * m.FeeRate * v0 / (m.TVLUSD + v0) * q.InRange
	q.FeeAPR = q.FeeUSD / v0 * 365 / termDays
	if m.TVLUSD > 0 {
		q.HeadlineAPR = m.Volume24hUSD * m.FeeRate / m.TVLUSD * 365
	}

	// Entry cost (SPEC 6.6), spread over the holding period H (SPEC 6.5).
	// Exit value is taken as the token value at entry.
	exit := swap
	impIn := swap / (m.QuoteReserveUSD + swap)
	impOut := exit / (m.QuoteReserveUSD + exit)
	q.EntryCost = swap*(m.FeeRate+impIn) + exit*(m.FeeRate+impOut)

	ann := func(usd float64) float64 { return usd / v0 * 365 / termDays }
	q.PremiumAPR = ann(q.Premium)
	q.FairAPR, q.RugAPR, q.MarginAPR, q.FloorAPR = ann(q.Fair), ann(q.RugUSD), ann(q.MarginUSD), ann(floorTop)
	q.EntryAPR = q.EntryCost / v0 * 365 / r.HoldDays
	q.NetAPR = q.FeeAPR - q.PremiumAPR - q.EntryAPR
	return q, nil
}

// RugSurcharge returns the flags that are on and the per-day surcharge
// (SPEC 6.3). A null top-10 share counts as the highest level. A null 1h net
// buy volume also counts as the flag on: SPEC 6.3 states the null rule for
// the holder field only; we read it the conservative way for this one too.
func RugSurcharge(p Params, m Market) ([]string, float64) {
	var flags []string
	var r float64
	add := func(name string, v float64) { flags = append(flags, name); r += v }
	if m.MintAuthority {
		add("mint_authority_set", p.RugMintAuthority)
	}
	switch {
	case m.Top10Pct == nil || *m.Top10Pct > 70:
		add("top10_over_70", p.RugTop10Over70)
	case *m.Top10Pct > 50:
		add("top10_over_50", p.RugTop10Over50)
	}
	if m.NetBuy1hUSD == nil || (m.TVLUSD > 0 && -*m.NetBuy1hUSD > p.RugNetSellFrac*m.TVLUSD) {
		add("net_selling_1h", p.RugNetSelling)
	}
	if r > p.RugCapPerDay {
		r = p.RugCapPerDay
	}
	return flags, r
}

func meanInRange(ws []Window) float64 {
	if len(ws) == 0 {
		return 0
	}
	var s float64
	for _, w := range ws {
		s += w.InRange
	}
	return s / float64(len(ws))
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
