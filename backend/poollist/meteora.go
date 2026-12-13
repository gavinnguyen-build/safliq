// Package poollist fetches the list of DLMM pool addresses from Meteora's
// public pool list. This is the one narrow exception to CLAUDE.md invariant 4:
// it is used for pool addresses only, as a fallback when no RPC serves
// getProgramAccounts. No number from this API is read or stored: creation
// time, prices, volumes and TVL come from CoinGecko, and every address is
// checked as a DLMM lb_pair account over mainnet RPC before use.
//
// Checked 2026-12-13: the list includes dead and zero-liquidity pools (dead
// pools from the megafilter sample are listed, TVL 0 and volume 0), so it is
// not survivor-only. It pages in a stable order with sort_by=pool_created_at:asc
// (creation time never changes; new pools are appended at the end).
package poollist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"safliq/backend/chain"
)

const (
	BaseURL  = "https://dlmm.datapi.meteora.ag/pools"
	PageSize = 1000
)

type page struct {
	Total int `json:"total"`
	Pages int `json:"pages"`
	Data  []struct {
		Address string `json:"address"`
	} `json:"data"`
}

// Meteora returns every DLMM pool address Meteora lists, cached to path (the
// same file format as chain.ListLbPairs): fetched once, not on every scan.
func Meteora(ctx context.Context, path string, log func(string, ...any)) (*chain.PoolList, error) {
	if b, err := os.ReadFile(path); err == nil {
		var l chain.PoolList
		if json.Unmarshal(b, &l) == nil && len(l.Addresses) > 0 {
			return &l, nil
		}
	}
	hc := &http.Client{Timeout: 2 * time.Minute}
	seen := map[string]bool{}
	l := &chain.PoolList{FetchedAt: time.Now().UTC(),
		Source: BaseURL + "?sort_by=pool_created_at:asc (addresses only; SPEC 7 exception)"}
	total := 0
	for p := 1; ; p++ {
		pg, err := get(ctx, hc, p)
		if err != nil {
			return nil, fmt.Errorf("meteora pool list page %d: %w", p, err)
		}
		if p == 1 {
			total = pg.Total
		}
		for _, d := range pg.Data {
			if d.Address != "" && !seen[d.Address] {
				seen[d.Address] = true
				l.Addresses = append(l.Addresses, d.Address)
			}
		}
		if p%20 == 0 && log != nil {
			log("pool list: page %d/%d, %d addresses", p, pg.Pages, len(l.Addresses))
		}
		if len(pg.Data) < PageSize || p >= pg.Pages {
			break
		}
		time.Sleep(300 * time.Millisecond) // public endpoint: keep requests few
	}
	if len(l.Addresses) == 0 {
		return nil, errors.New("meteora pool list is empty")
	}
	if len(l.Addresses) < total {
		return nil, fmt.Errorf("meteora pool list: got %d unique addresses of %d listed", len(l.Addresses), total)
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	b, _ := json.Marshal(l)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return nil, err
	}
	return l, nil
}

// get fetches one page, retrying with exponential backoff.
func get(ctx context.Context, hc *http.Client, p int) (*page, error) {
	u := fmt.Sprintf("%s?page=%d&page_size=%d&sort_by=pool_created_at:asc", BaseURL, p, PageSize)
	var last error
	for try := 0; try < 6; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<try) * time.Second):
			}
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("User-Agent", "safliq-backtest")
		resp, err := hc.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("HTTP %d: %.120s", resp.StatusCode, body)
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				continue
			}
			return nil, last
		}
		var pg page
		if err := json.Unmarshal(body, &pg); err != nil {
			return nil, err
		}
		return &pg, nil
	}
	return nil, last
}
