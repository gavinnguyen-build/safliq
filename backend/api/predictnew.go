package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/gagliardetto/solana-go"

	"safliq/backend/market"
)

// New-token Predict endpoints (decisions.md 2026-12-14).

// NewTokenCandidates proposes young, unblocked tokens from the latest
// Explore scan, by pool 24h volume, for the keeper's hourly pick.
func (s *Server) NewTokenCandidates() []string {
	sc, err := s.current()
	if err != nil {
		return nil
	}
	type c struct {
		mint string
		vol  float64
	}
	best := map[string]float64{}
	for _, e := range sc.Entries {
		v := e.View
		if v == nil || v.NotDLMM || v.Blocked() || v.Replay || v.AgeHours > 7*24 {
			continue
		}
		vol := v.Pool.VolumeUSD.H24.V
		if vol > best[v.TokenMint] {
			best[v.TokenMint] = vol
		}
	}
	var xs []c
	for m, v := range best {
		xs = append(xs, c{m, v})
	}
	sort.Slice(xs, func(i, j int) bool { return xs[i].vol > xs[j].vol })
	var out []string
	for i, x := range xs {
		if i >= 15 {
			break
		}
		out = append(out, x.mint)
	}
	return out
}

// resolveToken turns a mint or a symbol into a mint. Symbols are looked up
// in the Explore scan (highest-volume pool wins).
func (s *Server) resolveToken(q string) (string, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", errors.New("give a token symbol or mint address")
	}
	if _, err := solana.PublicKeyFromBase58(q); err == nil && len(q) >= 32 {
		return q, nil
	}
	sc, err := s.current()
	if err != nil {
		return "", err
	}
	sym := strings.TrimPrefix(strings.ToUpper(q), "$")
	mint, vol := "", -1.0
	for _, e := range sc.Entries {
		if e.View == nil || !strings.EqualFold(e.View.Symbol, sym) {
			continue
		}
		if v := e.View.Pool.VolumeUSD.H24.V; v > vol {
			mint, vol = e.View.TokenMint, v
		}
	}
	if mint == "" {
		return "", errors.New(q + " is not in the current Meteora scan: paste its mint address")
	}
	return mint, nil
}

// GET /api/predict/check?q=<symbol or mint>
func (s *Server) predictCheck(w http.ResponseWriter, r *http.Request) {
	if !s.needKeeper(w) {
		return
	}
	mint, err := s.resolveToken(r.URL.Query().Get("q"))
	if err != nil {
		httpError(w, err, http.StatusNotFound)
		return
	}
	k := s.V3.Keeper
	for _, m := range k.NewTokens() {
		if m.Mint == mint {
			writeJSON(w, map[string]any{"check": m.Check, "in_play": true, "symbol": m.Symbol})
			return
		}
	}
	c, err := s.Deps.CheckNewToken(r.Context(), mint)
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	free := len(k.NewTokens()) < market.NewTokenMaxConcurrent
	writeJSON(w, map[string]any{"check": c, "in_play": false, "slot_free": free})
}

// POST /api/predict/add {"mint": "..."}: re-checks and adds the token.
func (s *Server) predictAdd(w http.ResponseWriter, r *http.Request) {
	if !s.needKeeper(w) {
		return
	}
	var req struct {
		Mint string `json:"mint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if _, err := solana.PublicKeyFromBase58(req.Mint); err != nil {
		httpError(w, errors.New("mint must be a base58 public key"), http.StatusBadRequest)
		return
	}
	c, added, err := s.V3.Keeper.AddNewToken(r.Context(), req.Mint, "user")
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]any{"check": c, "added": added})
}
