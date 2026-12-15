package coingecko

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const Network = "solana"

// DexMeteoraDLMM is CoinGecko's DEX id for Meteora DLMM on Solana. Checked
// live (SPEC 17): pools under "meteora" resolve in Meteora's DLMM API;
// "meteora-dlmm-pro" is a different product and its pools do not.
const DexMeteoraDLMM = "meteora"

func (c *Client) decodePools(body []byte, prov Provenance) ([]Pool, error) {
	var doc struct {
		Data []poolDoc `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	out := make([]Pool, 0, len(doc.Data))
	for _, d := range doc.Data {
		out = append(out, d.pool(prov))
	}
	return out, nil
}

// TrendingPools is one page (20 pools) of /onchain/networks/solana/trending_pools.
func (c *Client) TrendingPools(ctx context.Context, page int, duration string) ([]Pool, error) {
	q := url.Values{"page": {strconv.Itoa(page)}}
	if duration != "" {
		q.Set("duration", duration)
	}
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/trending_pools", q, TTLList)
	if err != nil {
		return nil, err
	}
	return c.decodePools(body, prov)
}

// NewPools is one page of /onchain/networks/solana/new_pools.
func (c *Client) NewPools(ctx context.Context, page int) ([]Pool, error) {
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/new_pools", url.Values{"page": {strconv.Itoa(page)}}, TTLList)
	if err != nil {
		return nil, err
	}
	return c.decodePools(body, prov)
}

// Megafilter is one page of /onchain/pools/megafilter. Parameters checked
// live (SPEC 17): networks, dexes, sort, pool_created_hour_min/max,
// reserve_in_usd_min, h24_volume_usd_min, page.
func (c *Client) Megafilter(ctx context.Context, params url.Values) ([]Pool, error) {
	q := url.Values{}
	for k, v := range params {
		q[k] = v
	}
	if q.Get("networks") == "" {
		q.Set("networks", Network)
	}
	body, prov, err := c.get(ctx, "/onchain/pools/megafilter", q, TTLList)
	if err != nil {
		return nil, err
	}
	return c.decodePools(body, prov)
}

// Pool is /onchain/networks/solana/pools/{addr}, cached 30 seconds.
func (c *Client) Pool(ctx context.Context, addr string) (Pool, error) {
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/pools/"+addr, url.Values{"include_volume_breakdown": {"true"}, "include_composition": {"true"}}, TTLPoolInfo)
	if err != nil {
		return Pool{}, err
	}
	var doc struct {
		Data poolDoc `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Pool{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	if doc.Data.Attributes.Address == "" {
		return Pool{}, fmt.Errorf("%s: empty pool", prov.Source)
	}
	return doc.Data.pool(prov), nil
}

// MaxMultiPools is the address limit of /pools/multi (CoinGecko docs,
// Analyst plan and above).
const MaxMultiPools = 50

// PoolsMulti fetches many pools through /onchain/networks/solana/pools/multi,
// 50 addresses per call, with volume breakdown and composition, cached 60s.
// Pools CoinGecko does not return are simply absent from the result.
func (c *Client) PoolsMulti(ctx context.Context, addrs []string) (map[string]Pool, error) {
	out := map[string]Pool{}
	for i := 0; i < len(addrs); i += MaxMultiPools {
		chunk := addrs[i:min(i+MaxMultiPools, len(addrs))]
		body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/pools/multi/"+strings.Join(chunk, ","),
			url.Values{"include_volume_breakdown": {"true"}, "include_composition": {"true"}}, TTLPoolInfo)
		if err != nil {
			return nil, err
		}
		ps, err := c.decodePools(body, prov)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			out[p.Address] = p
		}
	}
	return out, nil
}

// TokenInfo is /onchain/networks/solana/tokens/{mint}/info, cached 10 minutes.
func (c *Client) TokenInfo(ctx context.Context, mint string) (TokenInfo, error) {
	return c.tokenInfo(ctx, mint, TTLTokenInfo)
}

// FreshTokenInfo bypasses the cache; /api/submit uses it to re-check hard blocks.
func (c *Client) FreshTokenInfo(ctx context.Context, mint string) (TokenInfo, error) {
	return c.tokenInfo(ctx, mint, -1)
}

func (c *Client) tokenInfo(ctx context.Context, mint string, ttl time.Duration) (TokenInfo, error) {
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/tokens/"+mint+"/info", nil, ttl)
	if err != nil {
		return TokenInfo{}, err
	}
	var doc struct {
		Data struct {
			Attributes TokenInfo `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return TokenInfo{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	t := doc.Data.Attributes
	if t.Address == "" {
		return TokenInfo{}, fmt.Errorf("%s: empty token info", prov.Source)
	}
	t.Prov = prov
	return t, nil
}

// Trades is the last 300 trades of a pool.
func (c *Client) Trades(ctx context.Context, pool string) ([]Trade, Provenance, error) {
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/pools/"+pool+"/trades", nil, TTLTrades)
	if err != nil {
		return nil, Provenance{}, err
	}
	var doc struct {
		Data []struct {
			Attributes Trade `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, Provenance{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	out := make([]Trade, 0, len(doc.Data))
	for _, d := range doc.Data {
		out = append(out, d.Attributes)
	}
	return out, prov, nil
}

// TokenPrices is /onchain/simple/networks/solana/token_price/{mints} (path
// checked live, SPEC 17). Mints CoinGecko has no price for are absent from
// the map.
func (c *Client) TokenPrices(ctx context.Context, mints []string) (map[string]float64, Provenance, error) {
	// The endpoint takes at most 30 addresses: chunk, keep the first provenance.
	if len(mints) > 30 {
		out := map[string]float64{}
		var first Provenance
		for i := 0; i < len(mints); i += 30 {
			px, prov, err := c.TokenPrices(ctx, mints[i:min(i+30, len(mints))])
			if err != nil {
				return nil, Provenance{}, err
			}
			if i == 0 {
				first = prov
			}
			for k, v := range px {
				out[k] = v
			}
		}
		return out, first, nil
	}
	body, prov, err := c.get(ctx, "/onchain/simple/networks/"+Network+"/token_price/"+strings.Join(mints, ","), nil, TTLPrice)
	if err != nil {
		return nil, Provenance{}, err
	}
	var doc struct {
		Data struct {
			Attributes struct {
				TokenPrices map[string]Num `json:"token_prices"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, Provenance{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	out := map[string]float64{}
	for k, v := range doc.Data.Attributes.TokenPrices {
		if v.Valid {
			out[k] = v.V
		}
	}
	return out, prov, nil
}

// HourCandles returns up to limit hourly candles ending before `before`
// (0 = now), oldest first. Cached for an hour; used only for cohort screening.
func (c *Client) HourCandles(ctx context.Context, pool, token string, limit int, before int64) ([]Candle, Provenance, error) {
	q := url.Values{
		"aggregate": {"1"}, "limit": {strconv.Itoa(limit)}, "currency": {"usd"}, "token": {token},
	}
	if before > 0 {
		q.Set("before_timestamp", strconv.FormatInt(before, 10))
	}
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/pools/"+pool+"/ohlcv/hour", q, time.Hour)
	if err != nil {
		return nil, Provenance{}, err
	}
	cs, err := decodeOHLCV(body, prov)
	return cs, prov, err
}

func decodeOHLCV(body []byte, prov Provenance) ([]Candle, error) {
	var doc struct {
		Data struct {
			Attributes struct {
				List [][]float64 `json:"ohlcv_list"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	out := make([]Candle, 0, len(doc.Data.Attributes.List))
	for _, r := range doc.Data.Attributes.List {
		if len(r) < 6 {
			continue
		}
		out = append(out, Candle{TS: int64(r[0]), Open: r[1], High: r[2], Low: r[3], Close: r[4], Volume: r[5]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}

// MinuteCandles returns the closed one-minute candles with from <= ts <= to,
// oldest first, priced in USD for `token` ("base", "quote" or a mint).
// Requested with include_empty_intervals=true so zero-volume minutes are
// present. Closed candles are cached forever; only missing ranges are fetched,
// paging back with before_timestamp, limit 1000.
func (c *Client) MinuteCandles(ctx context.Context, pool, token string, from, to int64) ([]Candle, Provenance, error) {
	from = from / 60 * 60
	to = to / 60 * 60
	// Only minutes that closed at least CandleLag ago are fetched and cached,
	// so a bar CoinGecko has not indexed yet is never recorded as empty.
	lastClosed := (c.now().Unix()-int64(c.candleLag/time.Second))/60*60 - 60
	if to > lastClosed {
		to = lastClosed
	}
	src := "/onchain/networks/" + Network + "/pools/" + pool + "/ohlcv/minute?include_empty_intervals=true&currency=usd&token=" + token
	prov := Provenance{Source: src, AsOf: c.now().UTC()}
	if to < from {
		return nil, prov, nil
	}
	covered, err := c.cache.Covered(pool, token)
	if err != nil {
		return nil, prov, err
	}
	for _, gap := range gaps(from, to, covered) {
		if err := c.fetchMinutes(ctx, pool, token, gap[0], gap[1]); err != nil {
			return nil, prov, err
		}
	}
	cs, err := c.cache.Candles(pool, token, from, to)
	return cs, prov, err
}

// gaps returns the parts of [from, to] not inside any covered range.
func gaps(from, to int64, covered [][2]int64) [][2]int64 {
	var out [][2]int64
	cur := from
	for _, r := range covered {
		if r[1] < cur {
			continue
		}
		if r[0] > to {
			break
		}
		if r[0] > cur {
			out = append(out, [2]int64{cur, r[0] - 60})
		}
		cur = r[1] + 60
		if cur > to {
			return out
		}
	}
	if cur <= to {
		out = append(out, [2]int64{cur, to})
	}
	return out
}

func (c *Client) fetchMinutes(ctx context.Context, pool, token string, from, to int64) error {
	// before_timestamp is inclusive: checked live, the newest bar returned has
	// ts == before_timestamp (SPEC 17 note). So pages are [.., before].
	before := to
	// Minutes newer than this are recorded as "no trade" only up to the
	// newest bar CoinGecko returned: a bar it has not indexed yet must not be
	// cached as empty (checked 2026-12-13: a quiet pool's newest bar can be
	// tens of minutes old, and indexing lag is not bounded by CandleLag).
	settled := c.now().Unix() - int64(CandleSettle/time.Second)
	upper := func(keep []Candle, before int64) int64 {
		if before <= settled {
			return before
		}
		newest := settled
		for _, k := range keep {
			if k.TS > newest {
				newest = k.TS
			}
		}
		return min(newest, before)
	}
	for before >= from {
		q := url.Values{
			"aggregate": {"1"}, "limit": {"1000"}, "currency": {"usd"}, "token": {token},
			"include_empty_intervals": {"true"}, "before_timestamp": {strconv.FormatInt(before, 10)},
		}
		body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/pools/"+pool+"/ohlcv/minute", q, -1)
		if err != nil {
			return err
		}
		cs, err := decodeOHLCV(body, prov)
		if err != nil {
			return err
		}
		var keep []Candle
		for _, k := range cs {
			if k.TS <= before && k.TS >= from {
				keep = append(keep, k)
			}
		}
		if len(cs) == 0 {
			// Nothing at or before `before`: no trades in [from, before]
			// (the pool is older but silent, or did not exist yet).
			return c.cache.PutCandles(pool, token, nil, prov, from, upper(nil, before))
		}
		oldest := cs[0].TS
		if len(cs) < 1000 || oldest <= from {
			// A short page means the history ends here; minutes in
			// [from, before] without a bar had no trades.
			return c.cache.PutCandles(pool, token, keep, prov, from, upper(keep, before))
		}
		if err := c.cache.PutCandles(pool, token, keep, prov, oldest, upper(keep, before)); err != nil {
			return err
		}
		before = oldest - 60
	}
	return nil
}

// Coin is the part of /coins/{id} the market-hours rule reads (SPEC 6.1).
type Coin struct {
	ID         string     `json:"id"`
	Categories []string   `json:"categories"`
	Rank       *int       `json:"market_cap_rank"` // top level of /coins/{id}, present without market_data (checked 2026-12-13: solana 7, bonk 159)
	Prov       Provenance `json:"-"`
}

// Coin is /coins/{id} without tickers or market data, cached 6 hours.
// Categories such as "Tokenized Stocks" mark assets with market hours
// (checked live 2026-12-13: SpaceX - Backpack Securities is listed there,
// while its onchain gt_category_ids only say "space-themed").
func (c *Client) Coin(ctx context.Context, id string) (Coin, error) {
	q := url.Values{"localization": {"false"}, "tickers": {"false"}, "market_data": {"false"},
		"community_data": {"false"}, "developer_data": {"false"}, "sparkline": {"false"}}
	body, prov, err := c.get(ctx, "/coins/"+url.PathEscape(id), q, TTLCoin)
	if err != nil {
		return Coin{}, err
	}
	var co Coin
	if err := json.Unmarshal(body, &co); err != nil {
		return Coin{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	if co.ID == "" {
		return Coin{}, fmt.Errorf("%s: empty coin", prov.Source)
	}
	co.Prov = prov
	return co, nil
}

// TokenData is the part of /tokens/multi the market-hours rule reads.
type TokenData struct {
	Address string  `json:"address"`
	Symbol  string  `json:"symbol"`
	CoinID  *string `json:"coingecko_coin_id"`
	// ImageURL is the token logo; CoinGecko returns "missing.png" when it has none.
	ImageURL string `json:"image_url"`
}

// TokensMulti fetches /onchain/networks/solana/tokens/multi, 50 per call,
// cached 10 minutes. Tokens CoinGecko does not return are absent.
func (c *Client) TokensMulti(ctx context.Context, mints []string) (map[string]TokenData, error) {
	out := map[string]TokenData{}
	for i := 0; i < len(mints); i += MaxMultiPools {
		chunk := mints[i:min(i+MaxMultiPools, len(mints))]
		body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/tokens/multi/"+strings.Join(chunk, ","), nil, TTLTokenInfo)
		if err != nil {
			return nil, err
		}
		var doc struct {
			Data []struct {
				Attributes TokenData `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			return nil, fmt.Errorf("%s: decode: %w", prov.Source, err)
		}
		for _, d := range doc.Data {
			out[d.Attributes.Address] = d.Attributes
		}
	}
	return out, nil
}

// TokenPools is page 1 of /onchain/networks/solana/tokens/{mint}/pools (up
// to 20 pools, CoinGecko's default order). Checked live 2026-12-13: for SOL
// the top results are fake "MONERO / SOL" pools with over $1B of reported
// reserve, so callers must not take the first pool blindly (see
// market.RefPools).
func (c *Client) TokenPools(ctx context.Context, mint string, ttl time.Duration) ([]Pool, error) {
	body, prov, err := c.get(ctx, "/onchain/networks/"+Network+"/tokens/"+mint+"/pools", url.Values{"page": {"1"}}, ttl)
	if err != nil {
		return nil, err
	}
	return c.decodePools(body, prov)
}

// MarketCoin is one row of /coins/markets.
type MarketCoin struct {
	ID     string  `json:"id"`
	Symbol string  `json:"symbol"`
	Rank   *int    `json:"market_cap_rank"`
	MCap   float64 `json:"market_cap"`
}

// CoinsMarkets is one page of /coins/markets in USD, optionally for one
// category id (e.g. "liquid-staking-tokens"), cached 6 hours.
func (c *Client) CoinsMarkets(ctx context.Context, category string, page, perPage int) ([]MarketCoin, Provenance, error) {
	q := url.Values{"vs_currency": {"usd"}, "order": {"market_cap_desc"}, "page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(perPage)}}
	if category != "" {
		q.Set("category", category)
	}
	body, prov, err := c.get(ctx, "/coins/markets", q, TTLCoin)
	if err != nil {
		return nil, Provenance{}, err
	}
	var out []MarketCoin
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, Provenance{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	return out, prov, nil
}

// CoinSolanaMints maps CoinGecko coin ids to their Solana mint, from
// /coins/list?include_platform=true (one call, cached 24 hours).
func (c *Client) CoinSolanaMints(ctx context.Context) (map[string]string, Provenance, error) {
	body, prov, err := c.get(ctx, "/coins/list", url.Values{"include_platform": {"true"}}, 24*time.Hour)
	if err != nil {
		return nil, Provenance{}, err
	}
	var rows []struct {
		ID        string            `json:"id"`
		Platforms map[string]string `json:"platforms"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, Provenance{}, fmt.Errorf("%s: decode: %w", prov.Source, err)
	}
	out := map[string]string{}
	for _, r := range rows {
		if m := r.Platforms["solana"]; m != "" {
			out[r.ID] = m
		}
	}
	return out, prov, nil
}
