package mintcheck

import (
	"encoding/binary"
	"testing"
)

func tlv(t, l uint16) []byte {
	b := make([]byte, 4+int(l))
	binary.LittleEndian.PutUint16(b, t)
	binary.LittleEndian.PutUint16(b[2:], l)
	return b
}

func TestParse(t *testing.T) {
	if r, err := Parse(TokenProgram, make([]byte, 82)); err != nil || r.TransferFee || r.TransferHook {
		t.Fatalf("classic mint: %+v %v", r, err)
	}
	data := make([]byte, 166)
	data[165] = 1
	data = append(data, tlv(3, 32)...)
	data = append(data, tlv(ExtTransferFeeConfig, 108)...)
	data = append(data, tlv(ExtTransferHook, 64)...)
	r, err := Parse(Token2022Program, data)
	if err != nil {
		t.Fatal(err)
	}
	if !r.TransferFee || !r.TransferHook || len(r.Extensions) != 3 {
		t.Fatalf("got %+v", r)
	}
	data[165] = 2
	if _, err := Parse(Token2022Program, data); err == nil {
		t.Fatal("token account accepted as mint")
	}
}
