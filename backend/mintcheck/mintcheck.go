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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"
)

// MainnetRPC is the default read-only endpoint. api.mainnet-beta.solana.com
// answers Go clients with HTTP 403 "Your IP or provider is blocked from this
// endpoint" (it accepts curl from the same machine; checked 2026-12-13), so
// the default is PublicNode's free endpoint. Override with MAINNET_RPC_URL.
const MainnetRPC = "https://solana-rpc.publicnode.com"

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
	http *http.Client
	url  string
	mu   sync.Mutex
	ttl  time.Duration
	m    map[string]Result
}

// New uses the given mainnet RPC URL, or the public mainnet endpoint.
func New(url string) *Checker {
	if url == "" {
		url = MainnetRPC
	}
	return &Checker{http: &http.Client{Timeout: 15 * time.Second}, url: url, ttl: 10 * time.Minute, m: map[string]Result{}}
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
	owner, data, err := c.getAccount(ctx, mint)
	if err != nil {
		return Result{}, fmt.Errorf("mainnet getAccountInfo %s: %w", mint, err)
	}
	r, err := Parse(owner, data)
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

func (c *Checker) getAccount(ctx context.Context, mint string) (solana.PublicKey, []byte, error) {
	if _, err := solana.PublicKeyFromBase58(mint); err != nil {
		return solana.PublicKey{}, nil, err
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "getAccountInfo",
		"params": []any{mint, map[string]string{"encoding": "base64", "commitment": "confirmed"}}})
	var resp *http.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
		if rerr != nil {
			return solana.PublicKey{}, nil, rerr
		}
		req.Header.Set("content-type", "application/json")
		resp, err = c.http.Do(req)
		if err == nil && resp.StatusCode == http.StatusTooManyRequests {
			resp.Body.Close()
			err = fmt.Errorf("HTTP 429")
			time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
			continue
		}
		break
	}
	if err != nil {
		return solana.PublicKey{}, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return solana.PublicKey{}, nil, fmt.Errorf("HTTP %d: %.200s", resp.StatusCode, raw)
	}
	var out struct {
		Result *struct {
			Value *struct {
				Owner string   `json:"owner"`
				Data  []string `json:"data"`
			} `json:"value"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return solana.PublicKey{}, nil, err
	}
	if out.Error != nil {
		return solana.PublicKey{}, nil, fmt.Errorf("rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	if out.Result == nil || out.Result.Value == nil || len(out.Result.Value.Data) == 0 {
		return solana.PublicKey{}, nil, fmt.Errorf("account not found")
	}
	owner, err := solana.PublicKeyFromBase58(out.Result.Value.Owner)
	if err != nil {
		return solana.PublicKey{}, nil, err
	}
	data, err := base64.StdEncoding.DecodeString(out.Result.Value.Data[0])
	return owner, data, err
}
