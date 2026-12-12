package coingecko

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestGaps(t *testing.T) {
	cov := [][2]int64{{600, 1200}, {1800, 2400}}
	got := gaps(0, 3000, cov)
	want := [][2]int64{{0, 540}, {1260, 1740}, {2460, 3000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gaps = %v, want %v", got, want)
	}
	if g := gaps(600, 1200, cov); len(g) != 0 {
		t.Fatalf("covered range has gaps %v", g)
	}
}

func TestCacheCandlesAndRanges(t *testing.T) {
	c, err := OpenCache(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	prov := Provenance{Source: "/x", AsOf: time.Now()}
	if err := c.PutCandles("p", "base", []Candle{{TS: 60, Close: 1}, {TS: 120, Close: 2}}, prov, 60, 180); err != nil {
		t.Fatal(err)
	}
	if err := c.PutCandles("p", "base", nil, prov, 240, 300); err != nil {
		t.Fatal(err)
	}
	cs, _ := c.Candles("p", "base", 0, 1000)
	if len(cs) != 2 || cs[1].Close != 2 {
		t.Fatalf("candles %v", cs)
	}
	r, _ := c.Covered("p", "base")
	if !reflect.DeepEqual(r, [][2]int64{{60, 300}}) {
		t.Fatalf("covered %v", r)
	}
	if err := c.PutResponse("/a", []byte("x"), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := c.GetResponse("/a", 30*time.Second, time.Now()); ok {
		t.Fatal("stale response served")
	}
	if _, _, ok, _ := c.GetResponse("/a", 2*time.Minute, time.Now()); !ok {
		t.Fatal("fresh response missed")
	}
}
