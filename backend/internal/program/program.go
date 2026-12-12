// Package program builds instructions for, and decodes accounts of, the
// Parachute Anchor program.
package program

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/gagliardetto/solana-go"
)

const (
	DirectionBelow = 0
	DirectionAbove = 1

	StatusActive  = 0
	StatusPaid    = 1
	StatusExpired = 2

	// CoverSize is the on-chain size of a Cover account, discriminator included.
	CoverSize = 8 + 8 + 32 + 8 + 1 + 8 + 8 + 8 + 8 + 8 + 1 + 1
)

func discriminator(namespace, name string) []byte {
	h := sha256.Sum256([]byte(namespace + ":" + name))
	return h[:8]
}

var (
	ConfigDiscriminator = discriminator("account", "Config")
	CoverDiscriminator  = discriminator("account", "Cover")
)

// Addresses holds the program's PDAs.
type Addresses struct {
	Program   solana.PublicKey
	Config    solana.PublicKey
	UsdcMint  solana.PublicKey
	ShareMint solana.PublicKey
	Vault     solana.PublicKey
}

func Derive(programID solana.PublicKey) (Addresses, error) {
	a := Addresses{Program: programID}
	var err error
	for _, p := range []struct {
		seed string
		dst  *solana.PublicKey
	}{
		{"config", &a.Config},
		{"usdc_mint", &a.UsdcMint},
		{"share_mint", &a.ShareMint},
		{"vault", &a.Vault},
	} {
		*p.dst, _, err = solana.FindProgramAddress([][]byte{[]byte(p.seed)}, programID)
		if err != nil {
			return a, fmt.Errorf("derive %s: %w", p.seed, err)
		}
	}
	return a, nil
}

func CoverAddress(programID solana.PublicKey, id uint64) (solana.PublicKey, error) {
	idb := make([]byte, 8)
	binary.LittleEndian.PutUint64(idb, id)
	pk, _, err := solana.FindProgramAddress([][]byte{[]byte("cover"), idb}, programID)
	return pk, err
}

// ------------------------------------------------------------ instructions

func UpdatePrice(a Addresses, oracle solana.PublicKey, price uint64) solana.Instruction {
	data := append(discriminator("global", "update_price"), u64(price)...)
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(oracle).SIGNER(),
		solana.Meta(a.Config).WRITE(),
	}, data)
}

func SettleCover(a Addresses, cranker solana.PublicKey, cover Cover) (solana.Instruction, error) {
	ownerUsdc, _, err := solana.FindAssociatedTokenAddress(cover.Owner, a.UsdcMint)
	if err != nil {
		return nil, err
	}
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(cranker).SIGNER(),
		solana.Meta(a.Config).WRITE(),
		solana.Meta(a.UsdcMint),
		solana.Meta(a.Vault).WRITE(),
		solana.Meta(cover.Address).WRITE(),
		solana.Meta(ownerUsdc).WRITE(),
		solana.Meta(solana.TokenProgramID),
	}, discriminator("global", "settle_cover")), nil
}

// SettleCoverPyth pays a cover using Pyth's on-chain price account; the
// program checks that account itself, so the payout does not rely on the
// keeper's pushed price.
func SettleCoverPyth(a Addresses, cranker solana.PublicKey, cover Cover, priceUpdate solana.PublicKey) (solana.Instruction, error) {
	ownerUsdc, _, err := solana.FindAssociatedTokenAddress(cover.Owner, a.UsdcMint)
	if err != nil {
		return nil, err
	}
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(cranker).SIGNER(),
		solana.Meta(a.Config).WRITE(),
		solana.Meta(a.UsdcMint),
		solana.Meta(a.Vault).WRITE(),
		solana.Meta(cover.Address).WRITE(),
		solana.Meta(ownerUsdc).WRITE(),
		solana.Meta(priceUpdate),
		solana.Meta(solana.TokenProgramID),
	}, discriminator("global", "settle_cover_pyth")), nil
}

func SetParams(a Addresses, admin, oracle solana.PublicKey, feeBps, sigmaBps, maxUtilBps uint16) solana.Instruction {
	data := discriminator("global", "set_params")
	data = append(data, oracle.Bytes()...)
	data = append(data, u16(feeBps)...)
	data = append(data, u16(sigmaBps)...)
	data = append(data, u16(maxUtilBps)...)
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(admin).SIGNER(),
		solana.Meta(a.Config).WRITE(),
	}, data)
}

func ClaimFees(a Addresses, admin solana.PublicKey) (solana.Instruction, error) {
	adminUsdc, _, err := solana.FindAssociatedTokenAddress(admin, a.UsdcMint)
	if err != nil {
		return nil, err
	}
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(admin).SIGNER(),
		solana.Meta(a.Config).WRITE(),
		solana.Meta(a.UsdcMint),
		solana.Meta(a.Vault).WRITE(),
		solana.Meta(adminUsdc).WRITE(),
		solana.Meta(solana.TokenProgramID),
	}, discriminator("global", "claim_fees")), nil
}

func ExpireCover(a Addresses, cranker solana.PublicKey, cover Cover) solana.Instruction {
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(cranker).SIGNER(),
		solana.Meta(a.Config).WRITE(),
		solana.Meta(cover.Address).WRITE(),
	}, discriminator("global", "expire_cover"))
}

var (
	SysvarRentID           = solana.SysVarRentPubkey
	AssociatedTokenProgram = solana.SPLAssociatedTokenAccountProgramID
)

func Initialize(a Addresses, admin, oracle solana.PublicKey, feeBps, sigmaBps, maxUtilBps uint16) solana.Instruction {
	data := discriminator("global", "initialize")
	data = append(data, oracle.Bytes()...)
	data = append(data, u16(feeBps)...)
	data = append(data, u16(sigmaBps)...)
	data = append(data, u16(maxUtilBps)...)
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(admin).WRITE().SIGNER(),
		solana.Meta(a.Config).WRITE(),
		solana.Meta(a.UsdcMint).WRITE(),
		solana.Meta(a.ShareMint).WRITE(),
		solana.Meta(a.Vault).WRITE(),
		solana.Meta(solana.TokenProgramID),
		solana.Meta(solana.SystemProgramID),
		solana.Meta(SysvarRentID),
	}, data)
}

func Faucet(a Addresses, user solana.PublicKey, amount uint64) (solana.Instruction, error) {
	ata, _, err := solana.FindAssociatedTokenAddress(user, a.UsdcMint)
	if err != nil {
		return nil, err
	}
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(user).WRITE().SIGNER(),
		solana.Meta(a.Config),
		solana.Meta(a.UsdcMint).WRITE(),
		solana.Meta(ata).WRITE(),
		solana.Meta(solana.TokenProgramID),
		solana.Meta(AssociatedTokenProgram),
		solana.Meta(solana.SystemProgramID),
	}, append(discriminator("global", "faucet"), u64(amount)...)), nil
}

func Deposit(a Addresses, user solana.PublicKey, amount uint64) (solana.Instruction, error) {
	usdc, _, err := solana.FindAssociatedTokenAddress(user, a.UsdcMint)
	if err != nil {
		return nil, err
	}
	shares, _, err := solana.FindAssociatedTokenAddress(user, a.ShareMint)
	if err != nil {
		return nil, err
	}
	return solana.NewInstruction(a.Program, solana.AccountMetaSlice{
		solana.Meta(user).WRITE().SIGNER(),
		solana.Meta(a.Config),
		solana.Meta(a.UsdcMint),
		solana.Meta(a.ShareMint).WRITE(),
		solana.Meta(a.Vault).WRITE(),
		solana.Meta(usdc).WRITE(),
		solana.Meta(shares).WRITE(),
		solana.Meta(solana.TokenProgramID),
		solana.Meta(AssociatedTokenProgram),
		solana.Meta(solana.SystemProgramID),
	}, append(discriminator("global", "deposit"), u64(amount)...)), nil
}

func u16(v uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return b
}

func u64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

// ---------------------------------------------------------------- accounts

type Config struct {
	Admin           solana.PublicKey `json:"admin"`
	OracleAuthority solana.PublicKey `json:"oracleAuthority"`
	UsdcMint        solana.PublicKey `json:"usdcMint"`
	ShareMint       solana.PublicKey `json:"shareMint"`
	Vault           solana.PublicKey `json:"vault"`
	FeeBps          uint16           `json:"feeBps"`
	SigmaBps        uint16           `json:"sigmaBps"`
	MaxUtilBps      uint16           `json:"maxUtilBps"`
	Price           uint64           `json:"price"`
	PriceUpdatedAt  int64            `json:"priceUpdatedAt"`
	TotalLocked     uint64           `json:"totalLocked"`
	PlatformFees    uint64           `json:"platformFees"`
	CoverCount      uint64           `json:"coverCount"`
}

type Cover struct {
	Address        solana.PublicKey `json:"address"`
	ID             uint64           `json:"id"`
	Owner          solana.PublicKey `json:"owner"`
	Strike         uint64           `json:"strike"`
	Direction      uint8            `json:"direction"`
	Coverage       uint64           `json:"coverage"`
	Premium        uint64           `json:"premium"`
	SpotAtPurchase uint64           `json:"spotAtPurchase"`
	CreatedAt      int64            `json:"createdAt"`
	ExpiresAt      int64            `json:"expiresAt"`
	Status         uint8            `json:"status"`
}

// Touched reports whether price has reached the cover's strike.
func (c Cover) Touched(price uint64) bool {
	if c.Direction == DirectionBelow {
		return price <= c.Strike
	}
	return price >= c.Strike
}

type reader struct {
	b   []byte
	off int
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return make([]byte, n)
	}
	if r.off+n > len(r.b) {
		r.err = errors.New("account data too short")
		return make([]byte, n)
	}
	out := r.b[r.off : r.off+n]
	r.off += n
	return out
}
func (r *reader) pk() solana.PublicKey { return solana.PublicKeyFromBytes(r.take(32)) }
func (r *reader) u8() uint8            { return r.take(1)[0] }
func (r *reader) u16() uint16          { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *reader) u64() uint64          { return binary.LittleEndian.Uint64(r.take(8)) }
func (r *reader) i64() int64           { return int64(r.u64()) }

func checkDisc(data, want []byte) error {
	if len(data) < 8 || string(data[:8]) != string(want) {
		return errors.New("wrong account discriminator")
	}
	return nil
}

func DecodeConfig(data []byte) (Config, error) {
	if err := checkDisc(data, ConfigDiscriminator); err != nil {
		return Config{}, err
	}
	r := &reader{b: data, off: 8}
	c := Config{
		Admin:           r.pk(),
		OracleAuthority: r.pk(),
		UsdcMint:        r.pk(),
		ShareMint:       r.pk(),
		Vault:           r.pk(),
		FeeBps:          r.u16(),
		SigmaBps:        r.u16(),
		MaxUtilBps:      r.u16(),
		Price:           r.u64(),
		PriceUpdatedAt:  r.i64(),
		TotalLocked:     r.u64(),
		PlatformFees:    r.u64(),
		CoverCount:      r.u64(),
	}
	return c, r.err
}

func DecodeCover(addr solana.PublicKey, data []byte) (Cover, error) {
	if err := checkDisc(data, CoverDiscriminator); err != nil {
		return Cover{}, err
	}
	r := &reader{b: data, off: 8}
	c := Cover{
		Address:        addr,
		ID:             r.u64(),
		Owner:          r.pk(),
		Strike:         r.u64(),
		Direction:      r.u8(),
		Coverage:       r.u64(),
		Premium:        r.u64(),
		SpotAtPurchase: r.u64(),
		CreatedAt:      r.i64(),
		ExpiresAt:      r.i64(),
		Status:         r.u8(),
	}
	return c, r.err
}
