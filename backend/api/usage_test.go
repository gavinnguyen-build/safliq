package api

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUsageProjection(t *testing.T) {
	u := LoadUsage(filepath.Join(t.TempDir(), "u.json"))
	day := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	u.Add(0, day)
	u.Add(3000, day.Add(6*time.Hour)) // 3000 calls in 6 h -> 12k/day -> 360k/month
	p := u.Project(day.Add(6 * time.Hour))
	if p.Today != 3000 || p.PerDay != 12000 || p.Monthly != 360000 || p.OverWarn {
		t.Fatalf("got %+v", p)
	}
	u.Add(4000, day.Add(6*time.Hour)) // 4000 in 6 h -> 480k/month
	if p := u.Project(day.Add(6 * time.Hour)); !p.OverWarn {
		t.Fatalf("want warn, got %+v", p)
	}
	u2 := LoadUsage(u.path) // persisted
	if u2.Days["2026-12-13"] != 4000 {
		t.Fatalf("persisted %+v", u2.Days)
	}
}
