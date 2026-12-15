// Package keeper runs the team's oracle duties on devnet (SPEC 9): display
// prices, Predict rounds (open, price, settle), cover settlement, and the
// labeled BOT bettor. Every operation is idempotent: it reads chain state
// first and skips what is already done, so a retry after a failed send is
// safe.
package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"

	"safliq/backend/market"
	"safliq/backend/onchain"
)

// Deployment is deployments/<cluster>.json written by scripts/stage.ts.
type Deployment struct {
	Cluster   string                      `json:"cluster"`
	ProgramID string                      `json:"program_id"`
	Bot       string                      `json:"bot"`
	Markets   map[string]DeploymentMarket `json:"markets"`
	ALT       string                      `json:"lookup_table"`
	UsdcMint  string                      `json:"usdc_mint"`
}

type DeploymentMarket struct {
	Mirrors     string  `json:"mirrors"`
	MainnetPool string  `json:"mainnet_pool"`
	MainnetMint string  `json:"mainnet_mint"`
	TestMint    string  `json:"test_mint"`
	LbPair      string  `json:"lb_pair"`
	Market      string  `json:"market"`
	Decimals    int     `json:"decimals"`
	Tier        int     `json:"tier"`
	MaxTenor    int     `json:"max_tenor_secs"`
	MaxCovUSD   float64 `json:"max_coverage_usd"`
	Predict     bool    `json:"predict"`
	Replay      bool    `json:"replay"`
	Dynamic     bool    `json:"dynamic"` // an on-demand mirror (POST /api/lp/enable)
}

func LoadDeployment(path string) (*Deployment, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d Deployment
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// A market whose staging did not finish (an on-demand mirror cut off by
	// an RPC error) is left out until stage.ts completes it.
	for n, m := range d.Markets {
		if m.Market == "" || m.LbPair == "" || m.TestMint == "" {
			delete(d.Markets, n)
		}
	}
	return &d, nil
}

// RoundMeta is what the keeper knows about a round beyond the chain: how
// its ranges and price were computed, with sources.
type RoundMeta struct {
	Round       string     `json:"round"`
	Mint        string     `json:"mint"`
	Symbol      string     `json:"symbol"`
	OpenTS      int64      `json:"open_ts"`
	PRefUSD     float64    `json:"p_ref_usd"`
	Sigma15     float64    `json:"sigma_15m"`
	EdgesUSD    [7]float64 `json:"edges_usd"`
	RangeSource string     `json:"range_source"`
	RangeAsOf   time.Time  `json:"range_as_of"`
	// Kind is "core" (SPEC 6A thresholds) or "new" (new-token Predict,
	// decisions.md 2026-12-14). New-token rounds are shown as market cap:
	// price x Supply, the mainnet mint's supply at open.
	Kind   string             `json:"kind,omitempty"`
	Supply *market.Sourced    `json:"supply,omitempty"`
	Settle *market.Settlement `json:"settlement,omitempty"`
}

type Keeper struct {
	RPC    *rpc.Client
	Deps   *market.Deps
	Dep    *Deployment
	Addr   onchain.Addresses
	Oracle solana.PrivateKey
	Bot    solana.PrivateKey // empty: no bot
	Log    *slog.Logger
	Dir    string         // data dir for rounds.json and settlements.json
	Replay *market.Replay // DEMO_MODE only (SPEC 12)

	// NewTokenCandidates proposes mints for new-token Predict (the API's
	// Explore scan). Nil: no new tokens.
	NewTokenCandidates func() []string

	mu          sync.Mutex
	newTokens   map[string]*NewToken // by mint
	lastNewScan time.Time
	rounds      map[string]*RoundMeta
	settlements map[string]*market.Settlement // "market:expiry"
	lastPrice   time.Time
	LastErr     string
	LastTick    time.Time
}

func New(r *rpc.Client, deps *market.Deps, dep *Deployment, oracle, bot solana.PrivateKey, dir string, log *slog.Logger) *Keeper {
	k := &Keeper{RPC: r, Deps: deps, Dep: dep, Addr: onchain.Derive(solana.MustPublicKeyFromBase58(dep.ProgramID)), Oracle: oracle, Bot: bot, Log: log, Dir: dir,
		rounds: map[string]*RoundMeta{}, settlements: map[string]*market.Settlement{}, newTokens: map[string]*NewToken{}}
	k.load()
	return k
}

func (k *Keeper) load() {
	if b, err := os.ReadFile(filepath.Join(k.Dir, "rounds.json")); err == nil {
		_ = json.Unmarshal(b, &k.rounds)
	}
	if b, err := os.ReadFile(filepath.Join(k.Dir, "settlements.json")); err == nil {
		_ = json.Unmarshal(b, &k.settlements)
	}
	if b, err := os.ReadFile(filepath.Join(k.Dir, "newtokens.json")); err == nil {
		_ = json.Unmarshal(b, &k.newTokens)
	}
}

func (k *Keeper) save() {
	b, _ := json.MarshalIndent(k.rounds, "", " ")
	_ = os.WriteFile(filepath.Join(k.Dir, "rounds.json"), b, 0o644)
	b, _ = json.MarshalIndent(k.settlements, "", " ")
	_ = os.WriteFile(filepath.Join(k.Dir, "settlements.json"), b, 0o644)
	b, _ = json.MarshalIndent(k.newTokens, "", " ")
	_ = os.WriteFile(filepath.Join(k.Dir, "newtokens.json"), b, 0o644)
}

// RoundMeta returns the stored meta of a round, if any.
func (k *Keeper) Meta(round string) *RoundMeta {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.rounds[round]
}

func (k *Keeper) Settlement(market string, expiry int64) *market.Settlement {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.settlements[fmt.Sprintf("%s:%d", market, expiry)]
}

func (k *Keeper) Run(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		if err := k.Tick(ctx); err != nil {
			k.Log.Warn("keeper tick", "err", err)
			k.LastErr = err.Error()
		} else {
			k.LastErr = ""
		}
		k.LastTick = time.Now().UTC()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick does one pass of every duty; errors of one duty do not stop the others.
func (k *Keeper) Tick(ctx context.Context) error {
	var errs []error
	if time.Since(k.lastPrice) > 60*time.Second {
		if err := k.prices(ctx); err != nil {
			errs = append(errs, err)
		} else {
			k.lastPrice = time.Now()
		}
	}
	if err := k.refreshNewTokens(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := k.openRounds(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := k.settleRounds(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := k.settleCovers(ctx); err != nil {
		errs = append(errs, err)
	}
	if len(k.Bot) > 0 {
		if err := k.botBets(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	k.mu.Lock()
	k.save()
	k.mu.Unlock()
	if len(errs) > 0 {
		return fmt.Errorf("%v", errs)
	}
	return nil
}

func scale(usd float64) uint64 { return uint64(math.Round(usd * onchain.PriceScale)) }

func (k *Keeper) prices(ctx context.Context) error {
	// update_price is a display value only (never settlement, SPEC 8.4) and
	// nothing reads it for the on-demand mirrors: posting it every 20 s for
	// a couple of hundred mirrors would only spend oracle SOL and RPC quota.
	var mints []string
	for _, m := range k.Dep.Markets {
		if !m.Replay && !m.Dynamic {
			mints = append(mints, m.MainnetMint)
		}
	}
	px, _, err := k.Deps.CG.TokenPrices(ctx, uniq(mints))
	if err != nil {
		return fmt.Errorf("prices: %w", err)
	}
	var ixs []solana.Instruction
	for _, m := range k.Dep.Markets {
		if p := px[m.MainnetMint]; p > 0 && !m.Replay && !m.Dynamic {
			ixs = append(ixs, onchain.UpdatePrice(k.Addr, k.Oracle.PublicKey(), solana.MustPublicKeyFromBase58(m.Market), scale(p)))
		}
	}
	for i := 0; i < len(ixs); i += 5 {
		if err := Send(ctx, k.RPC, k.Oracle, ixs[i:min(i+5, len(ixs))], nil); err != nil {
			return fmt.Errorf("update_price: %w", err)
		}
	}
	return nil
}

func (k *Keeper) predictTokens() []DeploymentMarket {
	var out []DeploymentMarket
	seen := map[string]bool{}
	var names []string
	for n := range k.Dep.Markets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := k.Dep.Markets[n]
		if m.Predict && !seen[m.MainnetMint] {
			seen[m.MainnetMint] = true
			out = append(out, m)
		}
	}
	return out
}

func (k *Keeper) exists(ctx context.Context, a solana.PublicKey) (bool, []byte, error) {
	res, err := k.RPC.GetAccountInfoWithOpts(ctx, a, &rpc.GetAccountInfoOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		if err == rpc.ErrNotFound {
			return false, nil, nil
		}
		return false, nil, err
	}
	if res == nil || res.Value == nil {
		return false, nil, nil
	}
	return true, res.Value.Data.GetBinary(), nil
}

// openRounds opens the current 15-minute round for every Predict token
// (SPEC 6A), once its 5-minute TWAP candles have closed.
func (k *Keeper) openRounds(ctx context.Context) error {
	now := time.Now().Unix()
	open := now / onchain.RoundGrid * onchain.RoundGrid
	if now-open < 75 || now-open > 600 {
		return nil // wait for the candles before open to close; never open late
	}
	var errs []error
	for _, m := range k.predictTokens() {
		if err := k.openRound(ctx, open, m.MainnetMint, m.Mirrors, "core"); err != nil {
			errs = append(errs, err)
		}
	}
	for _, t := range k.NewTokens() {
		if err := k.openRound(ctx, open, t.Mint, t.Symbol, "new"); err != nil {
			// A new token's failure never blocks the others.
			k.Log.Warn("predict new token", "token", t.Symbol, "err", err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%v", errs)
	}
	return nil
}

func (k *Keeper) openRound(ctx context.Context, open int64, mintStr, symbol, kind string) error {
	mint := solana.MustPublicKeyFromBase58(mintStr)
	r := k.Addr.Round(mint, open)
	ok, _, err := k.exists(ctx, r)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	var supply *market.Sourced
	if kind == "core" {
		elig, _, err := k.Deps.PredictEligible(ctx, mintStr)
		if err != nil {
			return fmt.Errorf("eligibility %s: %w", symbol, err)
		}
		if !elig {
			k.Log.Info("predict: token not eligible this round", "token", symbol)
			return nil
		}
	} else {
		// Re-checked at every open: hard blocks and the new-token floor.
		c, err := k.Deps.CheckNewToken(ctx, mintStr)
		if err != nil {
			return fmt.Errorf("check %s: %w", symbol, err)
		}
		if !c.Eligible || c.Supply == nil {
			k.dropNewToken(mintStr, c.Reasons)
			return nil
		}
		supply = c.Supply
	}
	pref, sig, edges, src, err := k.Deps.RoundRanges(ctx, mintStr, open)
	if err != nil {
		return fmt.Errorf("ranges %s: %w", symbol, err)
	}
	var e [7]uint64
	for i, x := range edges {
		e[i] = scale(x)
		if e[i] == 0 || (i > 0 && e[i] <= e[i-1]) {
			return fmt.Errorf("ranges %s: price %.3g is below the onchain scale", symbol, x)
		}
	}
	if err := Send(ctx, k.RPC, k.Oracle, []solana.Instruction{onchain.InitRound(k.Addr, k.Oracle.PublicKey(), mint, open, e)}, nil); err != nil {
		return fmt.Errorf("init_round %s: %w", symbol, err)
	}
	k.mu.Lock()
	k.rounds[r.String()] = &RoundMeta{Round: r.String(), Mint: mintStr, Symbol: symbol, OpenTS: open, PRefUSD: pref, Sigma15: sig, EdgesUSD: edges, RangeSource: src, RangeAsOf: time.Now().UTC(), Kind: kind, Supply: supply}
	k.mu.Unlock()
	k.Log.Info("round opened", "token", symbol, "kind", kind, "round", r, "p_ref", pref)
	return nil
}

func (k *Keeper) programAccounts(ctx context.Context, name string) (rpc.GetProgramAccountsResult, error) {
	return k.RPC.GetProgramAccountsWithOpts(ctx, k.Addr.Program, &rpc.GetProgramAccountsOpts{
		Commitment: rpc.CommitmentConfirmed,
		Filters:    []rpc.RPCFilter{{Memcmp: &rpc.RPCFilterMemcmp{Offset: 0, Bytes: onchain.AccountDisc(name)}}},
	})
}

// Rounds lists every round on chain.
func (k *Keeper) Rounds(ctx context.Context) ([]onchain.Round, error) {
	accs, err := k.programAccounts(ctx, "Round")
	if err != nil {
		return nil, err
	}
	var out []onchain.Round
	for _, a := range accs {
		r, err := onchain.DecodeRound(a.Pubkey, a.Account.Data.GetBinary())
		if err == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OpenTS > out[j].OpenTS })
	return out, nil
}

func (k *Keeper) settleRounds(ctx context.Context) error {
	rs, err := k.Rounds(ctx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, r := range rs {
		step := roundStep(r, now)
		if step == stepNone {
			continue
		}
		if step == stepPostAndSettle {
			first := ""
			if m := k.Meta(r.Address.String()); m != nil {
				first = market.RangePool(m.RangeSource)
			}
			st, err := k.Deps.RoundSettlement(ctx, r.TokenMint.String(), r.CloseTS, first)
			if err != nil {
				k.Log.Warn("round price", "round", r.Address, "err", err)
				continue
			}
			if st.Dead {
				continue // no candle yet; the round goes void after 1 hour
			}
			if err := Send(ctx, k.RPC, k.Oracle, []solana.Instruction{onchain.PostRoundPrice(k.Addr, k.Oracle.PublicKey(), r.Address, scale(st.Price))}, nil); err != nil {
				return fmt.Errorf("post_round_price: %w", err)
			}
			k.mu.Lock()
			if m := k.rounds[r.Address.String()]; m != nil {
				m.Settle = &st
			} else {
				k.rounds[r.Address.String()] = &RoundMeta{Round: r.Address.String(), Mint: r.TokenMint.String(), OpenTS: r.OpenTS, Settle: &st}
			}
			k.mu.Unlock()
		}
		if err := Send(ctx, k.RPC, k.Oracle, []solana.Instruction{onchain.SettleRound(k.Addr, k.Oracle.PublicKey(), r.Address)}, nil); err != nil {
			return fmt.Errorf("settle_round %s: %w", r.Address, err)
		}
		k.Log.Info("round settled", "round", r.Address)
	}
	return nil
}

// Covers lists every cover on chain.
func (k *Keeper) Covers(ctx context.Context) ([]onchain.Cover, error) {
	accs, err := k.programAccounts(ctx, "Cover")
	if err != nil {
		return nil, err
	}
	var out []onchain.Cover
	for _, a := range accs {
		c, err := onchain.DecodeCover(a.Pubkey, a.Account.Data.GetBinary())
		if err == nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (k *Keeper) marketByAddr(addr solana.PublicKey) (DeploymentMarket, bool) {
	for _, m := range k.Dep.Markets {
		if m.Market == addr.String() {
			return m, true
		}
	}
	return DeploymentMarket{}, false
}

func (k *Keeper) settleCovers(ctx context.Context) error {
	cs, err := k.Covers(ctx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, c := range cs {
		if coverStep(c, now, true) == stepNone {
			continue
		}
		m, ok := k.marketByAddr(c.Market)
		if !ok {
			continue
		}
		sp := k.Addr.Settlement(c.Market, c.ExpiryTS)
		have, _, err := k.exists(ctx, sp)
		if err != nil {
			return err
		}
		if coverStep(c, now, have) == stepPostAndSettle {
			var st market.Settlement
			if m.Replay {
				// SPEC 12: the replay market settles on the recorded window,
				// same TWAP and dead rules.
				if k.Replay == nil {
					continue
				}
				st, err = k.Replay.Settle(c.ExpiryTS, k.Deps.Params)
			} else {
				st, err = k.Deps.CoverSettlement(ctx, m.MainnetPool, m.MainnetMint, c.ExpiryTS)
			}
			if err != nil {
				k.Log.Warn("cover settlement", "cover", c.ID, "err", err)
				continue
			}
			if err := Send(ctx, k.RPC, k.Oracle, []solana.Instruction{onchain.PostSettlementPrice(k.Addr, k.Oracle.PublicKey(), c.Market, c.ExpiryTS, scale(st.Price))}, nil); err != nil {
				return fmt.Errorf("post_settlement_price: %w", err)
			}
			k.mu.Lock()
			k.settlements[fmt.Sprintf("%s:%d", c.Market, c.ExpiryTS)] = &st
			k.mu.Unlock()
		}
		if err := Send(ctx, k.RPC, k.Oracle, []solana.Instruction{onchain.SettleCover(k.Addr, k.Oracle.PublicKey(), c)}, nil); err != nil {
			return fmt.Errorf("settle_cover %d: %w", c.ID, err)
		}
		k.Log.Info("cover settled", "id", c.ID)
	}
	return nil
}

// botBets: the labeled BOT wallet stakes 5 tUSDC on each of the two central
// ranges of every round taking bets, and claims what it is owed. Its bets
// are tagged bot=true on chain (bettor == vault.bot) and "BOT" in the UI.
func (k *Keeper) botBets(ctx context.Context) error {
	rs, err := k.Rounds(ctx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	bot := k.Bot.PublicKey()
	for _, r := range rs {
		switch {
		case r.Status == onchain.RoundOpen && now >= r.OpenTS && now < r.LockTS-30:
			var ixs []solana.Instruction
			for _, rng := range []uint8{3, 4} {
				ok, _, err := k.exists(ctx, k.Addr.Bet(r.Address, bot, rng))
				if err != nil {
					return err
				}
				if !ok {
					ixs = append(ixs, onchain.PlaceBet(k.Addr, bot, r.Address, rng, 5_000_000))
				}
			}
			if len(ixs) > 0 {
				if err := Send(ctx, k.RPC, k.Bot, ixs, nil); err != nil {
					return fmt.Errorf("bot bet: %w", err)
				}
			}
		case r.Status != onchain.RoundOpen:
			for _, rng := range []uint8{3, 4} {
				ok, data, err := k.exists(ctx, k.Addr.Bet(r.Address, bot, rng))
				if err != nil || !ok {
					continue
				}
				b, err := onchain.DecodeBet(k.Addr.Bet(r.Address, bot, rng), data)
				if err != nil || b.Claimed || (r.Status == onchain.RoundSettled && b.Range != r.Winner) {
					continue
				}
				if err := Send(ctx, k.RPC, k.Bot, []solana.Instruction{onchain.Claim(k.Addr, bot, r.Address, rng)}, nil); err != nil {
					return fmt.Errorf("bot claim: %w", err)
				}
			}
		}
	}
	return nil
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
