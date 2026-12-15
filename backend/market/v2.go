package market

import (
	"encoding/json"
	"fmt"
	"os"

	"safliq/backend/pricing"
)

// Status labels for v3 (SPEC 4.1, 6.1, 6.3).
const (
	StatusPaused = "Cover paused"
	StatusReplay = "Replay demo"
	// ReplayTenorSec is the program's REPLAY_TENOR (SPEC 12).
	ReplayTenorSec = 600
)

// TierDecision is the validated outcome for one tier (SPEC 6.8), read from
// the calibration file written by cmd/validate.
type TierDecision struct {
	Tenor      string  `json:"tenor"`
	TenorSec   int64   `json:"tenor_sec"`
	TestPools  int     `json:"test_pools"`
	LossRatio  float64 `json:"loss_ratio"`
	CapUSD     float64 `json:"coverage_cap_usd"`
	Experiment bool    `json:"experimental,omitempty"`
}

// Decisions maps tier name to its decision.
type Decisions map[string]TierDecision

// LoadDecisions reads tenor_by_tier from a calibration file. The file's
// "experimental" flag (no tier passed) caps every tier at $100.
func LoadDecisions(path string) (Decisions, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	var doc struct {
		Experimental bool      `json:"experimental"`
		Tenors       Decisions `json:"tenor_by_tier"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	return doc.Tenors, doc.Experimental, nil
}

// Eval is the v3 evaluation of one pool for a plan request.
type Eval struct {
	Status   string        `json:"status"`
	Reasons  []string      `json:"reasons,omitempty"`
	Tier     string        `json:"tier,omitempty"`
	Tenor    string        `json:"tenor,omitempty"`
	TenorSec int64         `json:"tenor_sec,omitempty"`
	CapUSD   float64       `json:"coverage_cap_usd,omitempty"`
	Paused   string        `json:"cover_paused,omitempty"`
	Warnings []string      `json:"warnings,omitempty"`
	Plan     *pricing.Plan `json:"plan,omitempty"`
}

// Evaluate applies blocks, eligibility, tier, the validated tenor, Cover
// paused and the live plan to a built View. LP stays open for every pool
// that is not blocked; only cover is gated (SPEC 6.1).
func (d *Deps) Evaluate(v *View, cm *pricing.CoverModel, dec Decisions, c, amount, holdDays, rakeUSD float64) Eval {
	p := d.Params
	if v.Blocked() {
		e := Eval{Status: StatusBlocked}
		for _, b := range v.Blocks {
			e.Reasons = append(e.Reasons, b.Reason)
		}
		return e
	}
	if len(v.Errors) > 0 {
		return Eval{Status: StatusError, Reasons: v.Errors}
	}
	m := v.Market
	e := Eval{}
	// Warnings (SPEC 6.1/6.3): flags show on the card, no price effect.
	flags := false
	if m.MintAuthority {
		e.Warnings = append(e.Warnings, "mint authority set")
		flags = true
	}
	if m.Top10Pct == nil || *m.Top10Pct > 50 {
		e.Warnings = append(e.Warnings, "top 10 holders over 50% (or unknown)")
		flags = true
	}
	var netSell *float64
	if m.NetBuy1hUSD != nil {
		x := -*m.NetBuy1hUSD
		netSell = &x
		if x > 0 {
			flags = true
			e.Warnings = append(e.Warnings, "1h net selling")
		}
	}
	tvl := m.TVLUSD
	tier := pricing.Tier(pricing.TierInput{AgeHours: v.AgeHours, Core: v.Core, TVLUSD: &tvl, Flags: flags})
	e.Tier = pricing.TierNames[tier]
	td, ok := dec[e.Tier]
	if ok && td.TenorSec > 0 {
		e.Tenor, e.TenorSec, e.CapUSD = td.Tenor, td.TenorSec, td.CapUSD
	}
	priceTenor := int64(0)
	if v.Replay {
		// SPEC 12: the 10-minute demo term, on the replay market only, priced
		// with the 1h model; coverage capped at $100.
		e.Tenor, e.TenorSec, e.CapUSD, priceTenor = "10m (replay demo)", ReplayTenorSec, 100, 3600
	}
	if m.P0 <= 0 {
		e.Status = StatusUnavailable
		e.Reasons = append(e.Reasons, v.Ineligible...)
		if len(e.Reasons) == 0 {
			e.Reasons = []string{"no recent price"}
		}
		return e
	}
	// Features now, from the pool's own minute series.
	end := v.Series.End() + 60
	f, fok := pricing.FeaturesAt(v.Series, end, v.Pool.PoolCreatedAt.Unix())
	tenor := e.TenorSec
	coverOK := len(v.Ineligible) == 0 && tenor > 0 && fok
	var tvlp *float64
	if !v.Replay {
		tvlp = &tvl // the replayed time has no TVL: only the price-drop pause applies
	}
	if paused, why := pricing.Paused(p, f.Drop1h, netSell, tvlp); paused {
		e.Paused = why
		coverOK = false
	}
	var inRange float64
	if tenor > 0 {
		ws := v.OwnWindows(p, float64(tenor)/3600)
		for _, w := range ws {
			inRange += w.InRange
		}
		if len(ws) > 0 {
			inRange /= float64(len(ws))
		}
	} else {
		ws := v.OwnWindows(p, 1)
		for _, w := range ws {
			inRange += w.InRange
		}
		if len(ws) > 0 {
			inRange /= float64(len(ws))
		}
	}
	cc := c
	if !coverOK {
		cc = 0
	}
	pl, err := pricing.LivePlan(p, cm, pricing.PlanInput{Market: m, AmountUSD: amount, C: cc, TenorSec: tenor, HoldDays: holdDays, Features: f, InRange: inRange, Now: end, RakeUSD: rakeUSD, PriceTenorSec: priceTenor, Replay: v.Replay})
	if err != nil {
		return Eval{Status: StatusError, Reasons: []string{err.Error()}, Tier: e.Tier}
	}
	e.Plan = &pl
	switch {
	case len(v.Ineligible) > 0:
		e.Status, e.Reasons = StatusUnavailable, v.Ineligible
	case tenor == 0:
		e.Status, e.Reasons = StatusUnavailable, []string{fmt.Sprintf("no validated cover tenor for the %s tier (SPEC 6.8)", e.Tier)}
	case e.Paused != "":
		e.Status, e.Reasons = StatusPaused, []string{e.Paused}
	case !fok:
		e.Status, e.Reasons = StatusUnavailable, []string{"fewer than 60 minute returns in the last 24h"}
	case c == 0 && !v.Replay:
		// The user turned cover off: the pool can still be covered, so the
		// status follows the LP-only APR instead of "Cover unavailable"
		// (which made the Plan page lock its cover switch).
		if pl.NetAPR > 0 {
			e.Status = StatusProtectable
		} else {
			e.Status = StatusNotWorth
		}
	case pl.Cover == nil:
		e.Status, e.Reasons = StatusUnavailable, []string{pl.Why}
	case v.Replay:
		e.Status = StatusReplay
	case pl.NetAPR > 0:
		e.Status = StatusProtectable
	default:
		e.Status = StatusNotWorth
	}
	return e
}
