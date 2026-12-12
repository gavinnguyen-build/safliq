// Package mintcheck reads a mainnet mint account to find the Token-2022
// extensions that hard-block a token (SPEC 6.1): transfer fee and transfer
// hook. This is the only mainnet RPC use allowed (CLAUDE.md invariant 9),
// read only.
//
// Layout checked live on mainnet (SPEC 17): a Token-2022 mint with
// extensions is longer than 165 bytes; byte 165 is the account type (1 =
// mint) and a TLV list starts at 166: u16 type, u16 length, value.
// Type 1 = TransferFeeConfig, 14 = TransferHook.
package mintcheck

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

var (
	TokenProgram     = solana.MustPublicKeyFromBase58("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA")
	Token2022Program = solana.MustPublicKeyFromBase58("TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb")
)

const (
	ExtTransferFeeConfig = 1
	ExtTransferHook      = 14
)

type Result struct {
	Mint         string    `json:"mint"`
	Owner        string    `json:"owner"`
	Extensions   []uint16  `json:"extensions"`
	TransferFee  bool      `json:"transfer_fee"`
	TransferHook bool      `json:"transfer_hook"`
	Source       string    `json:"source"`
	AsOf         time.Time `json:"as_of"`
}

type Checker struct {
	rpc *rpc.Client
	url string
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]Result
}

// New uses the given mainnet RPC URL, or the public mainnet endpoint.
func New(url string) *Checker {
	if url == "" {
		url = rpc.MainNetBeta_RPC
	}
	return &Checker{rpc: rpc.New(url), url: url, ttl: 10 * time.Minute, m: map[string]Result{}}
}

// Check returns the mint's extensions, cached 10 minutes. fresh skips the cache.
func (c *Checker) Check(ctx context.Context, mint string, fresh bool) (Result, error) {
	if !fresh {
		c.mu.Lock()
		r, ok := c.m[mint]
		c.mu.Unlock()
		if ok && time.Since(r.AsOf) < c.ttl {
			return r, nil
		}
	}
	pk, err := solana.PublicKeyFromBase58(mint)
	if err != nil {
		return Result{}, err
	}
	out, err := c.rpc.GetAccountInfoWithOpts(ctx, pk, &rpc.GetAccountInfoOpts{Encoding: solana.EncodingBase64})
	if err != nil {
		return Result{}, fmt.Errorf("mainnet getAccountInfo %s: %w", mint, err)
	}
	if out == nil || out.Value == nil {
		return Result{}, fmt.Errorf("mainnet getAccountInfo %s: account not found", mint)
	}
	r, err := Parse(out.Value.Owner, out.Value.Data.GetBinary())
	if err != nil {
		return Result{}, fmt.Errorf("mint %s: %w", mint, err)
	}
	r.Mint = mint
	r.Source = "solana mainnet getAccountInfo " + mint
	r.AsOf = time.Now().UTC()
	c.mu.Lock()
	c.m[mint] = r
	c.mu.Unlock()
	return r, nil
}

// Parse reads the extension list from raw mint data.
func Parse(owner solana.PublicKey, data []byte) (Result, error) {
	r := Result{Owner: owner.String()}
	switch {
	case owner.Equals(TokenProgram):
		return r, nil // classic SPL mint: no extensions
	case !owner.Equals(Token2022Program):
		return r, fmt.Errorf("owner %s is not a token program", owner)
	}
	if len(data) <= 165 {
		return r, nil // Token-2022 mint without extensions
	}
	if data[165] != 1 {
		return r, fmt.Errorf("account type %d is not a mint", data[165])
	}
	for i := 166; i+4 <= len(data); {
		t := binary.LittleEndian.Uint16(data[i:])
		l := int(binary.LittleEndian.Uint16(data[i+2:]))
		if t == 0 && l == 0 {
			break
		}
		r.Extensions = append(r.Extensions, t)
		switch t {
		case ExtTransferFeeConfig:
			r.TransferFee = true
		case ExtTransferHook:
			r.TransferHook = true
		}
		i += 4 + l
		if i > len(data) {
			return r, fmt.Errorf("extension %d overruns the account", t)
		}
	}
	return r, nil
}
