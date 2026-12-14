package pricing

import "testing"

func TestUSD(t *testing.T) {
	for v, want := range map[float64]string{950: "$950", 20845: "$20.8k", 50000: "$50k", 250000: "$250k", 1_250_000: "$1.25M", 2_000_000: "$2M", 3.1e9: "$3.1B", -1500: "-$1.5k"} {
		if got := USD(v); got != want {
			t.Errorf("USD(%v) = %q, want %q", v, got, want)
		}
	}
}
