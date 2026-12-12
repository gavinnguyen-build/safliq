package coingecko

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Cache is the SQLite store behind the client (SPEC 7):
//   - responses: raw JSON answers with their fetch time, served while younger
//     than the caller's TTL (pool info 30s, token info 10 min, ...);
//   - candles: closed minute candles, kept forever;
//   - tvl_snapshots: the keeper's 5-minute TVL record for the dead-pool rule.
type Cache struct {
	db *sql.DB
	mu sync.Mutex // modernc sqlite is safe, but one writer avoids SQLITE_BUSY
}

const schema = `
CREATE TABLE IF NOT EXISTS responses (
  src     TEXT PRIMARY KEY,
  body    BLOB NOT NULL,
  as_of   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS candles (
  pool    TEXT NOT NULL,
  token   TEXT NOT NULL,
  ts      INTEGER NOT NULL,
  open    REAL NOT NULL,
  high    REAL NOT NULL,
  low     REAL NOT NULL,
  close   REAL NOT NULL,
  volume  REAL NOT NULL,
  src     TEXT NOT NULL,
  as_of   INTEGER NOT NULL,
  PRIMARY KEY (pool, token, ts)
);
-- covered records which minute ranges were fetched in full, so a range of
-- genuinely empty minutes is not refetched forever.
CREATE TABLE IF NOT EXISTS candle_ranges (
  pool    TEXT NOT NULL,
  token   TEXT NOT NULL,
  from_ts INTEGER NOT NULL,
  to_ts   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS candle_ranges_pool ON candle_ranges(pool, token);
CREATE TABLE IF NOT EXISTS tvl_snapshots (
  pool    TEXT NOT NULL,
  ts      INTEGER NOT NULL,
  tvl_usd REAL NOT NULL,
  src     TEXT NOT NULL,
  PRIMARY KEY (pool, ts)
);
`

func OpenCache(path string) (*Cache, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("cache schema: %w", err)
	}
	return &Cache{db: db}, nil
}

func (c *Cache) Close() error { return c.db.Close() }

func (c *Cache) GetResponse(src string, ttl time.Duration, now time.Time) ([]byte, time.Time, bool, error) {
	var body []byte
	var asOf int64
	err := c.db.QueryRow(`SELECT body, as_of FROM responses WHERE src = ?`, src).Scan(&body, &asOf)
	if err == sql.ErrNoRows {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	t := time.UnixMilli(asOf).UTC()
	if now.Sub(t) > ttl {
		return nil, time.Time{}, false, nil
	}
	return body, t, true, nil
}

func (c *Cache) PutResponse(src string, body []byte, asOf time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(`INSERT INTO responses(src, body, as_of) VALUES(?,?,?)
		ON CONFLICT(src) DO UPDATE SET body = excluded.body, as_of = excluded.as_of`,
		src, body, asOf.UnixMilli())
	return err
}

// PutCandles stores closed candles. Callers must only pass candles whose
// minute has ended.
func (c *Cache) PutCandles(pool, token string, cs []Candle, prov Provenance, coveredFrom, coveredTo int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO candles(pool, token, ts, open, high, low, close, volume, src, as_of)
		VALUES(?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, k := range cs {
		if _, err := stmt.Exec(pool, token, k.TS, k.Open, k.High, k.Low, k.Close, k.Volume, prov.Source, prov.AsOf.UnixMilli()); err != nil {
			tx.Rollback()
			return err
		}
	}
	if coveredTo >= coveredFrom {
		if _, err := tx.Exec(`INSERT INTO candle_ranges(pool, token, from_ts, to_ts) VALUES(?,?,?,?)`, pool, token, coveredFrom, coveredTo); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// Candles returns stored candles with from <= ts <= to, oldest first.
func (c *Cache) Candles(pool, token string, from, to int64) ([]Candle, error) {
	rows, err := c.db.Query(`SELECT ts, open, high, low, close, volume FROM candles
		WHERE pool = ? AND token = ? AND ts BETWEEN ? AND ? ORDER BY ts`, pool, token, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candle
	for rows.Next() {
		var k Candle
		if err := rows.Scan(&k.TS, &k.Open, &k.High, &k.Low, &k.Close, &k.Volume); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Covered returns the fetched ranges for a pool, merged and sorted.
func (c *Cache) Covered(pool, token string) ([][2]int64, error) {
	rows, err := c.db.Query(`SELECT from_ts, to_ts FROM candle_ranges WHERE pool = ? AND token = ? ORDER BY from_ts`, pool, token)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var r [2]int64
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && r[0] <= out[n-1][1]+60 {
			if r[1] > out[n-1][1] {
				out[n-1][1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c *Cache) PutTVL(pool string, ts int64, tvl float64, src string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.Exec(`INSERT OR REPLACE INTO tvl_snapshots(pool, ts, tvl_usd, src) VALUES(?,?,?,?)`, pool, ts, tvl, src)
	return err
}

// PeakTVL is the highest snapshot in [from, to] and how many snapshots exist.
func (c *Cache) PeakTVL(pool string, from, to int64) (float64, int, error) {
	var peak sql.NullFloat64
	var n int
	err := c.db.QueryRow(`SELECT MAX(tvl_usd), COUNT(*) FROM tvl_snapshots WHERE pool = ? AND ts BETWEEN ? AND ?`, pool, from, to).Scan(&peak, &n)
	return peak.Float64, n, err
}
