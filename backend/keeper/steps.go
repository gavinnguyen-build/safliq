package keeper

import "safliq/backend/onchain"

// What the keeper sends for a cover or a round on one tick. Pure functions,
// so settlement idempotency and retries can be tested without a chain.
type step uint8

const (
	stepNone          step = iota
	stepPostAndSettle      // compute and post the price, then settle
	stepSettle             // price already on chain (or void): settle only
)

// SettleLag is how long after expiry or close the keeper waits, so the last
// minute candles are indexed (SPEC 9).
const SettleLag = 90

// coverStep: an Active cover past expiry + lag gets its settlement price
// posted once (the SettlementPrice PDA is write-once) and is then settled.
// A retry after a failed settle_cover finds the price posted and only
// settles; a settled cover (any status but Active) gets nothing.
func coverStep(c onchain.Cover, now int64, pricePosted bool) step {
	if c.Status != onchain.StatusActive || now < c.ExpiryTS+SettleLag {
		return stepNone
	}
	if pricePosted {
		return stepSettle
	}
	return stepPostAndSettle
}

// roundStep: an Open round past close + lag gets its price posted, then is
// settled; with no price within the hour it settles as Void (refunds).
func roundStep(r onchain.Round, now int64) step {
	if r.Status != onchain.RoundOpen || now < r.CloseTS+SettleLag {
		return stepNone
	}
	if r.PricePostedAt != 0 || now >= r.CloseTS+VoidAfter {
		return stepSettle
	}
	return stepPostAndSettle
}

// VoidAfter: a round with no posted price an hour after close is void (SPEC 6A).
const VoidAfter = 3600
