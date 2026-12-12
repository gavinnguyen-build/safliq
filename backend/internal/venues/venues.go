// Package venues reads a wallet's open SOL perp positions, with each venue's
// own liquidation price, from the public read-only APIs of Jupiter Perps and
// Phoenix (both Solana mainnet). Nothing here signs or trades.
package venues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	JupiterAPI = "https://perps-api.jup.ag/v1"
	PhoenixAPI = "https://perp-api.phoenix.trade"
	solMint    = "So11111111111111111111111111111111111111112"
)

// Position is one open SOL perp position.
type Position struct {
	Venue         string  `json:"venue"` // "jupiter" | "phoenix"
	Market        string  `json:"market"`
	ID            string  `json:"id"`
	Side          string  `json:"side"` // "long" | "short"
	SizeUsd       float64 `json:"sizeUsd"`
	CollateralUsd float64 `json:"collateralUsd"`
	Leverage      float64 `json:"leverage"`
	Entry         float64 `json:"entry"`
	Mark          float64 `json:"mark,omitempty"`
	// Liquidation is the venue's own liquidation price; 0 if it has none
	// (for example a cross-margined Phoenix account with ample collateral).
	Liquidation float64 `json:"liquidation"`
}

type Result struct {
	Wallet    string     `json:"wallet"`
	Positions []Position `json:"positions"`
	// Errors lists venues that could not be read; the others are still returned.
	Errors map[string]string `json:"errors,omitempty"`
}

type Client struct {
	HTTP *http.Client

	mu    sync.Mutex
	cache map[string]cached
	lots  int // Phoenix SOL baseLotsDecimals, fetched once
}

type cached struct {
	at  time.Time
	res Result
}

func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 10 * time.Second}, cache: map[string]cached{}, lots: -1}
}

// Positions returns the wallet's open SOL positions on both venues, cached for 15s.
func (c *Client) Positions(ctx context.Context, wallet string) Result {
	c.mu.Lock()
	if hit, ok := c.cache[wallet]; ok && time.Since(hit.at) < 15*time.Second {
		c.mu.Unlock()
		return hit.res
	}
	c.mu.Unlock()

	res := Result{Wallet: wallet, Positions: []Position{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for name, fn := range map[string]func(context.Context, string) ([]Position, error){
		"jupiter": c.jupiter,
		"phoenix": c.phoenix,
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ps, err := fn(ctx, wallet)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if res.Errors == nil {
					res.Errors = map[string]string{}
				}
				res.Errors[name] = err.Error()
				return
			}
			res.Positions = append(res.Positions, ps...)
		}()
	}
	wg.Wait()

	c.mu.Lock()
	c.cache[wallet] = cached{at: time.Now(), res: res}
	c.mu.Unlock()
	return res
}

func (c *Client) getJSON(ctx context.Context, url string, v any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(v)
}

// ------------------------------------------------------------------ Jupiter

type jupiterResponse struct {
	DataList []struct {
		PositionPubkey   string `json:"positionPubkey"`
		MarketMint       string `json:"marketMint"`
		Side             string `json:"side"`
		Size             string `json:"size"`
		Collateral       string `json:"collateral"`
		Leverage         string `json:"leverage"`
		EntryPrice       string `json:"entryPrice"`
		MarkPrice        string `json:"markPrice"`
		LiquidationPrice string `json:"liquidationPrice"`
	} `json:"dataList"`
}

func (c *Client) jupiter(ctx context.Context, wallet string) ([]Position, error) {
	var r jupiterResponse
	if _, err := c.getJSON(ctx, JupiterAPI+"/positions?walletAddress="+wallet, &r); err != nil {
		return nil, fmt.Errorf("jupiter: %w", err)
	}
	return ParseJupiter(r), nil
}

func ParseJupiter(r jupiterResponse) []Position {
	out := []Position{}
	for _, p := range r.DataList {
		if p.MarketMint != solMint || num(p.Size) <= 0 {
			continue
		}
		out = append(out, Position{
			Venue: "jupiter", Market: "SOL-PERP", ID: p.PositionPubkey, Side: p.Side,
			SizeUsd: num(p.Size), CollateralUsd: num(p.Collateral), Leverage: num(p.Leverage),
			Entry: num(p.EntryPrice), Mark: num(p.MarkPrice), Liquidation: num(p.LiquidationPrice),
		})
	}
	return out
}

// ------------------------------------------------------------------ Phoenix

type uiNumber struct {
	UI string `json:"ui"`
}

type phoenixState struct {
	Snapshot struct {
		Subaccounts []struct {
			SubaccountIndex int `json:"subaccountIndex"`
			Positions       []struct {
				Symbol           string `json:"symbol"`
				BasePositionLots string `json:"basePositionLots"`
				EntryPriceUsd    string `json:"entryPriceUsd"`
			} `json:"positions"`
			Margin *struct {
				EffectiveCollateral uiNumber `json:"effectiveCollateral"`
				Positions           map[string]struct {
					PositionValue    uiNumber `json:"positionValue"`
					LiquidationPrice uiNumber `json:"liquidationPrice"`
				} `json:"positions"`
			} `json:"margin"`
		} `json:"subaccounts"`
	} `json:"snapshot"`
}

func (c *Client) phoenixLots(ctx context.Context) (int, error) {
	c.mu.Lock()
	lots := c.lots
	c.mu.Unlock()
	if lots >= 0 {
		return lots, nil
	}
	var markets []struct {
		Symbol           string `json:"symbol"`
		BaseLotsDecimals int    `json:"baseLotsDecimals"`
	}
	if _, err := c.getJSON(ctx, PhoenixAPI+"/v1/view/exchange/markets", &markets); err != nil {
		return 0, err
	}
	for _, m := range markets {
		if m.Symbol == "SOL" {
			c.mu.Lock()
			c.lots = m.BaseLotsDecimals
			c.mu.Unlock()
			return m.BaseLotsDecimals, nil
		}
	}
	return 0, errors.New("no SOL market")
}

func (c *Client) phoenix(ctx context.Context, wallet string) ([]Position, error) {
	lots, err := c.phoenixLots(ctx)
	if err != nil {
		return nil, fmt.Errorf("phoenix markets: %w", err)
	}
	var st phoenixState
	code, err := c.getJSON(ctx, PhoenixAPI+"/v1/trader/state/"+wallet, &st)
	if code == http.StatusNotFound {
		return []Position{}, nil // never traded on Phoenix
	}
	if err != nil {
		return nil, fmt.Errorf("phoenix: %w", err)
	}
	return ParsePhoenix(wallet, st, lots), nil
}

func ParsePhoenix(wallet string, st phoenixState, lotsDecimals int) []Position {
	out := []Position{}
	for _, sub := range st.Snapshot.Subaccounts {
		for _, p := range sub.Positions {
			l := num(p.BasePositionLots)
			if p.Symbol != "SOL" || l == 0 {
				continue
			}
			pos := Position{
				Venue: "phoenix", Market: "SOL-PERP", ID: fmt.Sprintf("%s#%d", wallet, sub.SubaccountIndex),
				Side: "long", Entry: num(p.EntryPriceUsd),
			}
			if l < 0 {
				pos.Side = "short"
			}
			qty := math.Abs(l) / math.Pow10(lotsDecimals)
			pos.SizeUsd = qty * pos.Entry
			if sub.Margin != nil {
				pos.CollateralUsd = num(sub.Margin.EffectiveCollateral.UI)
				if m, ok := sub.Margin.Positions["SOL"]; ok {
					if v := num(m.PositionValue.UI); v > 0 {
						pos.SizeUsd = v
					}
					if liq := num(m.LiquidationPrice.UI); liq > 0 {
						pos.Liquidation = liq
					}
				}
			}
			if pos.CollateralUsd > 0 {
				pos.Leverage = math.Round(pos.SizeUsd/pos.CollateralUsd*100) / 100
			}
			out = append(out, pos)
		}
	}
	return out
}

func num(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
