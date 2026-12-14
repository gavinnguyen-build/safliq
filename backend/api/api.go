// Package api serves the Explore data (SPEC 4.1, 6.10, 9): the scanned pool
// list with quotes, heat and the provenance of every number.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"safliq/backend/chain"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

// PerPage is the Explore page size (24 cards).
const PerPage = 24

// Server holds the latest scan and refreshes it.
type Server struct {
	Deps            *market.Deps
	Sample          *market.Sample
	Options         market.ScanOptions
	Refresh         time.Duration // Explore universe: 5 min (SPEC 7)
	Usage           *Usage
	CalibrationPath string
	Log             *slog.Logger
	V3              *V3

	mu      sync.RWMutex
	scan    *market.Scan
	scanErr error
}

// track records CoinGecko usage and warns when the projected monthly use
// passes MonthlyWarn.
func (s *Server) track() {
	if s.Usage == nil {
		return
	}
	total, _ := s.Deps.CG.Stats()
	s.Usage.Add(total, time.Now())
	if p := s.Usage.Project(time.Now()); p.OverWarn {
		s.Log.Warn("coingecko usage projected over monthly limit", "today", p.Today, "projected_monthly", int64(p.Monthly), "warn_at", MonthlyWarn)
	}
}

// Run scans now, then every Refresh until ctx ends.
func (s *Server) Run(ctx context.Context) {
	for {
		sc, err := s.Deps.RunScan(ctx, s.Sample, s.Options, func() int64 { return chain.Calls.Load() })
		if err == nil && s.V3 != nil {
			rake, _ := s.rakeUSD(ctx)
			for _, e := range sc.Entries {
				if e.View != nil && !e.View.NotDLMM {
					ev := s.Deps.Evaluate(e.View, s.V3.Model, s.V3.Decisions, 0.30, s.Options.AmountUSD, s.Options.HoldDays, rake)
					e.Eval = &ev
					e.Status = ev.Status
					e.Reasons = ev.Reasons
				}
			}
			// Explore order: net APR after cover at c = 30% (SPEC 4.1).
			sort.SliceStable(sc.Entries, func(i, j int) bool { return netAPR(sc.Entries[i]) > netAPR(sc.Entries[j]) })
		}
		s.mu.Lock()
		if err != nil {
			s.scanErr = err // keep serving the last good scan, and say so
		} else {
			s.scan, s.scanErr = sc, nil
		}
		s.mu.Unlock()
		if err != nil {
			s.Log.Error("scan", "err", err)
		} else {
			s.Log.Info("scan", "pools", len(sc.Entries), "coingecko_calls", sc.Calls, "cache_hits", sc.CacheHits, "rpc_calls", sc.RPCCalls, "wall", sc.Wall.Round(time.Millisecond))
		}
		s.track()
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Refresh):
		}
	}
}

func netAPR(e *market.Entry) float64 {
	if e.Eval == nil || e.Eval.Plan == nil {
		return math.Inf(-1)
	}
	return e.Eval.Plan.NetAPR
}

func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/quote/{addr}", s.quote)
	mux.HandleFunc("GET /api/pools", s.pools)
	mux.HandleFunc("GET /api/pools/{addr}", s.pool)
	mux.HandleFunc("GET /api/calibration", s.calibration)
	mux.HandleFunc("GET /api/scan", s.scanInfo)
}

// Num is a number with its provenance (CLAUDE.md invariant 5).
type Num struct {
	Value  float64   `json:"value"`
	Source string    `json:"source"`
	AsOf   time.Time `json:"as_of"`
}

// Card is one Explore card.
type Card struct {
	Address    string          `json:"address"`
	Name       string          `json:"name"`
	Token      string          `json:"token"`
	TokenMint  string          `json:"token_mint"`
	Status     string          `json:"status"`
	Reasons    []string        `json:"reasons,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"` // rug flags (R = 0 when unobservable historically)
	AgeHours   Num             `json:"age_hours"`
	TVL        *Num            `json:"tvl_usd,omitempty"`
	Volume24h  *Num            `json:"volume_24h_usd,omitempty"`
	FeeRate    *Num            `json:"fee_rate,omitempty"`
	FeeAPR     *Num            `json:"fee_apr,omitempty"`
	NetAPR     map[string]*Num `json:"net_apr_after_cover,omitempty"`   // by X percent
	EarnPerDay *Num            `json:"earn_per_day_1000_x30,omitempty"` // what $1,000 earns per day after cover at X = 30%
	Tier       string          `json:"tier,omitempty"`
	Tenor      string          `json:"cover_tenor,omitempty"`
	CapUSD     float64         `json:"coverage_cap_usd,omitempty"`
	Paused     string          `json:"cover_paused,omitempty"`
	Devnet     bool            `json:"devnet_enabled"`
	Heat       float64         `json:"heat"`
	Hot        bool            `json:"hot"`
	Sparkline  []float64       `json:"sparkline_24h,omitempty"`
	SparkSrc   *Num            `json:"sparkline_source,omitempty"`
}

type quoteNote struct {
	Source string    `json:"source"`
	AsOf   time.Time `json:"as_of"`
}

func (s *Server) current() (*market.Scan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.scan == nil {
		if s.scanErr != nil {
			return nil, s.scanErr
		}
		return nil, errors.New("first scan still running")
	}
	return s.scan, nil
}

func (s *Server) pools(w http.ResponseWriter, r *http.Request) {
	sc, err := s.current()
	if err != nil {
		httpError(w, err, http.StatusServiceUnavailable)
		return
	}
	tab := strings.ToLower(r.URL.Query().Get("tab"))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	var list []*market.Entry
	for _, e := range sc.Entries {
		if q != "" && !strings.Contains(strings.ToLower(e.View.Pool.Name+" "+e.View.Symbol+" "+e.View.Pool.Address), q) {
			continue
		}
		switch tab {
		case "", "all":
		case "protectable":
			if e.Status != market.StatusProtectable {
				continue
			}
		case "notworth":
			if e.Status != market.StatusNotWorth {
				continue
			}
		case "blocked":
			if e.Status != market.StatusBlocked {
				continue
			}
		case "devnet":
			if s.V3 == nil {
				continue
			}
			if _, _, ok := s.V3.devnetMarket(e.View.Pool.Address); !ok {
				continue
			}
		case "hot":
			// Every pool meeting the Hot rule, whatever its status (SPEC 6.10).
			if !e.Heat.Hot {
				continue
			}
		default:
			httpError(w, fmt.Errorf("unknown tab %q", tab), http.StatusBadRequest)
			return
		}
		list = append(list, e)
	}
	if tab == "hot" {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Heat.Score > list[j].Heat.Score })
	} // otherwise the scan order: net APR after cover at X = 30%
	total := len(list)
	from, n := (page-1)*PerPage, PerPage
	// offset/limit (Explore: 60 first, then 21 per "Load more"), capped at 60.
	if o, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && o >= 0 {
		from = o
	}
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 {
		n = min(l, 60)
	}
	if from > total {
		from = total
	}
	to := min(from+n, total)
	cards := make([]Card, 0, to-from)
	for _, e := range list[from:to] {
		cards = append(cards, s.card(r.Context(), e))
	}
	counts := map[string]int{}
	hot := 0
	for _, e := range sc.Entries {
		counts[e.Status]++
		if e.Heat.Hot {
			hot++
		}
	}
	counts["Hot"] = hot
	writeJSON(w, map[string]any{
		"pools": cards, "total": total, "page": page, "per_page": PerPage, "counts": counts,
		"scanned_at": sc.At, "assumptions": map[string]any{"amount_usd": s.Options.AmountUSD, "term_hours": s.Options.TermHours, "hold_days": s.Options.HoldDays},
		"stale_error": s.staleErr(),
	})
}

func (s *Server) staleErr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.scanErr != nil {
		return "latest refresh failed, showing the previous scan: " + s.scanErr.Error()
	}
	return ""
}

func (s *Server) card(ctx context.Context, e *market.Entry) Card {
	v := e.View
	c := Card{Address: v.Pool.Address, Name: v.Pool.Name, Token: v.Symbol, TokenMint: v.TokenMint, Status: e.Status, Reasons: e.Reasons,
		Heat: e.Heat.Score, Hot: e.Heat.Hot, AgeHours: Num{v.AgeHours, v.Pool.Prov.Source, v.Pool.Prov.AsOf}}
	num := func(k string) *Num {
		if n, ok := v.Numbers[k]; ok {
			return &Num{n.Value, n.Source, n.AsOf}
		}
		return nil
	}
	c.TVL, c.Volume24h, c.FeeRate = num("tvl_usd"), num("volume_24h_usd"), num("fee_rate")
	if c.TVL == nil && v.Pool.ReserveUSD.Valid {
		c.TVL = &Num{v.Pool.ReserveUSD.V, v.Pool.Prov.Source, v.Pool.Prov.AsOf}
	}
	if c.Volume24h == nil && v.Pool.VolumeUSD.H24.Valid {
		c.Volume24h = &Num{v.Pool.VolumeUSD.H24.V, v.Pool.Prov.Source, v.Pool.Prov.AsOf}
	}
	if len(e.Quotes) > 0 {
		// Quotes are derived numbers: their source is the pricing model over
		// the CoinGecko and RPC inputs listed on the pool detail.
		src := "safliq pricing (SPEC 6) over " + v.SeriesProv.Source
		at := v.SeriesProv.AsOf
		c.NetAPR = map[string]*Num{}
		for x, q := range e.Quotes {
			c.NetAPR[x] = &Num{q.NetAPR, src, at}
			if c.FeeAPR == nil {
				c.FeeAPR = &Num{q.FeeAPR, src, at}
			}
		}
		if q := e.Quotes["30"]; q != nil {
			c.EarnPerDay = &Num{q.NetAPR * s.Options.AmountUSD / 365, src, at}
			c.Warnings = q.RugFlags
		}
	}
	if ev := e.Eval; ev != nil {
		c.Status, c.Reasons, c.Tier, c.Tenor, c.CapUSD, c.Paused, c.Warnings = ev.Status, ev.Reasons, ev.Tier, ev.Tenor, ev.CapUSD, ev.Paused, ev.Warnings
		c.NetAPR, c.EarnPerDay = nil, nil
		if pl := ev.Plan; pl != nil {
			src := "safliq pricing v2 (SPEC 6) over " + v.SeriesProv.Source
			at := v.SeriesProv.AsOf
			c.FeeAPR = &Num{pl.FeeAPR, src, at}
			c.NetAPR = map[string]*Num{"30": {pl.NetAPR, src, at}}
			c.EarnPerDay = &Num{pl.EarnPerDay, src, at}
		}
	}
	if s.V3 != nil {
		_, _, c.Devnet = s.V3.devnetMarket(v.Pool.Address)
	}
	// 24h sparkline: hourly candles, fetched for the cards on this page only.
	if hc, prov, err := s.Deps.CG.HourCandles(ctx, v.Pool.Address, v.TokenSide, 24, 0); err == nil && len(hc) > 0 {
		for _, k := range hc {
			c.Sparkline = append(c.Sparkline, k.Close)
		}
		c.SparkSrc = &Num{float64(len(hc)), prov.Source, prov.AsOf}
	}
	return c
}

func (s *Server) pool(w http.ResponseWriter, r *http.Request) {
	sc, err := s.current()
	if err != nil {
		httpError(w, err, http.StatusServiceUnavailable)
		return
	}
	addr := r.PathValue("addr")
	for _, e := range sc.Entries {
		if e.View.Pool.Address != addr {
			continue
		}
		v := e.View
		numbers := map[string]Num{}
		for k, n := range v.Numbers {
			numbers[k] = Num{n.Value, n.Source, n.AsOf}
		}
		var blocks []pricing.Block
		blocks = append(blocks, v.Blocks...)
		writeJSON(w, map[string]any{
			"card": s.card(r.Context(), e), "numbers": numbers, "blocks": blocks, "ineligible": v.Ineligible, "errors": v.Errors,
			"market_hours_category": v.MarketHrs, "quotes": e.Quotes, "heat": e.Heat, "trending_rank": e.TrendingRank,
			"candles": quoteNote{v.SeriesProv.Source, v.SeriesProv.AsOf},
		})
		return
	}
	httpError(w, fmt.Errorf("pool %s is not in the current scan", addr), http.StatusNotFound)
}

func (s *Server) calibration(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(s.CalibrationPath)
	if err != nil {
		httpError(w, fmt.Errorf("no calibration result yet (run cmd/backtest): %w", err), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (s *Server) scanInfo(w http.ResponseWriter, r *http.Request) {
	sc, err := s.current()
	if err != nil {
		httpError(w, err, http.StatusServiceUnavailable)
		return
	}
	var usage any
	if s.Usage != nil {
		usage = s.Usage.Project(time.Now())
	}
	writeJSON(w, map[string]any{"at": sc.At, "pools": len(sc.Entries), "refresh_s": s.Refresh.Seconds(), "coingecko_usage": usage, "dropped_not_dlmm": sc.DroppedDLMM, "sources": sc.Sources,
		"coingecko_calls": sc.Calls, "cache_hits": sc.CacheHits, "rpc_calls": sc.RPCCalls, "wall_ms": sc.Wall.Milliseconds(),
		"sample": map[string]any{"mode": s.Sample.Mode, "range": s.Sample.RangeNote, "pools": len(s.Sample.Pools), "windows": len(s.Sample.Windows), "priced_buckets": s.Sample.PricedBuckets}})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, err error, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// quote prices one pool fresh for the Plan screen (SPEC 7: never from data
// older than 60 s). Blocks and eligibility are re-checked.
func (s *Server) quote(w http.ResponseWriter, r *http.Request) {
	e, err := s.Deps.QuoteFresh(r.Context(), r.PathValue("addr"), s.Sample, s.Options)
	defer s.track()
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	numbers := map[string]Num{}
	for k, n := range e.View.Numbers {
		numbers[k] = Num{n.Value, n.Source, n.AsOf}
	}
	writeJSON(w, map[string]any{"status": e.Status, "reasons": e.Reasons, "quotes": e.Quotes, "best": e.Best,
		"numbers": numbers, "blocks": e.View.Blocks, "max_data_age_s": market.MaxQuoteAge.Seconds(),
		"candles": quoteNote{e.View.SeriesProv.Source, e.View.SeriesProv.AsOf}})
}
