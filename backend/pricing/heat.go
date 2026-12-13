package pricing

import "sort"

// Heat signals for one pool (SPEC 6.10). Missing inputs are NaN-free: a
// pool with no data for a signal gets 0 for it, which ranks it lowest.
type HeatInput struct {
	Volume1h      float64
	Volume24h     float64
	FeeRate       float64
	TVL           float64
	Buyers1h      float64
	Buyers24h     float64
	BuyVolume1h   float64
	SellVolume1h  float64
	TrendingRank  int // 1 = top of the trending list; 0 = absent
	TrendingCount int // length of the trending list the rank came from
}

// HeatWeights are the starting weights of SPEC 6.10 (liquidity inflow dropped).
type HeatWeights struct {
	Acceleration, FeeYield, Buyers, NetBuy, Trending float64
	HotMin, AccelMin                                 float64
}

// DefaultHeatWeights: SPEC 6.10 starting values.
func DefaultHeatWeights() HeatWeights {
	return HeatWeights{Acceleration: 0.35, FeeYield: 0.30, Buyers: 0.15, NetBuy: 0.10, Trending: 0.10, HotMin: 70, AccelMin: 2}
}

type HeatSignals struct {
	Acceleration float64 `json:"volume_acceleration"`
	FeeYield     float64 `json:"fee_yield_1h"`
	Buyers       float64 `json:"buyer_momentum"`
	NetBuy       float64 `json:"net_buy_pressure"`
	Trending     float64 `json:"trending"`
}

type Heat struct {
	Signals HeatSignals `json:"signals"`
	Score   float64     `json:"heat"`
	Hot     bool        `json:"hot"`
}

func Signals(in HeatInput) HeatSignals {
	var s HeatSignals
	if in.Volume24h > 0 {
		s.Acceleration = in.Volume1h / (in.Volume24h / 24)
	}
	if in.TVL > 0 {
		s.FeeYield = in.Volume1h * in.FeeRate / in.TVL
	}
	if in.Buyers24h > 0 {
		s.Buyers = in.Buyers1h / (in.Buyers24h / 24)
	}
	if v := in.BuyVolume1h + in.SellVolume1h; v > 0 {
		s.NetBuy = (in.BuyVolume1h - in.SellVolume1h) / v
	}
	if in.TrendingRank > 0 && in.TrendingCount > 0 {
		// Higher is better: rank 1 of n scores n, absent scores 0.
		s.Trending = float64(in.TrendingCount - in.TrendingRank + 1)
	}
	return s
}

// HeatScores computes heat for every pool in the list: 100 · Σ w_k ·
// pct_rank_k, with pct_rank the pool's percentile among the list (ties
// share the mean rank). Hot: heat ≥ 70 and acceleration ≥ 2.
func HeatScores(ins []HeatInput, w HeatWeights) []Heat {
	n := len(ins)
	out := make([]Heat, n)
	if n == 0 {
		return out
	}
	sig := make([]HeatSignals, n)
	for i, in := range ins {
		sig[i] = Signals(in)
	}
	ranks := func(get func(HeatSignals) float64) []float64 {
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool { return get(sig[idx[a]]) < get(sig[idx[b]]) })
		r := make([]float64, n)
		for i := 0; i < n; {
			j := i
			for j+1 < n && get(sig[idx[j+1]]) == get(sig[idx[i]]) {
				j++
			}
			// percentile of the tie group's mean position, in [0, 1]
			p := 0.0
			if n > 1 {
				p = (float64(i) + float64(j)) / 2 / float64(n-1)
			} else {
				p = 1
			}
			for k := i; k <= j; k++ {
				r[idx[k]] = p
			}
			i = j + 1
		}
		return r
	}
	ra := ranks(func(s HeatSignals) float64 { return s.Acceleration })
	rf := ranks(func(s HeatSignals) float64 { return s.FeeYield })
	rb := ranks(func(s HeatSignals) float64 { return s.Buyers })
	rn := ranks(func(s HeatSignals) float64 { return s.NetBuy })
	rt := ranks(func(s HeatSignals) float64 { return s.Trending })
	for i := range out {
		h := 100 * (w.Acceleration*ra[i] + w.FeeYield*rf[i] + w.Buyers*rb[i] + w.NetBuy*rn[i] + w.Trending*rt[i])
		out[i] = Heat{Signals: sig[i], Score: h, Hot: h >= w.HotMin && sig[i].Acceleration >= w.AccelMin}
	}
	return out
}
