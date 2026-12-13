package pricing

import (
	"errors"
	"math/big"
)

// PredictSplit settles a parimutuel round (SPEC 6A, CLAUDE.md invariant 2).
// losing is the total stake on losing ranges; winning are the winning bets.
// Each winner gets stake + floor(8 · L · stake / (10 · W)); the vault's rake
// is L minus the winners' shares (20% plus rounding dust). With no winning
// stake every bet is refunded and the rake is 0 (the caller refunds).
func PredictSplit(losing uint64, winning []uint64) ([]uint64, uint64, error) {
	var w uint64
	for _, s := range winning {
		if w+s < w {
			return nil, 0, errors.New("winning stake overflow")
		}
		w += s
	}
	if w == 0 {
		return nil, 0, errors.New("no winning stake: refund every bet")
	}
	out := make([]uint64, len(winning))
	var shared uint64
	den := new(big.Int).SetUint64(w)
	den.Mul(den, big.NewInt(10))
	for i, s := range winning {
		num := new(big.Int).Mul(new(big.Int).SetUint64(losing), new(big.Int).SetUint64(s))
		num.Mul(num, big.NewInt(8))
		share := num.Quo(num, den).Uint64()
		shared += share
		out[i] = s + share
	}
	return out, losing - shared, nil
}
