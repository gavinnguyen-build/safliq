// Package meteora reads one pool parameter that CoinGecko does not provide:
// the DLMM pool's base fee. CoinGecko's pool_fee_percentage was null for
// every Meteora DLMM pool checked (SPEC 17), so the fee rate comes from
// Meteora's public DLMM data API. Only pool_config.base_fee_pct is used;
// every market number (price, volume, TVL, candles) still comes from
// CoinGecko. PENDING USER DECISION: see the G0 report.
package meteora

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const BaseURL = "https://dlmm.datapi.meteora.ag"

type Fee struct {
	Pool       string    `json:"pool"`
	BaseFeePct float64   `json:"base_fee_pct"` // percent, e.g. 0.3
	BinStep    int       `json:"bin_step"`
	Source     string    `json:"source"`
	AsOf       time.Time `json:"as_of"`
}

// Rate is the base fee as a fraction (0.3% -> 0.003).
func (f Fee) Rate() float64 { return f.BaseFeePct / 100 }

type Client struct {
	http *http.Client
	mu   sync.Mutex
	m    map[string]Fee
}

func New() *Client {
	return &Client{http: &http.Client{Timeout: 20 * time.Second}, m: map[string]Fee{}}
}

// PoolFee returns the base fee, cached for an hour (it is a pool parameter).
func (c *Client) PoolFee(ctx context.Context, pool string) (Fee, error) {
	c.mu.Lock()
	f, ok := c.m[pool]
	c.mu.Unlock()
	if ok && time.Since(f.AsOf) < time.Hour {
		return f, nil
	}
	path := "/pools/" + pool
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+path, nil)
	if err != nil {
		return Fee{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Fee{}, fmt.Errorf("meteora %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return Fee{}, fmt.Errorf("meteora %s: HTTP %d: %.200s", path, resp.StatusCode, body)
	}
	var doc struct {
		Address    string `json:"address"`
		PoolConfig *struct {
			BinStep    int      `json:"bin_step"`
			BaseFeePct *float64 `json:"base_fee_pct"`
		} `json:"pool_config"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Fee{}, fmt.Errorf("meteora %s: decode: %w", path, err)
	}
	if doc.PoolConfig == nil || doc.PoolConfig.BaseFeePct == nil {
		return Fee{}, fmt.Errorf("meteora %s: no base_fee_pct", path)
	}
	f = Fee{Pool: pool, BaseFeePct: *doc.PoolConfig.BaseFeePct, BinStep: doc.PoolConfig.BinStep,
		Source: "meteora dlmm data api " + path, AsOf: time.Now().UTC()}
	c.mu.Lock()
	c.m[pool] = f
	c.mu.Unlock()
	return f, nil
}
