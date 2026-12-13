package pricing

import "testing"

func TestHeat(t *testing.T) {
	ins := []HeatInput{
		// hot: 1h volume 3x the hourly mean, top of every signal
		{Volume1h: 3000, Volume24h: 24000, FeeRate: 0.01, TVL: 10000, Buyers1h: 30, Buyers24h: 240, BuyVolume1h: 2000, SellVolume1h: 1000, TrendingRank: 1, TrendingCount: 3},
		{Volume1h: 1000, Volume24h: 24000, FeeRate: 0.01, TVL: 10000, Buyers1h: 10, Buyers24h: 240, BuyVolume1h: 500, SellVolume1h: 500, TrendingRank: 2, TrendingCount: 3},
		{Volume1h: 100, Volume24h: 24000, FeeRate: 0.01, TVL: 10000, Buyers1h: 1, Buyers24h: 240, BuyVolume1h: 0, SellVolume1h: 100},
	}
	h := HeatScores(ins, DefaultHeatWeights())
	if h[0].Score < 99.999 || !h[0].Hot {
		t.Fatalf("top pool: %+v", h[0])
	}
	if h[2].Score > 1e-9 || h[2].Hot {
		t.Fatalf("bottom pool: %+v", h[2])
	}
	// middle: percentile 0.5 on every signal -> 50, not hot
	if h[1].Score < 49.999 || h[1].Score > 50.001 || h[1].Hot {
		t.Fatalf("middle pool: %+v", h[1])
	}
	if a := h[0].Signals.Acceleration; a != 3 {
		t.Fatalf("acceleration %v", a)
	}
	// Ties share a rank.
	h = HeatScores([]HeatInput{{}, {}}, DefaultHeatWeights())
	if h[0].Score != h[1].Score {
		t.Fatal("ties")
	}
}
