package pyth

import (
	"encoding/binary"
	"encoding/hex"
	"testing"
	"time"
)

func encode(price, conf int64, expo int32, publish int64, full bool) []byte {
	d := make([]byte, 8+32)
	if full {
		d = append(d, 1)
	} else {
		d = append(d, 0, 5)
	}
	feed, _ := hex.DecodeString(SolUsdFeedID)
	d = append(d, feed...)
	d = binary.LittleEndian.AppendUint64(d, uint64(price))
	d = binary.LittleEndian.AppendUint64(d, uint64(conf))
	d = binary.LittleEndian.AppendUint32(d, uint32(expo))
	d = binary.LittleEndian.AppendUint64(d, uint64(publish))
	return append(d, make([]byte, 40)...)
}

func TestDecodeAndCheck(t *testing.T) {
	now := time.Unix(1_700_000_100, 0)
	p, err := Decode(encode(6_025_650_000, 1_360_000, -8, 1_700_000_090, true))
	if err != nil {
		t.Fatal(err)
	}
	if p.Micro != 60_256_500 || p.ConfMicro != 13_600 {
		t.Fatalf("got price %d conf %d", p.Micro, p.ConfMicro)
	}
	if err := p.Check(now); err != nil {
		t.Fatalf("fresh price rejected: %v", err)
	}

	stale, _ := Decode(encode(6_025_650_000, 1_360_000, -8, 1_700_000_100-120, true))
	if stale.Check(now) == nil {
		t.Fatal("2-minute-old price accepted")
	}
	wide, _ := Decode(encode(6_000_000_000, 200_000_000, -8, 1_700_000_090, true)) // ±$2 on $60
	if wide.Check(now) == nil {
		t.Fatal("3% confidence interval accepted")
	}
	if _, err := Decode(encode(-1, 1, -8, 0, true)); err == nil {
		t.Fatal("negative price accepted")
	}
}
