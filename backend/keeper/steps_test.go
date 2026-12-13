package keeper

import (
	"testing"

	"safliq/backend/onchain"
)

func TestCoverStepIdempotent(t *testing.T) {
	c := onchain.Cover{Status: onchain.StatusActive, ExpiryTS: 1000}
	if s := coverStep(c, 1000+SettleLag-1, false); s != stepNone {
		t.Fatalf("before the lag: %v", s)
	}
	if s := coverStep(c, 1000+SettleLag, false); s != stepPostAndSettle {
		t.Fatalf("first tick: %v", s)
	}
	// post_settlement_price landed, settle_cover failed to send: the retry
	// must not post again (the PDA is write-once) and must settle.
	if s := coverStep(c, 1200, true); s != stepSettle {
		t.Fatalf("retry after failed settle: %v", s)
	}
	// Settled: nothing more, whatever the outcome.
	for _, st := range []uint8{onchain.StatusPaid, onchain.StatusExpired, onchain.StatusVoid} {
		c.Status = st
		if s := coverStep(c, 5000, true); s != stepNone {
			t.Fatalf("status %d: %v", st, s)
		}
	}
}

func TestRoundStepIdempotentAndVoid(t *testing.T) {
	r := onchain.Round{Status: onchain.RoundOpen, CloseTS: 1000}
	if s := roundStep(r, 1000); s != stepNone {
		t.Fatalf("at close: %v", s)
	}
	if s := roundStep(r, 1000+SettleLag); s != stepPostAndSettle {
		t.Fatalf("first tick: %v", s)
	}
	r.PricePostedAt = 1100 // posted, settle_round failed to send
	if s := roundStep(r, 1200); s != stepSettle {
		t.Fatalf("retry: %v", s)
	}
	r.PricePostedAt = 0 // no price for an hour: settle as void
	if s := roundStep(r, 1000+VoidAfter); s != stepSettle {
		t.Fatalf("void: %v", s)
	}
	for _, st := range []uint8{onchain.RoundSettled, onchain.RoundNoWinner, onchain.RoundVoid} {
		r.Status = st
		if s := roundStep(r, 9000); s != stepNone {
			t.Fatalf("status %d: %v", st, s)
		}
	}
}
