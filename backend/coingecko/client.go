// Package coingecko is the only place that talks to the CoinGecko API.
//
// One Client holds the rate limiter and the SQLite cache (SPEC 7). Every
// response carries its provenance: the endpoint path it came from and the
// time it was fetched, so callers can pass `source` and `as_of` through to
// the API and the UI.
package coingecko

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

const DefaultBaseURL = "https://pro-api.coingecko.com/api/v3"

// Cache lifetimes from SPEC 7.
const (
	TTLPoolInfo  = 60 * time.Second // SPEC 7: pool data refreshed every 60s from cache
	TTLTokenInfo = 10 * time.Minute
	TTLCoin      = 6 * time.Hour    // coin categories change rarely
	TTLList      = 60 * time.Second // trending, new pools and megafilter pages
	TTLTrades    = 30 * time.Second
	TTLPrice     = 10 * time.Second
	// CandleSettle: empty minutes older than this are cached as "no trade";
	// newer ones only up to the newest bar returned.
	CandleSettle = 10 * time.Minute
)

// Provenance says where a number came from.
type Provenance struct {
	Source string    `json:"source"` // CoinGecko endpoint path, without the key
	AsOf   time.Time `json:"as_of"`  // when CoinGecko answered
}

// APIError is a non-2xx answer from CoinGecko. It is returned as is, never
// replaced by a default value (CLAUDE.md invariant 6).
type APIError struct {
	Path    string
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("coingecko %s: HTTP %d: %s", e.Path, e.Status, e.Message)
}

type Client struct {
	BaseURL string
	key     string
	http    *http.Client
	limiter *rate.Limiter
	calls   atomic.Int64 // requests sent to CoinGecko (cache misses, retries included)
	hits    atomic.Int64 // answered from the SQLite cache
	cache   *Cache
	now     func() time.Time
	// candleLag is how long after a minute closes before it is trusted.
	candleLag time.Duration
}

// Options configures New. Zero values pick the defaults.
type Options struct {
	BaseURL     string
	APIKey      string // defaults to $COINGECKO_API_KEY
	CachePath   string // SQLite file; defaults to data/coingecko.db
	PerMinute   int    // request budget; the hackathon key allows 500/min
	HTTPTimeout time.Duration
	CandleLag   time.Duration // default 90s, the keeper's wait in SPEC 9
}

func New(o Options) (*Client, error) {
	if o.APIKey == "" {
		o.APIKey = os.Getenv("COINGECKO_API_KEY")
	}
	if o.APIKey == "" {
		return nil, errors.New("COINGECKO_API_KEY is not set")
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	if o.CachePath == "" {
		o.CachePath = "data/coingecko.db"
	}
	if o.PerMinute <= 0 {
		o.PerMinute = 400 // stay under the 500/min plan limit
	}
	if o.CandleLag == 0 {
		o.CandleLag = 90 * time.Second
	}
	if o.HTTPTimeout == 0 {
		o.HTTPTimeout = 30 * time.Second
	}
	cache, err := OpenCache(o.CachePath)
	if err != nil {
		return nil, err
	}
	perReq := time.Minute / time.Duration(o.PerMinute)
	return &Client{
		BaseURL:   strings.TrimRight(o.BaseURL, "/"),
		key:       o.APIKey,
		http:      &http.Client{Timeout: o.HTTPTimeout},
		limiter:   rate.NewLimiter(rate.Every(perReq), 10),
		cache:     cache,
		now:       time.Now,
		candleLag: o.CandleLag,
	}, nil
}

func (c *Client) Close() error { return c.cache.Close() }

// Cache exposes the store so other packages (the keeper's TVL snapshots) can
// share the same SQLite file.
func (c *Client) Cache() *Cache { return c.cache }

// Stats returns the CoinGecko requests sent and the cache hits so far.
func (c *Client) Stats() (calls, hits int64) { return c.calls.Load(), c.hits.Load() }

// get fetches path?query, answering from the cache when an entry younger
// than ttl exists. ttl < 0 means "never cache".
func (c *Client) get(ctx context.Context, path string, q url.Values, ttl time.Duration) ([]byte, Provenance, error) {
	src := path
	if len(q) > 0 {
		src += "?" + q.Encode()
	}
	if ttl >= 0 {
		if body, asOf, ok, err := c.cache.GetResponse(src, ttl, c.now()); err != nil {
			return nil, Provenance{}, err
		} else if ok {
			c.hits.Add(1)
			return body, Provenance{Source: src, AsOf: asOf}, nil
		}
	}
	body, asOf, err := c.fetch(ctx, src)
	if err != nil {
		return nil, Provenance{}, err
	}
	if ttl >= 0 {
		if err := c.cache.PutResponse(src, body, asOf); err != nil {
			return nil, Provenance{}, err
		}
	}
	return body, Provenance{Source: src, AsOf: asOf}, nil
}

func (c *Client) fetch(ctx context.Context, src string) ([]byte, time.Time, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, time.Time{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+src, nil)
		if err != nil {
			return nil, time.Time{}, err
		}
		req.Header.Set("x-cg-pro-api-key", c.key)
		c.calls.Add(1)
		req.Header.Set("accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			backoff(ctx, attempt)
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			backoff(ctx, attempt)
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = &APIError{Path: src, Status: resp.StatusCode, Message: errorMessage(body)}
			backoff(ctx, attempt)
			continue
		}
		if resp.StatusCode/100 != 2 {
			return nil, time.Time{}, &APIError{Path: src, Status: resp.StatusCode, Message: errorMessage(body)}
		}
		return body, c.now().UTC(), nil
	}
	return nil, time.Time{}, lastErr
}

func backoff(ctx context.Context, attempt int) {
	t := time.NewTimer(time.Duration(1<<attempt) * time.Second)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// errorMessage pulls the human-readable part out of CoinGecko's two error
// shapes: {"status":{"error_message":...}} and {"errors":[{"title":...}]}.
func errorMessage(body []byte) string {
	var a struct {
		Status struct {
			ErrorMessage string `json:"error_message"`
		} `json:"status"`
		Errors []struct {
			Status string `json:"status"`
			Title  string `json:"title"`
		} `json:"errors"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &a) == nil {
		switch {
		case a.Status.ErrorMessage != "":
			return a.Status.ErrorMessage
		case len(a.Errors) > 0:
			return a.Errors[0].Title
		case a.Error != "":
			return a.Error
		}
	}
	s := string(body)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
