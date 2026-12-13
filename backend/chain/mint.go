// Package chain reads mainnet Solana accounts over read-only RPC (SPEC 3.2,
// CLAUDE.md invariant 9): mint accounts (mint authority, freeze authority,
// Token-2022 extensions) and DLMM lb_pair accounts (base fee, bin step).
// Nothing here sends a transaction.
package chain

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

// Token-2022 extension types (TLV list after byte 166, checked live).
const (
	ExtTransferFeeConfig = 1
	ExtTransferHook      = 14
)

// Mint is what the hard blocks and the rug surcharge read from a mint.
//
// Base layout (SPL Token and Token-2022 share it, 82 bytes):
// mint_authority COption<Pubkey> at 0 (u32 tag + 32 bytes), supply u64 at 36,
// decimals u8 at 44, is_initialized u8 at 45, freeze_authority COption<Pubkey>
// at 46 (u32 tag + 32 bytes). A Token-2022 mint with extensions is longer
// than 165 bytes: byte 165 is the account type (1 = mint) and the TLV list
// starts at 166: u16 type, u16 length, value.
type Mint struct {
	Mint            string    `json:"mint"`
	Owner           string    `json:"owner"`
	MintAuthority   string    `json:"mint_authority"`   // "" when none
	FreezeAuthority string    `json:"freeze_authority"` // "" when none
	Extensions      []uint16  `json:"extensions"`
	TransferFee     bool      `json:"transfer_fee"`
	TransferHook    bool      `json:"transfer_hook"`
	Source          string    `json:"source"`
	AsOf            time.Time `json:"as_of"`
}

func (m Mint) HasMintAuthority() bool   { return m.MintAuthority != "" }
func (m Mint) HasFreezeAuthority() bool { return m.FreezeAuthority != "" }

// Client is a small read-only JSON-RPC client with a 10-minute cache
// (SPEC 7: cache RPC reads for 10 minutes).
type Client struct {
	http *http.Client
	url  string
	ttl  time.Duration
	mu   sync.Mutex
	mint map[string]Mint
	pool map[string]LbPair
}

// New uses the given mainnet RPC URL, or MainnetRPC.
func New(url string) *Client {
	if url == "" {
		url = MainnetRPC
	}
	return &Client{http: &http.Client{Timeout: 15 * time.Second}, url: url, ttl: 10 * time.Minute,
		mint: map[string]Mint{}, pool: map[string]LbPair{}}
}

// Mint reads a mint account. fresh skips the cache (re-check before cosign).
func (c *Client) Mint(ctx context.Context, mint string, fresh bool) (Mint, error) {
	if !fresh {
		c.mu.Lock()
		r, ok := c.mint[mint]
		c.mu.Unlock()
		if ok && time.Since(r.AsOf) < c.ttl {
			return r, nil
		}
	}
	owner, data, err := c.account(ctx, mint)
	if err != nil {
		return Mint{}, fmt.Errorf("mainnet getAccountInfo %s: %w", mint, err)
	}
	r, err := ParseMint(owner, data)
	if err != nil {
		return Mint{}, fmt.Errorf("mint %s: %w", mint, err)
	}
	r.Mint = mint
	r.Source = "solana mainnet getAccountInfo " + mint
	r.AsOf = time.Now().UTC()
	c.mu.Lock()
	c.mint[mint] = r
	c.mu.Unlock()
	return r, nil
}

// ParseMint reads authorities and extensions from raw mint data.
func ParseMint(owner solana.PublicKey, data []byte) (Mint, error) {
	r := Mint{Owner: owner.String()}
	if !owner.Equals(TokenProgram) && !owner.Equals(Token2022Program) {
		return r, fmt.Errorf("owner %s is not a token program", owner)
	}
	if len(data) < 82 {
		return r, fmt.Errorf("mint data is %d bytes, want at least 82", len(data))
	}
	if data[45] != 1 {
		return r, fmt.Errorf("mint is not initialized")
	}
	var err error
	if r.MintAuthority, err = coption(data[0:36]); err != nil {
		return r, fmt.Errorf("mint_authority: %w", err)
	}
	if r.FreezeAuthority, err = coption(data[46:82]); err != nil {
		return r, fmt.Errorf("freeze_authority: %w", err)
	}
	if owner.Equals(TokenProgram) || len(data) <= 165 {
		return r, nil // classic SPL mint, or Token-2022 without extensions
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

// coption decodes a COption<Pubkey>: u32 tag (0 none, 1 some) + 32 bytes.
func coption(b []byte) (string, error) {
	switch binary.LittleEndian.Uint32(b) {
	case 0:
		return "", nil
	case 1:
		return solana.PublicKeyFromBytes(b[4:36]).String(), nil
	default:
		return "", fmt.Errorf("bad COption tag %d", binary.LittleEndian.Uint32(b))
	}
}

func (c *Client) account(ctx context.Context, addr string) (solana.PublicKey, []byte, error) {
	if _, err := solana.PublicKeyFromBase58(addr); err != nil {
		return solana.PublicKey{}, nil, err
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "getAccountInfo",
		"params": []any{addr, map[string]string{"encoding": "base64", "commitment": "confirmed"}}})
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
