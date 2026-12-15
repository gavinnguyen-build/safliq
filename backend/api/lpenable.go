package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"

	"safliq/backend/keeper"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

// On-demand devnet mirrors (decisions.md 2026-12-14): any Explore pool that
// passes the hard blocks can be enabled for Add LP. Enabling appends the
// pool to scripts/markets.dynamic.json and runs scripts/stage.ts, which is
// idempotent: test mint, devnet DLMM pool at the mainnet price, bin arrays,
// seed liquidity, init_market and the lookup table. One at a time.

const (
	maxDynamicMarkets  = 250             // every unblocked Explore pool (~0.12 SOL each, user funded 2026-12-15)
	minDeployerLamport = 5e8             // refuse below 0.5 SOL
	stageTimeout       = 20 * time.Minute // per stage.ts run (one market, or one batch chunk)
	batchChunk         = 6               // markets per stage.ts run in a batch
)

type stageJob struct {
	Pool     string    `json:"pool"`
	Name     string    `json:"name"`
	State    string    `json:"state"` // running, done, error
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	Error    string    `json:"error,omitempty"`
	Log      string    `json:"log_tail,omitempty"`
}

type stager struct {
	mu   sync.Mutex
	busy bool
	jobs map[string]*stageJob
}

var stg = &stager{jobs: map[string]*stageJob{}}

type dynMarket struct {
	Symbol      string  `json:"symbol"`
	Mirrors     string  `json:"mirrors"`
	MainnetPool string  `json:"mainnet_pool"`
	MainnetMint string  `json:"mainnet_mint"`
	Decimals    int     `json:"decimals"`
	Tier        int     `json:"tier"`
	MaxTenor    int64   `json:"max_tenor_secs"`
	MaxCovUSD   float64 `json:"max_coverage_usd"`
	Predict     bool    `json:"predict"`
	Dynamic     bool    `json:"dynamic"`
	AddedAt     string  `json:"added_at"`
}

func stageDir() string { return env2("STAGE_DIR", filepath.Join("..", "scripts")) }

func env2(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var symRe = regexp.MustCompile(`[^A-Za-z0-9]`)

// GET /api/lp/enable?pool=  : the job state for a pool.
func (s *Server) lpEnableStatus(w http.ResponseWriter, r *http.Request) {
	pool := r.URL.Query().Get("pool")
	stg.mu.Lock()
	j := stg.jobs[pool]
	var cp stageJob
	if j != nil {
		cp = *j
	}
	stg.mu.Unlock()
	if j == nil {
		_, _, staged := s.V3.devnetMarket(pool)
		writeJSON(w, map[string]any{"pool": pool, "state": map[bool]string{true: "done", false: "none"}[staged]})
		return
	}
	writeJSON(w, cp)
}

// POST /api/lp/enable {"pool": "..."}
func (s *Server) lpEnable(w http.ResponseWriter, r *http.Request) {
	if !s.needKeeper(w) {
		return
	}
	var req struct {
		Pool string `json:"pool"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if _, err := solana.PublicKeyFromBase58(req.Pool); err != nil {
		httpError(w, errors.New("pool must be a base58 address"), http.StatusBadRequest)
		return
	}
	if _, _, staged := s.V3.devnetMarket(req.Pool); staged {
		writeJSON(w, map[string]any{"pool": req.Pool, "state": "done"})
		return
	}
	stg.mu.Lock()
	if stg.busy {
		stg.mu.Unlock()
		httpError(w, errors.New("another pool is being enabled on devnet; try again in a minute"), http.StatusConflict)
		return
	}
	stg.busy = true
	stg.mu.Unlock()
	release := func() { stg.mu.Lock(); stg.busy = false; stg.mu.Unlock() }

	dm, err := s.dynamicMarket(r.Context(), req.Pool)
	if err != nil {
		release()
		httpError(w, err, http.StatusUnprocessableEntity)
		return
	}
	j := &stageJob{Pool: req.Pool, Name: dm.Mirrors, State: "running", Started: time.Now().UTC()}
	stg.mu.Lock()
	stg.jobs[req.Pool] = j
	stg.mu.Unlock()
	go func() {
		defer release()
		out, err := s.runStage(dm)
		stg.mu.Lock()
		defer stg.mu.Unlock()
		j.Finished, j.Log = time.Now().UTC(), tail(out, 1500)
		if err != nil {
			j.State, j.Error = "error", err.Error()
			s.Log.Error("lp enable", "pool", req.Pool, "err", err)
			return
		}
		j.State = "done"
		s.Log.Info("lp enable: devnet mirror ready", "pool", req.Pool, "symbol", dm.Symbol)
	}()
	writeJSON(w, j)
}

// dynamicMarket checks the pool (fresh view: blocks re-checked, invariant
// 10) and builds its markets.dynamic.json entry.
func (s *Server) dynamicMarket(ctx context.Context, pool string) (dynMarket, error) {
	if rp := s.V3.Replay; rp != nil && pool == rp.W.Pool {
		return dynMarket{}, errors.New("the replay market is already staged")
	}
	cur, err := readDynamic()
	if err != nil {
		return dynMarket{}, err
	}
	if len(cur) >= maxDynamicMarkets {
		return dynMarket{}, fmt.Errorf("all %d on-demand devnet pools are in use (SOL budget)", maxDynamicMarkets)
	}
	bal, err := s.V3.RPC.GetBalance(ctx, s.deployer(), "confirmed")
	if err != nil {
		return dynMarket{}, fmt.Errorf("deployer balance: %w", err)
	}
	if bal.Value < minDeployerLamport {
		return dynMarket{}, fmt.Errorf("the devnet deployer has %.3f SOL, below the 0.5 SOL needed to stage a pool", float64(bal.Value)/1e9)
	}
	ent, _, err := s.freshEntry(ctx, pool)
	if err != nil {
		return dynMarket{}, err
	}
	v := ent.View
	if v.NotDLMM {
		return dynMarket{}, errors.New("not a Meteora DLMM pool")
	}
	if v.Blocked() {
		return dynMarket{}, fmt.Errorf("blocked: %s", v.Blocks[0].Reason)
	}
	if v.Mint == nil {
		return dynMarket{}, errors.New("mint account could not be read")
	}
	rake, _ := s.rakeUSD(ctx)
	e := s.Deps.Evaluate(v, s.V3.Model, s.V3.Decisions, 0.30, 1000, 7, rake)
	tier := 0
	for i, n := range pricing.TierNames {
		if n == e.Tier {
			tier = i
		}
	}
	// The on-chain cap is the tier's validated tenor; whether a given quote
	// gets cover is still decided per quote by /api/plan and re-checked in
	// /api/submit (eligibility, Cover paused), as for the staged markets.
	tenor := int64(0)
	if e.Status != market.StatusBlocked && e.TenorSec > 0 {
		tenor = e.TenorSec
	}
	sym := symRe.ReplaceAllString(v.Symbol, "")
	if sym == "" {
		sym = v.TokenMint[:4]
	}
	if len(sym) > 10 {
		sym = sym[:10]
	}
	name := "t" + sym
	taken := map[string]bool{}
	if s.V3.Dep != nil {
		for n := range s.V3.Dep.Markets {
			taken[n] = true
		}
	}
	for _, m := range cur {
		taken[m.Symbol] = true
	}
	if taken[name] {
		name = name + v.Pool.Address[:4]
	}
	return dynMarket{Symbol: name, Mirrors: v.Symbol, MainnetPool: pool, MainnetMint: v.TokenMint, Decimals: int(v.Mint.Decimals),
		Tier: tier, MaxTenor: tenor, MaxCovUSD: math.Max(0, e.CapUSD), Dynamic: true, AddedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func (s *Server) deployer() solana.PublicKey {
	var d struct {
		Admin string `json:"admin"`
	}
	_ = json.Unmarshal(mustRead(s.V3.DepPath), &d)
	pk, _ := solana.PublicKeyFromBase58(d.Admin)
	return pk
}

func dynPath() string { return filepath.Join(stageDir(), "markets.dynamic.json") }

func readDynamic() ([]dynMarket, error) {
	b, err := os.ReadFile(dynPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []dynMarket
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", dynPath(), err)
	}
	return out, nil
}

func (s *Server) runStage(dm dynMarket) (string, error) { return s.runStages([]dynMarket{dm}) }

// runStages appends the markets, runs stage.ts on just those (ONLY) and
// reloads the deployment.
func (s *Server) runStages(dms []dynMarket) (string, error) {
	cur, err := readDynamic()
	if err != nil {
		return "", err
	}
	changed := false
	var only []string
	for _, dm := range dms {
		have := false
		for _, m := range cur {
			if m.MainnetPool == dm.MainnetPool {
				have = true
				only = append(only, m.Symbol)
			}
		}
		if !have {
			cur = append(cur, dm)
			only = append(only, dm.Symbol)
			changed = true
		}
	}
	if changed {
		b, _ := json.MarshalIndent(cur, "", "  ")
		if err := os.WriteFile(dynPath(), b, 0o644); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), stageTimeout)
	defer cancel()
	// stage.ts is idempotent: on an RPC error (devnet rate limits) it is
	// re-run on the next endpoint and resumes where it stopped.
	var out []byte
	for i, u := range strings.Split(env2("DEVNET_RPC_URL", "https://api.devnet.solana.com"), ",") {
		cmd := exec.CommandContext(ctx, "npx", "tsx", "stage.ts")
		cmd.Dir = stageDir()
		cmd.Env = append(os.Environ(), "RPC_URL="+strings.TrimSpace(u), "CLUSTER=devnet", "ONLY="+strings.Join(only, ","))
		var o []byte
		o, err = cmd.CombinedOutput()
		out = append(out, o...)
		if err == nil {
			break
		}
		s.Log.Warn("lp enable: stage.ts failed, next RPC", "try", i+1, "err", err)
		if ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return string(out), fmt.Errorf("stage.ts: %w", err)
	}
	d, err := keeper.LoadDeployment(s.V3.DepPath)
	if err != nil {
		return string(out), err
	}
	for _, dm := range dms {
		if _, _, ok := findPool(d, dm.MainnetPool); !ok {
			return string(out), fmt.Errorf("stage.ts finished but %s is not in the deployment file", dm.MainnetPool)
		}
	}
	// Swap the deployment in: the API and the keeper read it by pointer.
	s.V3.Dep = d
	if s.V3.Keeper != nil {
		s.V3.Keeper.Dep = d
	}
	return string(out), nil
}

func findPool(d *keeper.Deployment, pool string) (string, keeper.DeploymentMarket, bool) {
	for n, m := range d.Markets {
		if m.MainnetPool == pool {
			return n, m, true
		}
	}
	return "", keeper.DeploymentMarket{}, false
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// POST /api/lp/enable-batch {"pools": [...]}: stages many mirrors in the
// background, a few per stage.ts run, reloading the deployment after each
// run. Operator only: it spends deployer SOL, so it needs the ADMIN_TOKEN
// header and answers 404 when ADMIN_TOKEN is unset.
func (s *Server) lpEnableBatch(w http.ResponseWriter, r *http.Request) {
	tok := os.Getenv("ADMIN_TOKEN")
	if tok == "" || r.Header.Get("X-Admin-Token") != tok {
		http.NotFound(w, r)
		return
	}
	if !s.needKeeper(w) {
		return
	}
	var req struct {
		Pools []string `json:"pools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	go s.batchStage(req.Pools)
	writeJSON(w, map[string]any{"queued": len(req.Pools)})
}

func (s *Server) batchStage(pools []string) {
	ctx := context.Background()
	for i := 0; i < len(pools); {
		// Take the stager like a single Enable does, so the two never overlap.
		stg.mu.Lock()
		if stg.busy {
			stg.mu.Unlock()
			time.Sleep(5 * time.Second)
			continue
		}
		stg.busy = true
		stg.mu.Unlock()
		var chunk []dynMarket
		var jobs []*stageJob
		for len(chunk) < batchChunk && i < len(pools) {
			p := pools[i]
			i++
			if _, _, staged := s.V3.devnetMarket(p); staged {
				continue
			}
			dm, err := s.dynamicMarket(ctx, p)
			if err != nil {
				s.Log.Warn("lp batch: skip", "pool", p, "err", err)
				stg.mu.Lock()
				stg.jobs[p] = &stageJob{Pool: p, State: "error", Error: err.Error(), Started: time.Now().UTC(), Finished: time.Now().UTC()}
				stg.mu.Unlock()
				if strings.Contains(err.Error(), "deployer has") || strings.Contains(err.Error(), "on-demand devnet pools are in use") {
					i = len(pools) // out of SOL or cap: stop the batch
					break
				}
				continue
			}
			// Reserve the symbol for the rest of this chunk.
			if cur, err := readDynamic(); err == nil {
				b, _ := json.MarshalIndent(append(cur, dm), "", "  ")
				_ = os.WriteFile(dynPath(), b, 0o644)
			}
			j := &stageJob{Pool: p, Name: dm.Mirrors, State: "running", Started: time.Now().UTC()}
			stg.mu.Lock()
			stg.jobs[p] = j
			stg.mu.Unlock()
			chunk = append(chunk, dm)
			jobs = append(jobs, j)
		}
		var out string
		var err error
		if len(chunk) > 0 {
			out, err = s.runStages(chunk)
		}
		stg.mu.Lock()
		for _, j := range jobs {
			j.Finished, j.Log = time.Now().UTC(), tail(out, 600)
			if _, _, ok := s.V3.devnetMarket(j.Pool); ok {
				j.State = "done"
			} else {
				j.State = "error"
				if err != nil {
					j.Error = err.Error()
				}
			}
		}
		stg.busy = false
		stg.mu.Unlock()
		if err != nil {
			s.Log.Error("lp batch: chunk failed", "err", err, "tail", tail(out, 400))
		} else if len(chunk) > 0 {
			s.Log.Info("lp batch: chunk staged", "markets", len(chunk), "done", i, "of", len(pools))
		}
	}
	s.Log.Info("lp batch: finished", "pools", len(pools))
}
