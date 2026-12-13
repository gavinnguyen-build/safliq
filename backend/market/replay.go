package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"safliq/backend/coingecko"
	"safliq/backend/pricing"
)

// ReplayWindow is the recorded window of the one replay market (SPEC 12):
// real CoinGecko minute candles of a mainnet pool that crashed. It is stored
// in the repo (data/replay.json) so anyone can check it against CoinGecko.
type ReplayWindow struct {
	Pool   string `json:"pool"`
	Name   string `json:"name"`
	Mint   string `json:"mint"`
	Side   string `json:"side"` // "base" or "quote": the token's side in the pool
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Source string `json:"source"`
	Note   string `json:"note"`
}

// Replay plays a window back in real time from StartedAt. Every price it
// gives (entry, live, settlement) comes from the recorded candles through
// the same TWAP rules as live markets; no price is edited.
type Replay struct {
	W       ReplayWindow
	Candles []pricing.Candle
	Prov    coingecko.Provenance

	mu        sync.Mutex
	startedAt int64
	statePath string
}

// LoadReplay reads the window and fetches its candles through the cached
// CoinGecko client (closed minutes are cached forever).
func (d *Deps) LoadReplay(ctx context.Context, path, statePath string) (*Replay, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var w ReplayWindow
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cs, prov, err := d.CG.MinuteCandles(ctx, w.Pool, w.Side, w.Start, w.End)
	if err != nil {
		return nil, fmt.Errorf("replay candles: %w", err)
	}
	if len(cs) == 0 {
		return nil, errors.New("replay window has no candles")
	}
	r := &Replay{W: w, Candles: toPricing(cs), Prov: prov, statePath: statePath}
	if sb, err := os.ReadFile(statePath); err == nil {
		var st struct {
			StartedAt int64 `json:"started_at"`
		}
		if json.Unmarshal(sb, &st) == nil {
			r.startedAt = st.StartedAt
		}
	}
	return r, nil
}

// Start (re)starts the playback at wall time now.
func (r *Replay) Start(now int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.startedAt = now / 60 * 60
	b, _ := json.Marshal(map[string]int64{"started_at": r.startedAt})
	_ = os.WriteFile(r.statePath, b, 0o644)
}

func (r *Replay) StartedAt() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startedAt
}

// Lead is how much recorded history plays before the wall-clock start, so
// TWAPs and features exist from the first second (the first hour of the
// window is history at playback start).
const ReplayLead = 3600

// offset maps recorded time to wall time: wall = data + offset.
func (r *Replay) offset() (int64, bool) {
	s := r.StartedAt()
	if s == 0 {
		return 0, false
	}
	return s - (r.W.Start + ReplayLead), true
}

// Series is the replayed series as of wall time now: recorded candles up to
// the replay position, shifted to wall time.
func (r *Replay) Series(now int64) (pricing.Series, error) {
	off, ok := r.offset()
	if !ok {
		return pricing.Series{}, errors.New("replay not started (POST /api/demo/replay)")
	}
	cut := now - off
	if cut > r.W.End {
		return pricing.Series{}, errors.New("replay window finished: restart it")
	}
	var cs []pricing.Candle
	for _, c := range r.Candles {
		if c.TS+60 <= cut {
			c.TS += off
			cs = append(cs, c)
		}
	}
	return pricing.NewSeries(cs, r.W.Start+off, now/60*60), nil
}

// Settle applies the cover settlement rule to the replayed series at a wall
// expiry: dead when the pool did not trade in the 60 minutes before, else
// the 15-minute TWAP ending at expiry.
func (r *Replay) Settle(expiry int64, p pricing.Params) (Settlement, error) {
	s, err := r.Series(expiry + 60)
	if err != nil {
		return Settlement{}, err
	}
	off, _ := r.offset()
	st := Settlement{At: expiry, Minutes: p.TWAPMinutes, AsOf: time.Now().UTC(), Sources: []string{r.W.Pool + " (replay)"}}
	src := fmt.Sprintf("REPLAY %s %s, recorded %s to %s", r.W.Pool, r.Prov.Source,
		time.Unix(expiry-off-int64(p.TWAPMinutes)*60, 0).UTC().Format(time.RFC3339), time.Unix(expiry-off, 0).UTC().Format(time.RFC3339))
	if !s.TradedIn(expiry-p.DeadNoPriceSec, expiry) {
		st.Dead, st.Source, st.Evidence = true, src, "no trade in the 60 minutes before expiry (replayed)"
		return st, nil
	}
	px, ok := s.TWAP(expiry, p.TWAPMinutes)
	if !ok {
		return st, errors.New("no 15-minute TWAP in the replay at expiry")
	}
	st.Price, st.Source, st.Evidence = px, src, "15-minute TWAP of the replayed minute candles"
	return st, nil
}

// Offset maps recorded time to wall time (wall = data + offset).
func (r *Replay) Offset() (int64, bool) { return r.offset() }

// View turns a live View of the replay pool (fetched for the hard blocks,
// which always apply) into the replayed market at wall time now: series,
// P0 and the pool's age come from the recording; live market numbers are
// dropped (they describe the pool today, not at the replayed time).
func (r *Replay) View(v *View, now int64) error {
	for _, e := range v.Errors {
		if len(e) >= 10 && (e[:10] == "token info" || (len(e) >= 12 && e[:12] == "mint account")) {
			return errors.New(e) // the hard blocks could not be checked
		}
	}
	s, err := r.Series(now)
	if err != nil {
		return err
	}
	off, _ := r.offset()
	end := s.End() + 60
	p0, ok := s.TWAP(end, 15)
	if !ok {
		return errors.New("no 15-minute TWAP in the replay yet")
	}
	v.Replay = true
	v.Series = s
	v.SeriesProv = coingecko.Provenance{Source: "REPLAY " + r.Prov.Source, AsOf: time.Now().UTC()}
	v.Pool.PoolCreatedAt = v.Pool.PoolCreatedAt.Add(time.Duration(off) * time.Second)
	v.AgeHours = float64(end-v.Pool.PoolCreatedAt.Unix()) / 3600
	v.Errors, v.Ineligible = nil, nil
	fee := 0.0
	if v.Pair != nil {
		fee = v.Pair.BaseFee()
	}
	v.Market = pricing.Market{P0: p0, FeeRate: fee}
	if v.Mint != nil {
		v.Market.MintAuthority = v.Mint.HasMintAuthority()
	}
	v.Numbers = map[string]Sourced{"p0_twap15": {Value: p0, Source: v.SeriesProv.Source, AsOf: v.SeriesProv.AsOf}}
	return nil
}

// Info is what the UI banner shows.
func (r *Replay) Info() map[string]any {
	off, ok := r.offset()
	out := map[string]any{"pool": r.W.Pool, "name": r.W.Name, "start": time.Unix(r.W.Start, 0).UTC(), "end": time.Unix(r.W.End, 0).UTC(),
		"source": r.Prov.Source, "note": r.W.Note, "started": ok}
	if ok {
		out["started_at"] = time.Unix(r.StartedAt(), 0).UTC()
		out["replay_now"] = time.Unix(time.Now().Unix()-off, 0).UTC()
		out["ends_at"] = time.Unix(r.W.End+off, 0).UTC()
	}
	return out
}

// TokenSideOf exposes the token side of a pool for tools.
func TokenSideOf(p coingecko.Pool) (string, string) { return tokenSide(p) }

// ToPricing converts CoinGecko candles for tools.
func ToPricing(cs []coingecko.Candle) []pricing.Candle { return toPricing(cs) }
