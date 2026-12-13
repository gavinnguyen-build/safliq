package chain

import (
	"encoding/binary"
	"testing"

	"github.com/gagliardetto/solana-go"
)

func tlv(t, l uint16) []byte {
	b := make([]byte, 4+int(l))
	binary.LittleEndian.PutUint16(b, t)
	binary.LittleEndian.PutUint16(b[2:], l)
	return b
}

func baseMint(mintAuth, freeze *solana.PublicKey) []byte {
	d := make([]byte, 82)
	if mintAuth != nil {
		binary.LittleEndian.PutUint32(d[0:], 1)
		copy(d[4:36], mintAuth[:])
	}
	d[44], d[45] = 6, 1
	if freeze != nil {
		binary.LittleEndian.PutUint32(d[46:], 1)
		copy(d[50:82], freeze[:])
	}
	return d
}

func TestParseMint(t *testing.T) {
	a := solana.MustPublicKeyFromBase58("2b1kV6DkPAnxd5ixfnxCpjxmKwqjjaYmCZfHsFu24GXo")
	r, err := ParseMint(TokenProgram, baseMint(nil, nil))
	if err != nil || r.HasMintAuthority() || r.HasFreezeAuthority() || r.TransferFee || r.TransferHook {
		t.Fatalf("classic mint, no authorities: %+v %v", r, err)
	}
	r, err = ParseMint(TokenProgram, baseMint(&a, &a))
	if err != nil || r.MintAuthority != a.String() || r.FreezeAuthority != a.String() {
		t.Fatalf("authorities: %+v %v", r, err)
	}

	data := append(baseMint(nil, &a), make([]byte, 166-82)...)
	data[165] = 1
	data = append(data, tlv(3, 32)...)
	data = append(data, tlv(ExtTransferFeeConfig, 108)...)
	data = append(data, tlv(ExtTransferHook, 64)...)
	r, err = ParseMint(Token2022Program, data)
	if err != nil {
		t.Fatal(err)
	}
	if !r.TransferFee || !r.TransferHook || len(r.Extensions) != 3 || !r.HasFreezeAuthority() || r.HasMintAuthority() {
		t.Fatalf("got %+v", r)
	}
	data[165] = 2
	if _, err := ParseMint(Token2022Program, data); err == nil {
		t.Fatal("token account accepted as mint")
	}
	if _, err := ParseMint(solana.SystemProgramID, baseMint(nil, nil)); err == nil {
		t.Fatal("non-token owner accepted")
	}
}

func TestParseLbPair(t *testing.T) {
	d := make([]byte, 904)
	copy(d, lbPairDiscriminator)
	binary.LittleEndian.PutUint16(d[offBaseFactor:], 10000)
	d[offBaseFeePower] = 0
	binary.LittleEndian.PutUint16(d[offBinStep:], 100)
	p, err := ParseLbPair(DLMMProgram, d)
	if err != nil {
		t.Fatal(err)
	}
	// 10000 * 100 * 10 / 1e9 = 0.01 (1%)
	if got := p.BaseFee(); got < 0.00999999 || got > 0.01000001 {
		t.Fatalf("base fee %v, want 0.01", got)
	}
	d[offBaseFeePower] = 1
	p, _ = ParseLbPair(DLMMProgram, d)
	if got := p.BaseFee(); got < 0.0999999 || got > 0.1000001 {
		t.Fatalf("base fee with power 1: %v, want 0.1", got)
	}
	if _, err := ParseLbPair(TokenProgram, d); err == nil {
		t.Fatal("wrong owner accepted")
	}
	d[0] = 0
	if _, err := ParseLbPair(DLMMProgram, d); err == nil {
		t.Fatal("wrong discriminator accepted")
	}
}

func TestBase58(t *testing.T) {
	// Cross-check with solana-go's encoder on a 32-byte key.
	k := solana.MustPublicKeyFromBase58("LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo")
	if got := base58(k[:]); got != k.String() {
		t.Fatalf("base58 %s != %s", got, k.String())
	}
	if base58([]byte{0, 0, 1}) != "112" {
		t.Fatal("leading zeros")
	}
}
