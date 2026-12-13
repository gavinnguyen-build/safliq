package pricing

import "fmt"

// Block is a hard block (SPEC 6.1): no cover and no Add LP, ever.
type Block struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Source string `json:"source"`
}

// TokenSafety is what the hard-block rules read (SPEC 6.1). Authorities
// and extensions come from the mainnet mint account; is_honeypot from
// CoinGecko token info (nil = null or not fetched).
type TokenSafety struct {
	IsHoneypot      *string
	TokenInfoSource string

	MintChecked       bool // false: the mint account could not be read
	FreezeAuthority   bool
	TransferFee       bool
	TransferHook      bool
	MintAccountSource string
}

// HardBlocks lists every block that applies. Only is_honeypot == "yes"
// blocks: CoinGecko returns "unknown" for every Solana token checked, and
// the mint-account checks cover the Solana sell-blocking mechanisms. A mint
// that could not be read blocks, since its safety cannot be shown.
func HardBlocks(t TokenSafety) []Block {
	var out []Block
	if t.IsHoneypot != nil && *t.IsHoneypot == "yes" {
		out = append(out, Block{"honeypot", `is_honeypot is "yes"`, t.TokenInfoSource})
	}
	if !t.MintChecked {
		return append(out, Block{"mint_unchecked", "mint account could not be read", t.MintAccountSource})
	}
	if t.FreezeAuthority {
		out = append(out, Block{"freeze_authority", "freeze authority is set", t.MintAccountSource})
	}
	if t.TransferFee {
		out = append(out, Block{"transfer_fee", "Token-2022 transfer fee extension present", t.MintAccountSource})
	}
	if t.TransferHook {
		out = append(out, Block{"transfer_hook", "Token-2022 transfer hook present", t.MintAccountSource})
	}
	return out
}

// MarketHoursCategories are the CoinGecko coin categories of assets with
// market hours (SPEC 6.1: out of scope for cover). Matched against the
// category names /coins/{id} returns (checked live 2026-12-13).
var MarketHoursCategories = map[string]bool{
	"Tokenized Stocks":                                    true,
	"Tokenized Exchange-Traded Funds (ETFs)":              true,
	"Tokenized Exchange-Traded Product (ETPs)":            true,
	"Tokenized Commodity Exchange-Traded Products (ETPs)": true,
	"Tokenized Closed-End Funds (CEFs)":                   true,
	"Tokenized Commodities":                               true,
	"Tokenized Gold":                                      true,
	"Tokenized Silver":                                    true,
}

// MarketHours returns the first market-hours category, or "".
func MarketHours(categories []string) string {
	for _, c := range categories {
		if MarketHoursCategories[c] {
			return c
		}
	}
	return ""
}

// Ineligible lists why a pool cannot get cover (SPEC 6.1); empty = eligible.
// marketHours is the market-hours category of the token, or "".
func Ineligible(p Params, tvl, vol24, ageHours, candleHours float64, marketHours string) []string {
	var out []string
	if marketHours != "" {
		out = append(out, "asset with market hours ("+marketHours+")")
	}
	if tvl < p.MinTVLUSD {
		out = append(out, fmt.Sprintf("TVL $%.0f < $%.0f", tvl, p.MinTVLUSD))
	}
	if vol24 < p.MinVolume24hUSD {
		out = append(out, fmt.Sprintf("24h volume $%.0f < $%.0f", vol24, p.MinVolume24hUSD))
	}
	if ageHours < p.MinAgeHours {
		out = append(out, fmt.Sprintf("pool age %.1fh < %.0fh", ageHours, p.MinAgeHours))
	}
	if candleHours < p.MinCandleHours {
		out = append(out, fmt.Sprintf("%.1fh of minute candles < %.0fh", candleHours, p.MinCandleHours))
	}
	return out
}
