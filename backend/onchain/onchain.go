// Package onchain builds instructions for, and decodes the accounts of, the
// Safliq program (programs/safliq, SPEC 8). Layouts follow the Anchor (Borsh)
// field order of the Rust structs; discriminators are sha256("account:<Name>")
// and sha256("global:<ix_name>").
package onchain

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/gagliardetto/solana-go"
)

var (
	TokenProgram  = solana.TokenProgramID
	SystemProgram = solana.SystemProgramID
	DLMMProgram   = solana.MustPublicKeyFromBase58("LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo")
)

const (
	StatusActive  = 0
	StatusPaid    = 1
	StatusExpired = 2
	StatusVoid    = 3

	RoundOpen     = 0
	RoundSettled  = 1
	RoundNoWinner = 2
	RoundVoid     = 3

	RoundGrid  = 900
	RoundPhase = 900
	ExpiryGrid = 300
	PriceScale = 1e12
)

func disc(ns, name string) []byte {
	h := sha256.Sum256([]byte(ns + ":" + name))
	return h[:8]
}

// Addresses are the program's fixed PDAs.
type Addresses struct {
	Program, VaultState, UsdcMint, ShareMint, Vault, Escrow, Treasury solana.PublicKey
}

func Derive(program solana.PublicKey) Addresses {
	a := Addresses{Program: program}
	for _, p := range []struct {
		seed string
		dst  *solana.PublicKey
	}{{"vault_state", &a.VaultState}, {"usdc_mint", &a.UsdcMint}, {"share_mint", &a.ShareMint}, {"vault", &a.Vault}, {"escrow", &a.Escrow}, {"treasury", &a.Treasury}} {
		*p.dst, _, _ = solana.FindProgramAddress([][]byte{[]byte(p.seed)}, program)
	}
	return a
}

func le64(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }
func le32(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
func le16(v uint16) []byte { b := make([]byte, 2); binary.LittleEndian.PutUint16(b, v); return b }

func (a Addresses) pda(seeds ...[]byte) solana.PublicKey {
	k, _, _ := solana.FindProgramAddress(seeds, a.Program)
	return k
}
func (a Addresses) Market(mainnetPool solana.PublicKey) solana.PublicKey {
	return a.pda([]byte("market"), mainnetPool[:])
}
func (a Addresses) Settlement(market solana.PublicKey, expiry int64) solana.PublicKey {
	return a.pda([]byte("settle"), market[:], le64(uint64(expiry)))
}
func (a Addresses) Cover(id uint64) solana.PublicKey { return a.pda([]byte("cover"), le64(id)) }
func (a Addresses) Round(mint solana.PublicKey, open int64) solana.PublicKey {
	return a.pda([]byte("round"), mint[:], le64(uint64(open)))
}
func (a Addresses) Bet(round, owner solana.PublicKey, rng uint8) solana.PublicKey {
	return a.pda([]byte("bet"), round[:], owner[:], []byte{rng})
}

// ATA is the associated token account of owner for mint.
func ATA(owner, mint solana.PublicKey) solana.PublicKey {
	k, _, _ := solana.FindAssociatedTokenAddress(owner, mint)
	return k
}

// ---------------------------------------------------------------- instructions

func ix(a Addresses, name string, metas solana.AccountMetaSlice, args ...[]byte) solana.Instruction {
	data := disc("global", name)
	for _, x := range args {
		data = append(data, x...)
	}
	return solana.NewInstruction(a.Program, metas, data)
}

func UpdatePrice(a Addresses, oracle, market solana.PublicKey, price uint64) solana.Instruction {
	return ix(a, "update_price", solana.AccountMetaSlice{solana.Meta(oracle).SIGNER(), solana.Meta(a.VaultState), solana.Meta(market).WRITE()}, le64(price))
}

func PostSettlementPrice(a Addresses, oracle, market solana.PublicKey, expiry int64, price uint64) solana.Instruction {
	return ix(a, "post_settlement_price", solana.AccountMetaSlice{
		solana.Meta(oracle).SIGNER().WRITE(), solana.Meta(a.VaultState), solana.Meta(market), solana.Meta(a.Settlement(market, expiry)).WRITE(), solana.Meta(SystemProgram),
	}, le64(uint64(expiry)), le64(price))
}

func SettleCover(a Addresses, cranker solana.PublicKey, c Cover) solana.Instruction {
	return ix(a, "settle_cover", solana.AccountMetaSlice{
		solana.Meta(cranker).SIGNER(), solana.Meta(a.VaultState).WRITE(), solana.Meta(c.Market).WRITE(), solana.Meta(a.Settlement(c.Market, c.ExpiryTS)),
		solana.Meta(a.Cover(c.ID)).WRITE(), solana.Meta(c.Position), solana.Meta(a.Vault).WRITE(), solana.Meta(ATA(c.Owner, a.UsdcMint)).WRITE(), solana.Meta(TokenProgram),
	})
}

func InitRound(a Addresses, oracle, mint solana.PublicKey, open int64, edges [7]uint64) solana.Instruction {
	e := make([]byte, 0, 56)
	for _, x := range edges {
		e = append(e, le64(x)...)
	}
	return ix(a, "init_round", solana.AccountMetaSlice{
		solana.Meta(oracle).SIGNER().WRITE(), solana.Meta(a.VaultState), solana.Meta(a.Round(mint, open)).WRITE(), solana.Meta(SystemProgram),
	}, mint[:], le64(uint64(open)), e)
}

func PostRoundPrice(a Addresses, oracle, round solana.PublicKey, price uint64) solana.Instruction {
	return ix(a, "post_round_price", solana.AccountMetaSlice{solana.Meta(oracle).SIGNER(), solana.Meta(a.VaultState), solana.Meta(round).WRITE()}, le64(price))
}

func SettleRound(a Addresses, cranker, round solana.PublicKey) solana.Instruction {
	return ix(a, "settle_round", solana.AccountMetaSlice{
		solana.Meta(cranker).SIGNER(), solana.Meta(a.VaultState).WRITE(), solana.Meta(round).WRITE(), solana.Meta(a.Escrow).WRITE(), solana.Meta(a.Vault).WRITE(), solana.Meta(TokenProgram),
	})
}

func PlaceBet(a Addresses, user, round solana.PublicKey, rng uint8, amount uint64) solana.Instruction {
	return ix(a, "place_bet", solana.AccountMetaSlice{
		solana.Meta(user).SIGNER().WRITE(), solana.Meta(a.VaultState).WRITE(), solana.Meta(round).WRITE(), solana.Meta(a.Bet(round, user, rng)).WRITE(),
		solana.Meta(a.Escrow).WRITE(), solana.Meta(ATA(user, a.UsdcMint)).WRITE(), solana.Meta(TokenProgram), solana.Meta(SystemProgram),
	}, []byte{rng}, le64(amount))
}

func Claim(a Addresses, owner, round solana.PublicKey, rng uint8) solana.Instruction {
	return ix(a, "claim", solana.AccountMetaSlice{
		solana.Meta(owner).SIGNER(), solana.Meta(a.VaultState).WRITE(), solana.Meta(round).WRITE(), solana.Meta(a.Bet(round, owner, rng)).WRITE(),
		solana.Meta(a.Escrow).WRITE(), solana.Meta(a.Vault).WRITE(), solana.Meta(ATA(owner, a.UsdcMint)).WRITE(), solana.Meta(TokenProgram),
	})
}

func SetMarket(a Addresses, admin, market solana.PublicKey, tier uint8, maxTenor uint32, maxCoverage uint64, enabled bool) solana.Instruction {
	en := byte(0)
	if enabled {
		en = 1
	}
	return ix(a, "set_market", solana.AccountMetaSlice{solana.Meta(admin).SIGNER(), solana.Meta(a.VaultState), solana.Meta(market).WRITE()},
		[]byte{tier}, le32(maxTenor), le64(maxCoverage), []byte{en})
}

// BuyCoverArgs are the buy_cover arguments (SPEC 8.5), decoded from a
// user-signed transaction so /api/submit can compare them with the quote.
type BuyCoverArgs struct {
	CBps       uint16
	TenorSecs  uint32
	V0         uint64
	Curve      [16]uint32
	EntryPrice uint64
	ExpiryTS   int64
	Premium    uint64
	Subsidy    uint64
}

var BuyCoverDisc = disc("global", "buy_cover")

func DecodeBuyCover(data []byte) (BuyCoverArgs, error) {
	var b BuyCoverArgs
	if len(data) != 8+2+4+8+64+8+8+8+8 || string(data[:8]) != string(BuyCoverDisc) {
		return b, errors.New("not a buy_cover instruction")
	}
	r := reader{b: data[8:]}
	b.CBps = r.u16()
	b.TenorSecs = r.u32()
	b.V0 = r.u64()
	for i := range b.Curve {
		b.Curve[i] = r.u32()
	}
	b.EntryPrice = r.u64()
	b.ExpiryTS = r.i64()
	b.Premium = r.u64()
	b.Subsidy = r.u64()
	return b, r.err
}

// BuyCover builds the instruction (used by tests and the e2e script).
func BuyCover(a Addresses, user, quoter, market, position solana.PublicKey, coverID uint64, b BuyCoverArgs) solana.Instruction {
	cv := make([]byte, 0, 64)
	for _, x := range b.Curve {
		cv = append(cv, le32(x)...)
	}
	return ix(a, "buy_cover", solana.AccountMetaSlice{
		solana.Meta(user).SIGNER().WRITE(), solana.Meta(quoter).SIGNER(), solana.Meta(a.VaultState).WRITE(), solana.Meta(market).WRITE(), solana.Meta(position),
		solana.Meta(a.Vault).WRITE(), solana.Meta(a.Treasury).WRITE(), solana.Meta(ATA(user, a.UsdcMint)).WRITE(), solana.Meta(a.Cover(coverID)).WRITE(),
		solana.Meta(TokenProgram), solana.Meta(SystemProgram),
	}, le16(b.CBps), le32(b.TenorSecs), le64(b.V0), cv, le64(b.EntryPrice), le64(uint64(b.ExpiryTS)), le64(b.Premium), le64(b.Subsidy))
}

// ---------------------------------------------------------------- accounts

type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil || len(r.b) < n {
		r.err = errors.New("short account data")
		return make([]byte, n)
	}
	x := r.b[:n]
	r.b = r.b[n:]
	return x
}
func (r *reader) pk() solana.PublicKey { return solana.PublicKeyFromBytes(r.take(32)) }
func (r *reader) u8() uint8            { return r.take(1)[0] }
func (r *reader) b1() bool             { return r.u8() != 0 }
func (r *reader) u16() uint16          { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *reader) u32() uint32          { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *reader) u64() uint64          { return binary.LittleEndian.Uint64(r.take(8)) }
func (r *reader) i64() int64           { return int64(r.u64()) }

func body(data []byte, name string) (*reader, error) {
	d := disc("account", name)
	if len(data) < 8 || string(data[:8]) != string(d) {
		return nil, fmt.Errorf("not a %s account", name)
	}
	return &reader{b: data[8:]}, nil
}

// AccountDisc returns the discriminator of an account type, for filters.
func AccountDisc(name string) []byte { return disc("account", name) }

type VaultState struct {
	Admin, Oracle, Quoter, Bot, UsdcMint, ShareMint, Vault, Escrow, Treasury solana.PublicKey
	PerMarketCapBps                                                          uint16
	Locked, RakeBalance, EscrowOwed                                          uint64
	PremiumsTotal, FeesTotal, RakeTotal, SubsidiesTotal, PayoutsTotal        uint64
	CoverCount                                                               uint64
}

func DecodeVaultState(data []byte) (VaultState, error) {
	r, err := body(data, "VaultState")
	if err != nil {
		return VaultState{}, err
	}
	v := VaultState{Admin: r.pk(), Oracle: r.pk(), Quoter: r.pk(), Bot: r.pk(), UsdcMint: r.pk(), ShareMint: r.pk(), Vault: r.pk(), Escrow: r.pk(), Treasury: r.pk()}
	v.PerMarketCapBps = r.u16()
	v.Locked, v.RakeBalance, v.EscrowOwed = r.u64(), r.u64(), r.u64()
	v.PremiumsTotal, v.FeesTotal, v.RakeTotal, v.SubsidiesTotal, v.PayoutsTotal = r.u64(), r.u64(), r.u64(), r.u64(), r.u64()
	v.CoverCount = r.u64()
	return v, r.err
}

type Market struct {
	Address                        solana.PublicKey
	MainnetPool, LbPair, TokenMint solana.PublicKey
	LastPrice                      uint64
	LastPriceTS                    int64
	Locked, MaxCoverage            uint64
	Enabled, Replay                bool
	Tier                           uint8
	MaxTenorSecs                   uint32
}

func DecodeMarket(addr solana.PublicKey, data []byte) (Market, error) {
	r, err := body(data, "Market")
	if err != nil {
		return Market{}, err
	}
	m := Market{Address: addr, MainnetPool: r.pk(), LbPair: r.pk(), TokenMint: r.pk()}
	m.LastPrice, m.LastPriceTS = r.u64(), r.i64()
	m.Locked, m.MaxCoverage = r.u64(), r.u64()
	m.Enabled, m.Replay = r.b1(), r.b1()
	m.Tier, m.MaxTenorSecs = r.u8(), r.u32()
	return m, r.err
}

type Cover struct {
	Address                 solana.PublicKey
	ID                      uint64
	Owner, Market, Position solana.PublicKey
	EntryPrice              uint64
	CBps                    uint16
	V0, Coverage            uint64
	Curve                   [16]uint32
	Premium, Subsidy        uint64
	TenorSecs               uint32
	ExpiryTS, CreatedAt     int64
	Status                  uint8
	Payout                  uint64
}

func DecodeCover(addr solana.PublicKey, data []byte) (Cover, error) {
	r, err := body(data, "Cover")
	if err != nil {
		return Cover{}, err
	}
	c := Cover{Address: addr, ID: r.u64(), Owner: r.pk(), Market: r.pk(), Position: r.pk()}
	c.EntryPrice, c.CBps, c.V0, c.Coverage = r.u64(), r.u16(), r.u64(), r.u64()
	for i := range c.Curve {
		c.Curve[i] = r.u32()
	}
	c.Premium, c.Subsidy, c.TenorSecs = r.u64(), r.u64(), r.u32()
	c.ExpiryTS, c.CreatedAt, c.Status, c.Payout = r.i64(), r.i64(), r.u8(), r.u64()
	return c, r.err
}

type Round struct {
	Address                           solana.PublicKey
	TokenMint                         solana.PublicKey
	OpenTS, LockTS, CloseTS           int64
	Edges                             [7]uint64
	Totals                            [8]uint64
	Counts                            [8]uint32
	Status                            uint8
	Price                             uint64
	PricePostedAt                     int64
	Winner                            uint8
	Losing, Winning, Rake, Owed, Paid uint64
	Claims                            uint32
}

func DecodeRound(addr solana.PublicKey, data []byte) (Round, error) {
	r, err := body(data, "Round")
	if err != nil {
		return Round{}, err
	}
	x := Round{Address: addr, TokenMint: r.pk(), OpenTS: r.i64(), LockTS: r.i64(), CloseTS: r.i64()}
	for i := range x.Edges {
		x.Edges[i] = r.u64()
	}
	for i := range x.Totals {
		x.Totals[i] = r.u64()
	}
	for i := range x.Counts {
		x.Counts[i] = r.u32()
	}
	x.Status, x.Price, x.PricePostedAt, x.Winner = r.u8(), r.u64(), r.i64(), r.u8()
	x.Losing, x.Winning, x.Rake, x.Owed, x.Paid = r.u64(), r.u64(), r.u64(), r.u64(), r.u64()
	x.Claims = r.u32()
	return x, r.err
}

type Bet struct {
	Address      solana.PublicKey
	Owner, Round solana.PublicKey
	Range        uint8
	Amount       uint64
	Claimed, Bot bool
}

func DecodeBet(addr solana.PublicKey, data []byte) (Bet, error) {
	r, err := body(data, "Bet")
	if err != nil {
		return Bet{}, err
	}
	b := Bet{Address: addr, Owner: r.pk(), Round: r.pk(), Range: r.u8(), Amount: r.u64(), Claimed: r.b1(), Bot: r.b1()}
	return b, r.err
}

type SettlementPrice struct {
	Market   solana.PublicKey
	ExpiryTS int64
	Price    uint64
	PostedAt int64
}

func DecodeSettlementPrice(data []byte) (SettlementPrice, error) {
	r, err := body(data, "SettlementPrice")
	if err != nil {
		return SettlementPrice{}, err
	}
	return SettlementPrice{Market: r.pk(), ExpiryTS: r.i64(), Price: r.u64(), PostedAt: r.i64()}, r.err
}

// RangeOf mirrors the program: 0 below edge 0, i for edge[i-1] <= P < edge[i].
func RangeOf(edges [7]uint64, price uint64) uint8 {
	n := uint8(0)
	for _, e := range edges {
		if price >= e {
			n++
		} else {
			break
		}
	}
	return n
}
