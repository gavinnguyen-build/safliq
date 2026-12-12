package pricing

import "fmt"

// Block is a hard block (SPEC 6.1): no cover and no Add LP, ever.
type Block struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Source string `json:"source"`
}

// TokenSafety is what the hard-block rules read. Strings are CoinGecko's
// token info values ("yes"/"no" for authorities, checked live); nil = null.
type TokenSafety struct {
	FreezeAuthority *string
	IsHoneypot      *string
	TokenInfoSource string

	// From the mainnet mint account (read-only RPC, SPEC 6.1).
	MintChecked       bool
	TransferFee       bool
	TransferHook      bool
	MintAccountSource string
}

// HardBlocks lists every block that applies. A null field blocks.
func HardBlocks(t TokenSafety) []Block {
	var out []Block
	if t.FreezeAuthority == nil || *t.FreezeAuthority != "no" {
		out = append(out, Block{"freeze_authority", "freeze authority is " + strOrNull(t.FreezeAuthority), t.TokenInfoSource})
	}
	if t.IsHoneypot == nil || *t.IsHoneypot == "yes" || *t.IsHoneypot == "unknown" {
		out = append(out, Block{"honeypot", "is_honeypot is " + strOrNull(t.IsHoneypot), t.TokenInfoSource})
	}
	if !t.MintChecked {
		out = append(out, Block{"mint_unchecked", "mint extensions could not be read", t.MintAccountSource})
	} else {
		if t.TransferFee {
			out = append(out, Block{"transfer_fee", "Token-2022 transfer fee extension present", t.MintAccountSource})
		}
		if t.TransferHook {
			out = append(out, Block{"transfer_hook", "Token-2022 transfer hook present", t.MintAccountSource})
		}
	}
	return out
}

// Ineligible lists why a pool cannot get cover (SPEC 6.1); empty = eligible.
func Ineligible(p Params, tvl, vol24, ageHours, candleHours float64) []string {
	var out []string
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

func strOrNull(s *string) string {
	if s == nil {
		return "null"
	}
	return fmt.Sprintf("%q", *s)
}
