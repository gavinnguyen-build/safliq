package chain

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gagliardetto/solana-go"
)

// MaxMultipleAccounts is the getMultipleAccounts limit per call (Solana RPC).
const MaxMultipleAccounts = 100

// LbPairSize is the LbPair account size, read live (SPEC 17).
const LbPairSize = 904

// Calls counts RPC requests sent, for the scan's cost log.
var Calls atomic.Int64

var maxAccountsRe = regexp.MustCompile(`maximum of (\d+) accounts`)

type rawAccount struct {
	Owner string   `json:"owner"`
	Data  []string `json:"data"`
}

// rpc posts one JSON-RPC request and decodes result into out. Errors never
// include the RPC URL, which may carry an API key.
func (c *Client) rpc(ctx context.Context, method string, params []any, out any) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	var raw []byte
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
		if err != nil {
			return errors.New("rpc: bad request")
		}
		req.Header.Set("content-type", "application/json")
		Calls.Add(1)
		resp, err := c.http.Do(req)
		if err != nil {
			if attempt < 2 {
				time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
				continue
			}
			return fmt.Errorf("rpc %s: request failed: %s", method, redact(err.Error(), c.url))
		}
		raw, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 3 {
			time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("rpc %s: HTTP %d: %.200s", method, resp.StatusCode, raw)
		}
		break
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("rpc %s: decode: %w", method, err)
	}
	if env.Error != nil {
		return fmt.Errorf("rpc %s: error %d: %s", method, env.Error.Code, env.Error.Message)
	}
	return json.Unmarshal(env.Result, out)
}

func redact(s, url string) string {
	if url == "" {
		return s
	}
	return string(bytes.ReplaceAll([]byte(s), []byte(url), []byte("<MAINNET_RPC_URL>")))
}

// multiple reads up to any number of accounts, 100 per call. A missing
// account has a nil entry.
// Some endpoints cap the batch below 100 (PublicNode's free endpoint: "A
// maximum of 10 accounts is allowed", checked 2026-12-13); the cap the RPC
// states is adopted and the call retried.
func (c *Client) multiple(ctx context.Context, addrs []string) (map[string]*rawAccount, error) {
	out := map[string]*rawAccount{}
	for i := 0; i < len(addrs); {
		size := int(c.batch.Load())
		if size <= 0 {
			size = MaxMultipleAccounts
		}
		chunk := addrs[i:min(i+size, len(addrs))]
		var res struct {
			Value []*rawAccount `json:"value"`
		}
		if err := c.rpc(ctx, "getMultipleAccounts", []any{chunk, map[string]string{"encoding": "base64", "commitment": "confirmed"}}, &res); err != nil {
			if m := maxAccountsRe.FindStringSubmatch(err.Error()); m != nil {
				if n, _ := strconv.Atoi(m[1]); n > 0 && n < size {
					c.batch.Store(int64(n))
					continue
				}
			}
			return nil, err
		}
		if len(res.Value) != len(chunk) {
			return nil, fmt.Errorf("getMultipleAccounts: %d results for %d addresses", len(res.Value), len(chunk))
		}
		for j, a := range chunk {
			out[a] = res.Value[j]
		}
		i += len(chunk)
	}
	return out, nil
}

func decode(a *rawAccount) (solana.PublicKey, []byte, error) {
	if a == nil || len(a.Data) == 0 {
		return solana.PublicKey{}, nil, errors.New("account not found")
	}
	owner, err := solana.PublicKeyFromBase58(a.Owner)
	if err != nil {
		return solana.PublicKey{}, nil, err
	}
	data, err := base64.StdEncoding.DecodeString(a.Data[0])
	return owner, data, err
}

// Mints reads many mint accounts (cached 10 minutes). Per-address errors
// are returned in errs; err is set only when the RPC call itself failed.
func (c *Client) Mints(ctx context.Context, mints []string) (map[string]Mint, map[string]error, error) {
	out, errs := map[string]Mint{}, map[string]error{}
	var need []string
	c.mu.Lock()
	for _, m := range mints {
		if r, ok := c.mint[m]; ok && time.Since(r.AsOf) < c.ttl {
			out[m] = r
		} else {
			need = append(need, m)
		}
	}
	c.mu.Unlock()
	accs, err := c.multiple(ctx, uniq(need))
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	for _, m := range need {
		owner, data, err := decode(accs[m])
		if err == nil {
			var r Mint
			if r, err = ParseMint(owner, data); err == nil {
				r.Mint, r.Source, r.AsOf = m, "solana mainnet getMultipleAccounts "+m, now
				out[m] = r
				c.mu.Lock()
				c.mint[m] = r
				c.mu.Unlock()
				continue
			}
		}
		errs[m] = fmt.Errorf("mint %s: %w", m, err)
	}
	return out, errs, nil
}

// LbPairs reads many DLMM pool accounts (cached 10 minutes). A pool whose
// account is not owned by the DLMM program gets an error in errs.
func (c *Client) LbPairs(ctx context.Context, pools []string) (map[string]LbPair, map[string]error, error) {
	out, errs := map[string]LbPair{}, map[string]error{}
	var need []string
	c.mu.Lock()
	for _, p := range pools {
		if r, ok := c.pool[p]; ok && time.Since(r.AsOf) < c.ttl {
			out[p] = r
		} else {
			need = append(need, p)
		}
	}
	c.mu.Unlock()
	accs, err := c.multiple(ctx, uniq(need))
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	for _, p := range need {
		owner, data, err := decode(accs[p])
		if err == nil {
			var r LbPair
			if r, err = ParseLbPair(owner, data); err == nil {
				r.Pool, r.Source, r.AsOf = p, "solana mainnet getMultipleAccounts "+p, now
				out[p] = r
				c.mu.Lock()
				c.pool[p] = r
				c.mu.Unlock()
				continue
			}
		}
		errs[p] = fmt.Errorf("lb_pair %s: %w", p, err)
	}
	return out, errs, nil
}

// PoolList is every DLMM lb_pair address, from getProgramAccounts.
type PoolList struct {
	Addresses []string  `json:"addresses"`
	FetchedAt time.Time `json:"fetched_at"`
	Source    string    `json:"source"`
}

// ListLbPairs returns every DLMM lb_pair address, cached to path: it is
// fetched once and reused (SPEC 7). Filters: dataSize 904 and the LbPair
// discriminator at offset 0; dataSlice length 0 so only pubkeys return.
func (c *Client) ListLbPairs(ctx context.Context, path string) (*PoolList, error) {
	if b, err := os.ReadFile(path); err == nil {
		var l PoolList
		if json.Unmarshal(b, &l) == nil && len(l.Addresses) > 0 {
			return &l, nil
		}
	}
	var res []struct {
		Pubkey string `json:"pubkey"`
	}
	params := []any{DLMMProgram.String(), map[string]any{
		"encoding":   "base64",
		"commitment": "confirmed",
		"dataSlice":  map[string]int{"offset": 0, "length": 0},
		"filters": []any{
			map[string]any{"dataSize": LbPairSize},
			map[string]any{"memcmp": map[string]any{"offset": 0, "bytes": base58(lbPairDiscriminator), "encoding": "base58"}},
		},
	}}
	long := &Client{http: &http.Client{Timeout: 5 * time.Minute}, url: c.url}
	if err := long.rpc(ctx, "getProgramAccounts", params, &res); err != nil {
		return nil, err
	}
	l := &PoolList{FetchedAt: time.Now().UTC(), Source: "solana mainnet getProgramAccounts " + DLMMProgram.String() + " (LbPair, dataSize 904)"}
	for _, r := range res {
		l.Addresses = append(l.Addresses, r.Pubkey)
	}
	if len(l.Addresses) == 0 {
		return nil, errors.New("getProgramAccounts returned no lb_pair accounts")
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	b, _ := json.Marshal(l)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return nil, err
	}
	return l, nil
}

// base58 encodes bytes (for the memcmp filter).
func base58(b []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	zeros := 0
	for zeros < len(b) && b[zeros] == 0 {
		zeros++
	}
	num := append([]byte(nil), b...)
	var out []byte
	for start := zeros; start < len(num); {
		rem := 0
		for i := start; i < len(num); i++ {
			v := rem*256 + int(num[i])
			num[i] = byte(v / 58)
			rem = v % 58
		}
		out = append(out, alphabet[rem])
		for start < len(num) && num[start] == 0 {
			start++
		}
	}
	for i := 0; i < zeros; i++ {
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
