package indexer

import (
	"encoding/binary"
	"testing"

	"github.com/gagliardetto/solana-go"
)

func TestDecodeEvents(t *testing.T) {
	w := solana.NewWallet().PublicKey()
	u64 := func(b []byte, v uint64) []byte { return binary.LittleEndian.AppendUint64(b, v) }

	dep := append([]byte(discLiquidity), w.Bytes()...)
	dep = u64(u64(dep, 500_000_000), 499_000_000)
	dep = append(dep, 1)
	e, ok := decode(dep)
	if !ok || e.Kind != "deposit" || e.Wallet != w.String() || e.Usdc != 500_000_000 || e.Shares != 499_000_000 {
		t.Fatalf("deposit: %+v %v", e, ok)
	}

	// New CoverBought layout with platform_fee and fee_bps.
	buy := u64([]byte(discBought), 7)
	buy = append(buy, w.Bytes()...)
	buy = u64(buy, 182_000_000)
	buy = append(buy, 0)
	buy = u64(u64(u64(buy, 1_000_000_000), 49_130_000), 4_913_000)
	buy = binary.LittleEndian.AppendUint16(buy, 750)
	buy = u64(buy, 1_800_000_000)
	e, ok = decode(buy)
	if !ok || e.Kind != "buy" || *e.CoverID != 7 || e.Usdc != 49_130_000 || e.Coverage != 1_000_000_000 || e.FeeBps != 750 {
		t.Fatalf("buy: %+v %v", e, ok)
	}
	// Old layout without fee fields still decodes.
	old := append(append([]byte{}, buy[:8+8+32+8+1+8+8]...), make([]byte, 8)...)
	if e, ok = decode(old); !ok || e.Kind != "buy" || e.FeeBps != 0 {
		t.Fatalf("old buy: %+v %v", e, ok)
	}

	pay := u64([]byte(discSettled), 7)
	pay = append(pay, w.Bytes()...)
	pay = u64(u64(pay, 1_000_000_000), 181_500_000)
	if e, ok = decode(pay); !ok || e.Kind != "payout" || e.Usdc != 1_000_000_000 || e.Price != 181_500_000 {
		t.Fatalf("payout: %+v %v", e, ok)
	}

	if _, ok := decode(append([]byte(discSettled), 1, 2, 3)); ok {
		t.Fatal("truncated event accepted")
	}
}
