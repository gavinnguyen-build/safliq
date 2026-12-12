// Package indexer builds a per-wallet activity history from the program's
// Anchor events. It follows only transactions that touch the vault token
// account (deposits, withdrawals, cover purchases, payouts, fee claims), so
// the thousands of price updates are never fetched.
package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

type Event struct {
	Sig    string `json:"sig"`
	Slot   uint64 `json:"slot"`
	Time   int64  `json:"time"`
	Kind   string `json:"kind"` // deposit | withdraw | buy | payout
	Wallet string `json:"wallet"`
	// USDC amount with 6 decimals: deposited, withdrawn, premium paid, or payout.
	Usdc uint64 `json:"usdc"`
	// Shares minted (deposit) or burned (withdraw).
	Shares uint64 `json:"shares,omitempty"`
	// Cover fields (buy, payout).
	CoverID   *uint64 `json:"coverId,omitempty"`
	Strike    uint64  `json:"strike,omitempty"`
	Direction uint8   `json:"direction,omitempty"`
	Coverage  uint64  `json:"coverage,omitempty"`
	FeeBps    uint16  `json:"feeBps,omitempty"`
	Price     uint64  `json:"price,omitempty"`
}

type Indexer struct {
	RPC     *rpc.Client
	Program solana.PublicKey
	Vault   solana.PublicKey
	File    string
	Log     *slog.Logger

	mu     sync.RWMutex
	events []Event
	seen   map[string]bool
	newest string // newest processed signature
}

func disc(name string) string {
	h := sha256.Sum256([]byte("event:" + name))
	return string(h[:8])
}

var (
	discLiquidity = disc("LiquidityChanged")
	discBought    = disc("CoverBought")
	discSettled   = disc("CoverSettled")
)

type state struct {
	Newest string  `json:"newest"`
	Events []Event `json:"events"`
}

func (ix *Indexer) Load() {
	ix.seen = map[string]bool{}
	if ix.File == "" {
		return
	}
	b, err := os.ReadFile(ix.File)
	if err != nil {
		return
	}
	var st state
	if json.Unmarshal(b, &st) != nil {
		return
	}
	ix.events, ix.newest = st.Events, st.Newest
	for _, e := range st.Events {
		ix.seen[e.Sig+e.Kind] = true
	}
	ix.Log.Info("restored activity index", "events", len(ix.events))
}

func (ix *Indexer) save() {
	if ix.File == "" {
		return
	}
	ix.mu.RLock()
	b, err := json.Marshal(state{Newest: ix.newest, Events: ix.events})
	ix.mu.RUnlock()
	if err != nil {
		return
	}
	tmp := ix.File + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, ix.File)
	}
}

func (ix *Indexer) Run(ctx context.Context, every time.Duration) {
	if ix.seen == nil {
		ix.seen = map[string]bool{}
	}
	for {
		if n, err := ix.poll(ctx); err != nil {
			ix.Log.Warn("indexer poll", "err", err)
		} else if n > 0 {
			ix.Log.Info("indexed", "transactions", n)
			ix.save()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// poll fetches vault signatures newer than the last processed one (paging
// back on the first run) and decodes their events, oldest first.
func (ix *Indexer) poll(ctx context.Context) (int, error) {
	var sigs []*rpc.TransactionSignature
	var before solana.Signature
	ix.mu.RLock()
	until := ix.newest
	ix.mu.RUnlock()
	for page := 0; page < 20; page++ {
		opts := &rpc.GetSignaturesForAddressOpts{Limit: ptr(1000), Commitment: rpc.CommitmentConfirmed}
		if !before.IsZero() {
			opts.Before = before
		}
		if until != "" {
			if s, err := solana.SignatureFromBase58(until); err == nil {
				opts.Until = s
			}
		}
		got, err := ix.RPC.GetSignaturesForAddressWithOpts(ctx, ix.Vault, opts)
		if err != nil {
			return 0, err
		}
		sigs = append(sigs, got...)
		if len(got) < 1000 {
			break
		}
		before = got[len(got)-1].Signature
	}
	if len(sigs) == 0 {
		return 0, nil
	}
	// Oldest first, so `newest` only advances past fully processed txs.
	for i := len(sigs) - 1; i >= 0; i-- {
		s := sigs[i]
		if s.Err == nil {
			if err := ix.process(ctx, s); err != nil {
				return len(sigs) - 1 - i, err
			}
		}
		ix.mu.Lock()
		ix.newest = s.Signature.String()
		ix.mu.Unlock()
	}
	return len(sigs), nil
}

func (ix *Indexer) process(ctx context.Context, s *rpc.TransactionSignature) error {
	tx, err := ix.RPC.GetTransaction(ctx, s.Signature, &rpc.GetTransactionOpts{
		Commitment:                     rpc.CommitmentConfirmed,
		MaxSupportedTransactionVersion: ptr(uint64(0)),
	})
	if err != nil {
		return err
	}
	if tx == nil || tx.Meta == nil {
		return nil
	}
	var t int64
	if tx.BlockTime != nil {
		t = int64(*tx.BlockTime)
	}
	prefix := "Program data: "
	for _, line := range tx.Meta.LogMessages {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, prefix))
		if err != nil || len(data) < 8 {
			continue
		}
		e, ok := decode(data)
		if !ok {
			continue
		}
		e.Sig, e.Slot, e.Time = s.Signature.String(), s.Slot, t
		ix.mu.Lock()
		if !ix.seen[e.Sig+e.Kind] {
			ix.seen[e.Sig+e.Kind] = true
			ix.events = append(ix.events, e)
		}
		ix.mu.Unlock()
	}
	return nil
}

// decode parses one Anchor event. Older CoverBought events (before fee tiers)
// lack the fee fields, so shorter payloads are accepted.
func decode(d []byte) (Event, bool) {
	r := &rd{b: d[8:]}
	switch string(d[:8]) {
	case discLiquidity:
		user, usdc, shares, dep := r.pk(), r.u64(), r.u64(), r.u8()
		if r.bad {
			return Event{}, false
		}
		kind := "withdraw"
		if dep == 1 {
			kind = "deposit"
		}
		return Event{Kind: kind, Wallet: user, Usdc: usdc, Shares: shares}, true
	case discBought:
		id, owner, strike, dir, coverage, premium := r.u64(), r.pk(), r.u64(), r.u8(), r.u64(), r.u64()
		if r.bad {
			return Event{}, false
		}
		e := Event{Kind: "buy", Wallet: owner, Usdc: premium, CoverID: &id, Strike: strike, Direction: dir, Coverage: coverage}
		if len(r.b)-r.o >= 8+2+8 { // platform_fee, fee_bps, expires_at
			r.u64()
			e.FeeBps = r.u16()
		}
		return e, true
	case discSettled:
		id, owner, payout, price := r.u64(), r.pk(), r.u64(), r.u64()
		if r.bad {
			return Event{}, false
		}
		return Event{Kind: "payout", Wallet: owner, Usdc: payout, CoverID: &id, Price: price}, true
	}
	return Event{}, false
}

// Activity returns a wallet's events, newest first.
func (ix *Indexer) Activity(wallet string) []Event {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := []Event{}
	for _, e := range ix.events {
		if e.Wallet == wallet {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot > out[j].Slot })
	return out
}

type LPSummary struct {
	Deposited uint64 `json:"deposited"`
	Withdrawn uint64 `json:"withdrawn"`
	Premiums  uint64 `json:"premiumsPaid"`
	Payouts   uint64 `json:"payoutsReceived"`
}

func (ix *Indexer) Summary(wallet string) LPSummary {
	var s LPSummary
	for _, e := range ix.Activity(wallet) {
		switch e.Kind {
		case "deposit":
			s.Deposited += e.Usdc
		case "withdraw":
			s.Withdrawn += e.Usdc
		case "buy":
			s.Premiums += e.Usdc
		case "payout":
			s.Payouts += e.Usdc
		}
	}
	return s
}

type rd struct {
	b   []byte
	o   int
	bad bool
}

func (r *rd) take(n int) []byte {
	if r.bad || r.o+n > len(r.b) {
		r.bad = true
		return make([]byte, n)
	}
	v := r.b[r.o : r.o+n]
	r.o += n
	return v
}
func (r *rd) pk() string  { return solana.PublicKeyFromBytes(r.take(32)).String() }
func (r *rd) u8() uint8   { return r.take(1)[0] }
func (r *rd) u16() uint16 { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *rd) u64() uint64 { return binary.LittleEndian.Uint64(r.take(8)) }

func ptr[T any](v T) *T { return &v }
