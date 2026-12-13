package chain

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/gagliardetto/solana-go"
)

// DLMMProgram is Meteora's DLMM program on mainnet.
var DLMMProgram = solana.MustPublicKeyFromBase58("LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo")

// lbPairDiscriminator is the Anchor discriminator of LbPair, from the IDL in
// @meteora-ag/dlmm 1.9.14.
var lbPairDiscriminator = []byte{33, 11, 49, 98, 181, 101, 177, 13}

// LbPair layout (bytemuck, from the IDL in @meteora-ag/dlmm 1.9.14; SPEC 17):
//
//	0   discriminator [8]
//	8   StaticParameters (32 bytes): base_factor u16 @8, filter_period u16,
//	    decay_period u16, reduction_factor u16, variable_fee_control u32,
//	    max_volatility_accumulator u32, min_bin_id i32, max_bin_id i32,
//	    protocol_share u16 @32, base_fee_power_factor u8 @34, function_type u8,
//	    collect_fee_mode u8, _padding [3]
//	40  VariableParameters (32 bytes)
//	72  bump_seed [1], 73 bin_step_seed [2], 75 pair_type u8, 76 active_id i32,
//	80  bin_step u16
const (
	offBaseFactor     = 8
	offBaseFeePower   = 34
	offBinStep        = 80
	lbPairMinLen      = 82
	feePrecision      = 1e9 // FEE_PRECISION in the SDK
	lbPairSourcePrefx = "solana mainnet getAccountInfo "
)

// LbPair is the pool parameters the pricing reads (SPEC 6.5, 6.6).
type LbPair struct {
	Pool               string    `json:"pool"`
	BaseFactor         uint16    `json:"base_factor"`
	BaseFeePowerFactor uint8     `json:"base_fee_power_factor"`
	BinStep            uint16    `json:"bin_step"`
	Source             string    `json:"source"`
	AsOf               time.Time `json:"as_of"`
}

// BaseFee is the base fee as a fraction (0.003 = 0.3%). SDK getBaseFee:
// base_factor * bin_step * 10 * 10^base_fee_power_factor, over FEE_PRECISION.
func (p LbPair) BaseFee() float64 {
	f := float64(p.BaseFactor) * float64(p.BinStep) * 10
	for i := uint8(0); i < p.BaseFeePowerFactor; i++ {
		f *= 10
	}
	return f / feePrecision
}

// LbPair reads a DLMM pool account, cached 10 minutes.
func (c *Client) LbPair(ctx context.Context, pool string) (LbPair, error) {
	c.mu.Lock()
	r, ok := c.pool[pool]
	c.mu.Unlock()
	if ok && time.Since(r.AsOf) < c.ttl {
		return r, nil
	}
	owner, data, err := c.account(ctx, pool)
	if err != nil {
		return LbPair{}, fmt.Errorf("mainnet getAccountInfo %s: %w", pool, err)
	}
	r, err = ParseLbPair(owner, data)
	if err != nil {
		return LbPair{}, fmt.Errorf("lb_pair %s: %w", pool, err)
	}
	r.Pool = pool
	r.Source = lbPairSourcePrefx + pool
	r.AsOf = time.Now().UTC()
	c.mu.Lock()
	c.pool[pool] = r
	c.mu.Unlock()
	return r, nil
}

// ErrNotDLMM marks an account that is not a DLMM LbPair.
var ErrNotDLMM = errors.New("not a DLMM lb_pair account")

func IsNotDLMM(err error) bool { return errors.Is(err, ErrNotDLMM) }

func ParseLbPair(owner solana.PublicKey, data []byte) (LbPair, error) {
	if !owner.Equals(DLMMProgram) {
		return LbPair{}, fmt.Errorf("%w: owner %s is not the DLMM program", ErrNotDLMM, owner)
	}
	if len(data) < lbPairMinLen || !bytes.Equal(data[:8], lbPairDiscriminator) {
		return LbPair{}, fmt.Errorf("%w: wrong size or discriminator", ErrNotDLMM)
	}
	r := LbPair{
		BaseFactor:         binary.LittleEndian.Uint16(data[offBaseFactor:]),
		BaseFeePowerFactor: data[offBaseFeePower],
		BinStep:            binary.LittleEndian.Uint16(data[offBinStep:]),
	}
	if r.BinStep == 0 {
		return r, fmt.Errorf("bin_step is 0")
	}
	return r, nil
}
