// Package pyth reads the SOL/USD price from Pyth's on-chain price feed
// account on Solana (a PriceUpdateV2 account that Pyth keeps updated).
//
// Reading the account over RPC needs no API key and is the same data an
// on-chain program would read.
package pyth

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

const SolUsdFeedID = "ef0d8b6fda2ceba41da15d4095d1da392a0d2f8ed0c6c7bc0f4cfac8c280b56d"

var (
	// SolUsdAccount is Pyth's sponsored SOL/USD price feed account (shard 0),
	// present on both devnet and mainnet.
	SolUsdAccount = solana.MustPublicKeyFromBase58("7UVimffxr9ow1uXYxsr4LHAcV58mLzhmwaeKvJ1pjLiE")
	// ReceiverProgram owns every Pyth PriceUpdateV2 account.
	ReceiverProgram = solana.MustPublicKeyFromBase58("rec5EKMGg6MxZYaMdyBfgwp4d5rB9T1VQH5pJv5LtFJ")
)

// Limits a price must meet before the keeper will use it.
const (
	MaxAge      = 60 * time.Second // Pyth's devnet SOL/USD account normally updates every 5-15s
	MaxConfFrac = 0.02             // reject if the confidence interval is wider than 2% of price
)

type Client struct {
	RPCs    []*rpc.Client
	Account solana.PublicKey
}

// New reads Pyth from the given RPCs in order, falling back to the next one
// when a call fails. Empty URLs are skipped; with none, devnet is used.
func New(rpcURLs ...string) *Client {
	c := &Client{Account: SolUsdAccount}
	seen := map[string]bool{}
	for _, u := range rpcURLs {
		if u != "" && !seen[u] {
			seen[u] = true
			c.RPCs = append(c.RPCs, rpc.New(u))
		}
	}
	if len(c.RPCs) == 0 {
		c.RPCs = []*rpc.Client{rpc.New(rpc.DevNet_RPC)}
	}
	return c
}

type Price struct {
	// Micro is the price with 6 decimals ($182.50 = 182_500_000).
	Micro uint64
	// ConfMicro is Pyth's confidence interval with 6 decimals.
	ConfMicro   uint64
	PublishTime time.Time
}

// Check reports why a price should not be used: too old or too uncertain.
func (p Price) Check(now time.Time) error {
	if age := now.Sub(p.PublishTime); age > MaxAge {
		return fmt.Errorf("pyth: price is %s old (max %s)", age.Round(time.Second), MaxAge)
	}
	if float64(p.ConfMicro) > float64(p.Micro)*MaxConfFrac {
		return fmt.Errorf("pyth: confidence ±%d is wider than %.0f%% of price", p.ConfMicro, MaxConfFrac*100)
	}
	return nil
}

// SolUsd reads, decodes and sanity-checks the SOL/USD account, trying each
// RPC in turn.
func (c *Client) SolUsd(ctx context.Context) (Price, error) {
	var errs []error
	for _, r := range c.RPCs {
		p, err := c.read(ctx, r)
		if err == nil {
			return p, nil
		}
		errs = append(errs, err)
	}
	return Price{}, errors.Join(errs...)
}

func (c *Client) read(ctx context.Context, r *rpc.Client) (Price, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	info, err := r.GetAccountInfoWithOpts(ctx, c.Account, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		return Price{}, fmt.Errorf("pyth: %w", err)
	}
	if !info.Value.Owner.Equals(ReceiverProgram) {
		return Price{}, fmt.Errorf("pyth: account owner %s is not the Pyth receiver", info.Value.Owner)
	}
	p, err := Decode(info.Value.Data.GetBinary())
	if err != nil {
		return Price{}, err
	}
	return p, p.Check(time.Now())
}

// Decode parses a PriceUpdateV2 account:
//
//	8 discriminator | 32 write authority | verification level (1 or 2 bytes)
//	| 32 feed id | i64 price | u64 conf | i32 exponent | i64 publish time | ...
func Decode(d []byte) (Price, error) {
	o := 8 + 32
	if len(d) < o+2 {
		return Price{}, errors.New("pyth: account too short")
	}
	if d[o] == 0 { // Partial { num_signatures: u8 }
		o += 2
	} else { // Full
		o++
	}
	if len(d) < o+32+8+8+4+8 {
		return Price{}, errors.New("pyth: account too short")
	}
	if hex.EncodeToString(d[o:o+32]) != SolUsdFeedID {
		return Price{}, errors.New("pyth: not the SOL/USD feed")
	}
	o += 32
	raw := int64(binary.LittleEndian.Uint64(d[o:]))
	o += 8
	conf := int64(binary.LittleEndian.Uint64(d[o:]))
	o += 8
	expo := int32(binary.LittleEndian.Uint32(d[o:]))
	o += 4
	publish := int64(binary.LittleEndian.Uint64(d[o:]))
	if raw <= 0 {
		return Price{}, fmt.Errorf("pyth: bad price %d", raw)
	}
	return Price{
		Micro:       rescale(raw, int(expo), -6),
		ConfMicro:   rescale(conf, int(expo), -6),
		PublishTime: time.Unix(publish, 0),
	}, nil
}

// rescale converts raw*10^expo into an integer with the given target exponent.
func rescale(raw int64, expo, target int) uint64 {
	v := new(big.Int).SetInt64(raw)
	shift := expo - target
	ten := big.NewInt(10)
	if shift > 0 {
		v.Mul(v, new(big.Int).Exp(ten, big.NewInt(int64(shift)), nil))
	} else if shift < 0 {
		v.Quo(v, new(big.Int).Exp(ten, big.NewInt(int64(-shift)), nil))
	}
	return v.Uint64()
}
