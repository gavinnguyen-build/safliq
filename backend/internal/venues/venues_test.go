package venues

import (
	"encoding/json"
	"testing"
)

func TestParseJupiter(t *testing.T) {
	// Shape of perps-api.jup.ag/v1/positions, trimmed from a live response.
	raw := `{"dataList":[
	  {"positionPubkey":"6jjL","marketMint":"So11111111111111111111111111111111111111112","side":"long","size":"10949.57","collateral":"6943.78","leverage":"1.57","entryPrice":"99.47","markPrice":"59.49","liquidationPrice":"36.76"},
	  {"positionPubkey":"btc","marketMint":"3NZ9JMVBmGAqocybic2c7LQCJScmgsAZ6vQqTDzcqmJh","side":"short","size":"100","collateral":"10","leverage":"10","entryPrice":"90000","markPrice":"90000","liquidationPrice":"98000"},
	  {"positionPubkey":"empty","marketMint":"So11111111111111111111111111111111111111112","side":"long","size":"0","collateral":"0","leverage":"0","entryPrice":"0","markPrice":"0","liquidationPrice":"0"}
	]}`
	var r jupiterResponse
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	ps := ParseJupiter(r)
	if len(ps) != 1 {
		t.Fatalf("want 1 SOL position, got %d: %+v", len(ps), ps)
	}
	p := ps[0]
	if p.Side != "long" || p.Entry != 99.47 || p.Liquidation != 36.76 || p.CollateralUsd != 6943.78 || p.Venue != "jupiter" {
		t.Fatalf("bad parse: %+v", p)
	}
}

func TestParsePhoenix(t *testing.T) {
	// Shape of perp-api.phoenix.trade/v1/trader/state/<wallet>.
	raw := `{"snapshot":{"subaccounts":[{"subaccountIndex":0,
	  "positions":[{"symbol":"SOL","basePositionLots":"-1500","entryPriceUsd":"64.10"},{"symbol":"BTC","basePositionLots":"3","entryPriceUsd":"90000"}],
	  "margin":{"effectiveCollateral":{"ui":"96.15"},"positions":{"SOL":{"positionValue":{"ui":"961.5"},"liquidationPrice":{"ui":"70.02"}}}}}]}}`
	var st phoenixState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	ps := ParsePhoenix("W", st, 2)
	if len(ps) != 1 {
		t.Fatalf("want 1 SOL position, got %d", len(ps))
	}
	p := ps[0]
	if p.Side != "short" || p.Entry != 64.10 || p.Liquidation != 70.02 || p.SizeUsd != 961.5 || p.Leverage != 10 || p.ID != "W#0" {
		t.Fatalf("bad parse: %+v", p)
	}

	// A wallet that never traded: no subaccounts, no positions.
	var empty phoenixState
	_ = json.Unmarshal([]byte(`{"snapshot":{"subaccounts":[]}}`), &empty)
	if got := ParsePhoenix("W", empty, 2); len(got) != 0 {
		t.Fatalf("want none, got %+v", got)
	}
}
