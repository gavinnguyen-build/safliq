package keeper

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"safliq/backend/market"
)

// New-token Predict (decisions.md 2026-12-14): at most
// market.NewTokenMaxConcurrent young tokens have rounds at a time, chosen
// every hour from the Explore scan by 24h volume, plus tokens a user checked
// and added. Each is re-checked (hard blocks and floor) at every round open
// and dropped when it fails.

// NewToken is one token in the new-token Predict set.
type NewToken struct {
	Mint    string            `json:"mint"`
	Symbol  string            `json:"symbol"`
	AddedAt time.Time         `json:"added_at"`
	AddedBy string            `json:"added_by"` // "scan" or "user"
	Check   market.TokenCheck `json:"check"`
}

const newTokenRefresh = time.Hour

// NewTokens returns the current set, by 24h volume.
func (k *Keeper) NewTokens() []NewToken {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []NewToken
	for _, t := range k.newTokens {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return vol(out[i].Check) > vol(out[j].Check) })
	return out
}

func vol(c market.TokenCheck) float64 {
	if c.Vol24USD == nil {
		return 0
	}
	return c.Vol24USD.Value
}

func (k *Keeper) dropNewToken(mint string, reasons []string) {
	k.mu.Lock()
	t := k.newTokens[mint]
	delete(k.newTokens, mint)
	k.mu.Unlock()
	if t != nil {
		k.Log.Info("predict: new token dropped", "token", t.Symbol, "reasons", strings.Join(reasons, "; "))
	}
}

// symbolFor keeps symbols unique across core and new tokens.
func (k *Keeper) symbolFor(mint, sym string) string {
	sym = strings.TrimSpace(sym)
	if sym == "" {
		sym = mint[:4]
	}
	taken := map[string]bool{}
	for _, m := range k.Dep.Markets {
		if m.MainnetMint != mint {
			taken[strings.ToUpper(m.Mirrors)] = true
		}
	}
	for _, t := range k.newTokens {
		if t.Mint != mint {
			taken[strings.ToUpper(t.Symbol)] = true
		}
	}
	if taken[strings.ToUpper(sym)] {
		return sym + "·" + mint[:4]
	}
	return sym
}

// AddNewToken checks a mint and, when it passes and a slot is free, adds it
// to the set. It returns the check either way.
func (k *Keeper) AddNewToken(ctx context.Context, mint, by string) (market.TokenCheck, bool, error) {
	for _, m := range k.predictTokens() {
		if m.MainnetMint == mint {
			return market.TokenCheck{Mint: mint, Symbol: m.Mirrors, Eligible: true}, true, nil
		}
	}
	c, err := k.Deps.CheckNewToken(ctx, mint)
	if err != nil || !c.Eligible {
		return c, false, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if t := k.newTokens[mint]; t != nil {
		t.Check = c
		return c, true, nil
	}
	if len(k.newTokens) >= market.NewTokenMaxConcurrent {
		c.Reasons = append(c.Reasons, fmt.Sprintf("all %d new-token slots are in use", market.NewTokenMaxConcurrent))
		return c, false, nil
	}
	k.newTokens[mint] = &NewToken{Mint: mint, Symbol: k.symbolFor(mint, c.Symbol), AddedAt: time.Now().UTC(), AddedBy: by, Check: c}
	k.Log.Info("predict: new token added", "token", c.Symbol, "by", by)
	return c, true, nil
}

// refreshNewTokens re-checks the set and fills free slots from the scan's
// candidates, once an hour.
func (k *Keeper) refreshNewTokens(ctx context.Context) error {
	if k.NewTokenCandidates == nil || time.Since(k.lastNewScan) < newTokenRefresh {
		return nil
	}
	cands := k.NewTokenCandidates()
	if len(cands) == 0 {
		return nil // first scan not done yet
	}
	k.lastNewScan = time.Now()
	for _, t := range k.NewTokens() {
		c, err := k.Deps.CheckNewToken(ctx, t.Mint)
		if err != nil {
			k.Log.Warn("predict: new token re-check", "token", t.Symbol, "err", err)
			continue
		}
		if !c.Eligible {
			k.dropNewToken(t.Mint, c.Reasons)
			continue
		}
		k.mu.Lock()
		if x := k.newTokens[t.Mint]; x != nil {
			x.Check = c
		}
		k.mu.Unlock()
	}
	type pass struct {
		mint string
		c    market.TokenCheck
	}
	var ok []pass
	for _, m := range cands {
		k.mu.Lock()
		_, have := k.newTokens[m]
		k.mu.Unlock()
		if have {
			continue
		}
		c, err := k.Deps.CheckNewToken(ctx, m)
		if err != nil {
			k.Log.Warn("predict: candidate check", "mint", m, "err", err)
			continue
		}
		if c.Eligible {
			ok = append(ok, pass{m, c})
		}
	}
	sort.Slice(ok, func(i, j int) bool { return vol(ok[i].c) > vol(ok[j].c) })
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, p := range ok {
		if len(k.newTokens) >= market.NewTokenMaxConcurrent {
			break
		}
		k.newTokens[p.mint] = &NewToken{Mint: p.mint, Symbol: k.symbolFor(p.mint, p.c.Symbol), AddedAt: time.Now().UTC(), AddedBy: "scan", Check: p.c}
		k.Log.Info("predict: new token added", "token", p.c.Symbol, "by", "scan")
	}
	return nil
}
