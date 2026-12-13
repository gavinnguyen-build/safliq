package market

import (
	"testing"

	"safliq/backend/coingecko"
)

func TestRefPoolsRejectsFakePairs(t *testing.T) {
	sol, usdc, fake, x := "So11111111111111111111111111111111111111112", "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v", "FAKE", "XMINT"
	pool := func(addr, base, quote string, res float64) coingecko.Pool {
		return coingecko.Pool{Address: addr, BaseTokenID: "solana_" + base, QuoteTokenID: "solana_" + quote, ReserveUSD: coingecko.Num{V: res, Valid: true}}
	}
	ps := []coingecko.Pool{pool("monero", fake, sol, 1.7e9), pool("solusdc", sol, usdc, 14e6), pool("xsol", x, sol, 3e5), pool("solusdc2", sol, usdc, 4e6)}
	got := RefPools(ps, sol, 2)
	if len(got) != 2 || got[0].Address != "solusdc" || got[1].Address != "solusdc2" {
		t.Fatalf("SOL refs: %+v", got)
	}
	if got := RefPools(ps, x, 2); len(got) != 1 || got[0].Address != "xsol" {
		t.Fatalf("X refs: %+v", got)
	}
}
