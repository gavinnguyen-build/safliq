package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MonthlyWarn is the projected monthly CoinGecko call count above which the
// server warns (user policy 2026-12-13; the Analyst plan allows 500k/month).
const MonthlyWarn = 400_000

// Usage counts CoinGecko calls per UTC day, persisted to a small JSON file so
// a restart keeps the count.
type Usage struct {
	mu   sync.Mutex
	path string
	Days map[string]int64 `json:"days"` // "2026-12-13" -> calls
	last int64
}

func LoadUsage(path string) *Usage {
	u := &Usage{path: path, Days: map[string]int64{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, u)
		if u.Days == nil {
			u.Days = map[string]int64{}
		}
	}
	return u
}

// Add records the counter's growth since the last call (total is the
// client's running call count) and saves.
func (u *Usage) Add(total int64, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if total > u.last {
		u.Days[now.UTC().Format(time.DateOnly)] += total - u.last
	}
	u.last = total
	_ = os.MkdirAll(filepath.Dir(u.path), 0o755)
	if b, err := json.Marshal(u); err == nil {
		_ = os.WriteFile(u.path, b, 0o644)
	}
}

// Projection is today's calls, and the monthly rate projected from today
// so far (after at least one hour of the day), else from yesterday.
type Projection struct {
	Today        int64   `json:"today"`
	Yesterday    int64   `json:"yesterday"`
	PerDay       float64 `json:"projected_per_day"`
	Monthly      float64 `json:"projected_monthly"`
	OverWarn     bool    `json:"over_warn"`
	WarnAt       int     `json:"warn_at_monthly"`
	CountedSince string  `json:"counted_since"`
}

func (u *Usage) Project(now time.Time) Projection {
	u.mu.Lock()
	defer u.mu.Unlock()
	now = now.UTC()
	day := now.Format(time.DateOnly)
	p := Projection{Today: u.Days[day], Yesterday: u.Days[now.AddDate(0, 0, -1).Format(time.DateOnly)], WarnAt: MonthlyWarn}
	start := now.Truncate(24 * time.Hour)
	if el := now.Sub(start); el >= time.Hour {
		p.PerDay = float64(p.Today) / el.Hours() * 24
	} else {
		p.PerDay = float64(p.Yesterday)
	}
	p.Monthly = p.PerDay * 30
	p.OverWarn = p.Monthly > MonthlyWarn
	for d := range u.Days {
		if p.CountedSince == "" || d < p.CountedSince {
			p.CountedSince = d
		}
	}
	return p
}
