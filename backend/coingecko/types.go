package coingecko

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Num is a CoinGecko number. The onchain endpoints send most numbers as
// strings and use null for "unknown"; Valid is false for null so a missing
// value is never read as zero.
type Num struct {
	V     float64
	Valid bool
}

func (n *Num) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if bytes.Equal(b, []byte("null")) || len(b) == 0 {
		*n = Num{}
		return nil
	}
	s := strings.Trim(string(b), `"`)
	if s == "" {
		*n = Num{}
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*n = Num{}
		return nil
	}
	*n = Num{V: v, Valid: true}
	return nil
}

func (n Num) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// Window is the m5..h24 breakdown used by volume, buy/sell volume and price change.
type Window struct {
	M5  Num `json:"m5"`
	M15 Num `json:"m15"`
	M30 Num `json:"m30"`
	H1  Num `json:"h1"`
	H6  Num `json:"h6"`
	H24 Num `json:"h24"`
}

type TxCount struct {
	Buys          int `json:"buys"`
	Sells         int `json:"sells"`
	Buyers        int `json:"buyers"`
	Sellers       int `json:"sellers"`
	UniqueTraders int `json:"unique_traders"`
}

type TxWindow struct {
	M5  TxCount `json:"m5"`
	M15 TxCount `json:"m15"`
	M30 TxCount `json:"m30"`
	H1  TxCount `json:"h1"`
	H6  TxCount `json:"h6"`
	H24 TxCount `json:"h24"`
}

// Pool is one pool as /onchain/networks/{net}/pools/{addr}, trending_pools,
// new_pools and megafilter return it. Field names checked against the live
// API on 2026-12-12 (SPEC 17).
type Pool struct {
	Address            string    `json:"address"`
	Name               string    `json:"name"`
	PoolCreatedAt      time.Time `json:"pool_created_at"`
	ReserveUSD         Num       `json:"reserve_in_usd"`
	BaseTokenPriceUSD  Num       `json:"base_token_price_usd"`
	QuoteTokenPriceUSD Num       `json:"quote_token_price_usd"`
	// PoolFeePercentage was null for every Meteora DLMM pool checked.
	PoolFeePercentage Num `json:"pool_fee_percentage"`
	// Only on the single-pool endpoint with include_composition=true (checked live):
	BaseTokenLiquidityUSD  Num `json:"base_token_liquidity_usd"`
	QuoteTokenLiquidityUSD Num `json:"quote_token_liquidity_usd"`

	FDVUSD         Num      `json:"fdv_usd"`
	MarketCapUSD   Num      `json:"market_cap_usd"` // base token; null for many tokens (checked live 2026-12-14)
	PriceChangePct Window   `json:"price_change_percentage"`
	Transactions   TxWindow `json:"transactions"`
	VolumeUSD      Window   `json:"volume_usd"`
	BuyVolumeUSD   Window   `json:"buy_volume_usd"`
	SellVolumeUSD  Window   `json:"sell_volume_usd"`
	NetBuyVolume   Window   `json:"net_buy_volume_usd"`

	// From relationships.
	DexID        string `json:"-"`
	BaseTokenID  string `json:"-"` // "solana_<mint>"
	QuoteTokenID string `json:"-"`

	Prov Provenance `json:"-"`
}

// BaseMint and QuoteMint strip the "solana_" prefix.
func (p Pool) BaseMint() string  { return stripNet(p.BaseTokenID) }
func (p Pool) QuoteMint() string { return stripNet(p.QuoteTokenID) }

func stripNet(id string) string {
	if i := strings.IndexByte(id, '_'); i >= 0 {
		return id[i+1:]
	}
	return id
}

type rel struct {
	Data struct {
		ID string `json:"id"`
	} `json:"data"`
}

type poolDoc struct {
	ID            string `json:"id"`
	Attributes    Pool   `json:"attributes"`
	Relationships struct {
		BaseToken  rel `json:"base_token"`
		QuoteToken rel `json:"quote_token"`
		Dex        rel `json:"dex"`
	} `json:"relationships"`
}

func (d poolDoc) pool(prov Provenance) Pool {
	p := d.Attributes
	p.DexID = d.Relationships.Dex.Data.ID
	p.BaseTokenID = d.Relationships.BaseToken.Data.ID
	p.QuoteTokenID = d.Relationships.QuoteToken.Data.ID
	p.Prov = prov
	return p
}

// TokenInfo is /onchain/networks/{net}/tokens/{mint}/info. Checked live
// (SPEC 17): mint_authority and freeze_authority are the strings "yes"/"no"
// (not addresses), is_honeypot is a string ("unknown" seen; "yes"/"no" per docs).
type TokenInfo struct {
	Address         string  `json:"address"`
	Name            string  `json:"name"`
	Symbol          string  `json:"symbol"`
	Decimals        int     `json:"decimals"`
	GTScore         Num     `json:"gt_score"`
	MintAuthority   *string `json:"mint_authority"`
	FreezeAuthority *string `json:"freeze_authority"`
	IsHoneypot      *string `json:"is_honeypot"`
	CoinID          *string `json:"coingecko_coin_id"` // null for tokens CoinGecko has not listed as a coin
	Holders         *struct {
		Count        int `json:"count"`
		Distribution struct {
			Top10 Num `json:"top_10"`
		} `json:"distribution_percentage"`
	} `json:"holders"`
	Prov Provenance `json:"-"`
}

// Candle is one OHLCV bar. TS is the start of the bar, unix seconds.
type Candle struct {
	TS     int64   `json:"ts"`
	Open   float64 `json:"o"`
	High   float64 `json:"h"`
	Low    float64 `json:"l"`
	Close  float64 `json:"c"`
	Volume float64 `json:"v"`
}

type Trade struct {
	BlockTimestamp time.Time `json:"block_timestamp"`
	Kind           string    `json:"kind"` // "buy" or "sell"
	VolumeUSD      Num       `json:"volume_in_usd"`
	TxHash         string    `json:"tx_hash"`
}
