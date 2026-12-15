package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"

	"safliq/backend/coingecko"
	"safliq/backend/keeper"
	"safliq/backend/market"
	"safliq/backend/onchain"
	"safliq/backend/pricing"
)

// V3 holds what the Predict + LP + Cover routes need. Everything chain-side
// is optional: without a deployment the routes answer with an error saying
// so, never with invented values.
type V3 struct {
	Model        *pricing.CoverModel
	Decisions    market.Decisions
	Experimental bool
	Dep          *keeper.Deployment
	DepPath      string
	Keeper       *keeper.Keeper
	RPC          *rpc.Client
	Quoter       solana.PrivateKey
	DataDir      string
	Replay       *market.Replay // set only when DEMO_MODE=true (SPEC 12)

	mu     sync.Mutex
	quotes map[string]*issued
	covers map[string]coverRecord // by cover PDA: expected payout for the coverage ratio
}

type issued struct {
	ID       string               `json:"quote_id"`
	Pool     string               `json:"pool"`
	Market   string               `json:"market"`
	Args     onchain.BuyCoverArgs `json:"args"`
	SwapUSDC uint64               `json:"swap_usdc"`
	PriceUSD float64              `json:"price_usd"`
	Mint     string               `json:"mint"`
	ExpPay   float64              `json:"expected_payout_usd"`
	Issued   time.Time            `json:"issued_at"`
}

type coverRecord struct {
	ExpectedPayout float64   `json:"expected_payout_usd"`
	Premium        float64   `json:"premium_usd"`
	At             time.Time `json:"at"`
}

const quoteTTL = 60 * time.Second

func (s *Server) RoutesV3(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("POST /api/plan", s.plan)
	mux.HandleFunc("POST /api/submit", s.submit)
	mux.HandleFunc("GET /api/rounds", s.roundsList)
	mux.HandleFunc("GET /api/predict/check", s.predictCheck)
	mux.HandleFunc("POST /api/predict/add", s.predictAdd)
	mux.HandleFunc("POST /api/lp/enable", s.lpEnable)
	mux.HandleFunc("GET /api/lp/enable", s.lpEnableStatus)
	mux.HandleFunc("POST /api/lp/enable-batch", s.lpEnableBatch)
	mux.HandleFunc("GET /api/positions", s.positions)
	mux.HandleFunc("GET /api/vault", s.vault)
	mux.HandleFunc("GET /api/route", s.route)
	mux.HandleFunc("POST /api/demo/replay", s.replayStart)
	mux.HandleFunc("GET /api/logos", s.logos)
}

// logos maps mints to token logo URLs from /onchain/networks/solana/tokens/multi
// (cached 10 minutes). Mints without a logo are left out; the UI then draws a
// letter. Up to 200 mints per request.
func (s *Server) logos(w http.ResponseWriter, r *http.Request) {
	var mints []string
	seen := map[string]bool{}
	for _, m := range strings.Split(r.URL.Query().Get("mints"), ",") {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		if _, err := solana.PublicKeyFromBase58(m); err != nil {
			httpError(w, fmt.Errorf("bad mint %q", m), http.StatusBadRequest)
			return
		}
		seen[m] = true
		mints = append(mints, m)
	}
	if len(mints) > 200 {
		httpError(w, errors.New("at most 200 mints"), http.StatusBadRequest)
		return
	}
	sort.Strings(mints) // stable chunks, so the 10-minute cache hits
	out := map[string]string{}
	if len(mints) > 0 {
		td, err := s.Deps.CG.TokensMulti(r.Context(), mints)
		if err != nil {
			httpError(w, err, http.StatusBadGateway)
			return
		}
		for m, t := range td {
			if strings.HasPrefix(t.ImageURL, "https://") && !strings.Contains(t.ImageURL, "missing") {
				out[m] = t.ImageURL
			}
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=600")
	writeJSON(w, map[string]any{"logos": out, "source": "/onchain/networks/solana/tokens/multi", "as_of": time.Now().UTC()})
}

// freshEntry is the pool's evaluation input on fresh data. The replay pool
// (DEMO_MODE only) keeps the live hard-block checks and takes its series,
// P0 and age from the recorded window.
func (s *Server) freshEntry(ctx context.Context, pool string) (*market.Entry, bool, error) {
	rp := s.V3.Replay
	if rp != nil && pool == rp.W.Pool {
		v, err := s.Deps.Load(market.WithFresh(ctx), pool)
		if err != nil {
			return nil, true, err
		}
		if !v.Blocked() {
			if err := rp.View(v, time.Now().Unix()); err != nil {
				return nil, true, err
			}
		}
		return &market.Entry{View: v}, true, nil
	}
	e, err := s.Deps.QuoteFresh(ctx, pool, s.Sample, s.Options)
	return e, false, err
}

func (s *Server) replayStart(w http.ResponseWriter, r *http.Request) {
	if s.V3.Replay == nil {
		httpError(w, errors.New("demo mode is off (DEMO_MODE=true enables the replay market)"), http.StatusNotFound)
		return
	}
	s.V3.Replay.Start(time.Now().Unix())
	writeJSON(w, s.V3.Replay.Info())
}

func (s *Server) loadCovers() {
	if s.V3.covers != nil {
		return
	}
	s.V3.covers = map[string]coverRecord{}
	if b, err := os.ReadFile(filepath.Join(s.V3.DataDir, "covers.json")); err == nil {
		_ = json.Unmarshal(b, &s.V3.covers)
	}
}

func (s *Server) saveCovers() {
	b, _ := json.MarshalIndent(s.V3.covers, "", " ")
	_ = os.WriteFile(filepath.Join(s.V3.DataDir, "covers.json"), b, 0o644)
}

// devnetMarket finds the staged devnet market for a mainnet pool.
func (v *V3) devnetMarket(pool string) (string, keeper.DeploymentMarket, bool) {
	if v.Dep == nil {
		return "", keeper.DeploymentMarket{}, false
	}
	for name, m := range v.Dep.Markets {
		if m.MainnetPool == pool {
			return name, m, true
		}
	}
	return "", keeper.DeploymentMarket{}, false
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"tenor_by_tier": s.V3.Decisions, "experimental": s.V3.Experimental, "split": time.Unix(s.V3.Model.Split, 0).UTC()}
	if s.V3.Replay != nil {
		out["replay"] = s.V3.Replay.Info()
	}
	if s.V3.Dep == nil {
		out["deployment_error"] = "no devnet deployment file (" + s.V3.DepPath + "): Add LP, Predict and Positions are unavailable"
	} else {
		out["deployment"] = json.RawMessage(mustRead(s.V3.DepPath))
	}
	writeJSON(w, out)
}

func mustRead(p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		return []byte("null")
	}
	return b
}

// rakeUSD reads the vault's rake balance minus subsidies in open quotes.
func (s *Server) rakeUSD(ctx context.Context) (float64, error) {
	vs, _, err := s.vaultState(ctx)
	if err != nil {
		return 0, err
	}
	avail := float64(vs.RakeBalance) / 1e6
	s.V3.mu.Lock()
	for _, q := range s.V3.quotes {
		if time.Since(q.Issued) < quoteTTL {
			avail -= float64(q.Args.Subsidy) / 1e6
		}
	}
	s.V3.mu.Unlock()
	return math.Max(0, avail), nil
}

func (s *Server) vaultState(ctx context.Context) (onchain.VaultState, uint64, error) {
	if s.V3.Dep == nil || s.V3.RPC == nil {
		return onchain.VaultState{}, 0, errors.New("no devnet deployment")
	}
	a := onchain.Derive(solana.MustPublicKeyFromBase58(s.V3.Dep.ProgramID))
	res, err := s.V3.RPC.GetMultipleAccountsWithOpts(ctx, []solana.PublicKey{a.VaultState, a.Vault}, &rpc.GetMultipleAccountsOpts{Commitment: rpc.CommitmentConfirmed})
	if err != nil {
		return onchain.VaultState{}, 0, err
	}
	if len(res.Value) != 2 || res.Value[0] == nil || res.Value[1] == nil {
		return onchain.VaultState{}, 0, errors.New("vault accounts not found on devnet")
	}
	vs, err := onchain.DecodeVaultState(res.Value[0].Data.GetBinary())
	if err != nil {
		return vs, 0, err
	}
	bal := binary.LittleEndian.Uint64(res.Value[1].Data.GetBinary()[64:72])
	return vs, bal, nil
}

type planReq struct {
	Pool     string  `json:"pool"`
	Amount   float64 `json:"amount"`
	CBps     int     `json:"c_bps"`
	HoldDays float64 `json:"hold_days"`
}

// plan: SPEC 9 POST /api/plan. A fresh view (no CoinGecko number older than
// 60 s), blocks re-checked, the validated tenor, Cover paused, the live
// premium; with cover on a staged market, the on-chain buy_cover arguments
// and a quote id valid for 60 s.
func (s *Server) plan(w http.ResponseWriter, r *http.Request) {
	var req planReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if req.Amount <= 0 {
		req.Amount = 1000
	}
	if req.HoldDays <= 0 {
		req.HoldDays = 7
	}
	if req.CBps != 0 && (req.CBps < 100 || req.CBps > 3000) {
		httpError(w, errors.New("c_bps must be 100..3000"), http.StatusBadRequest)
		return
	}
	defer s.track()
	ent, replay, err := s.freshEntry(r.Context(), req.Pool)
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	rake, rakeErr := s.rakeUSD(r.Context())
	e := s.Deps.Evaluate(ent.View, s.V3.Model, s.V3.Decisions, float64(req.CBps)/10_000, req.Amount, req.HoldDays, rake)
	numbers := map[string]Num{}
	for k, n := range ent.View.Numbers {
		numbers[k] = Num{n.Value, n.Source, n.AsOf}
	}
	out := map[string]any{"pool": req.Pool, "name": ent.View.Pool.Name, "token": ent.View.Symbol, "token_mint": ent.View.TokenMint, "eval": e, "numbers": numbers,
		"candles": quoteNote{ent.View.SeriesProv.Source, ent.View.SeriesProv.AsOf}, "experimental": s.V3.Experimental, "replay": replay}
	if rakeErr != nil {
		out["rake_error"] = rakeErr.Error()
	}
	name, dm, staged := s.V3.devnetMarket(req.Pool)
	out["devnet_enabled"] = staged
	if staged {
		out["devnet_market"] = map[string]any{"symbol": name, "market": dm.Market, "lb_pair": dm.LbPair, "test_mint": dm.TestMint, "decimals": dm.Decimals}
	}
	if e.Status == market.StatusBlocked || e.Plan == nil {
		writeJSON(w, out)
		return
	}
	pl := e.Plan
	out["swap_usdc"] = uint64(pl.SwapUSD * 1e6)
	out["safliq_swap_fee_usdc"] = uint64(math.Ceil(pl.SwapUSD * 1e6 * s.Deps.Params.SwapFee))
	if pl.Cover != nil && staged && req.CBps > 0 {
		cov := pl.Cover
		if e.CapUSD > 0 && cov.Coverage > e.CapUSD {
			out["cover_error"] = fmt.Sprintf("coverage $%.2f above the %s per-market cap for this tier (fewer than 10 test pools)", cov.Coverage, pricing.USD(e.CapUSD))
			writeJSON(w, out)
			return
		}
		now := time.Now().Unix()
		expiry := (now + e.TenorSec + onchain.ExpiryGrid/2) / onchain.ExpiryGrid * onchain.ExpiryGrid
		args := onchain.BuyCoverArgs{CBps: uint16(req.CBps), TenorSecs: uint32(e.TenorSec), V0: uint64(math.Round(pl.V0 * 1e6)), Curve: [16]uint32(pl.Curve),
			EntryPrice: uint64(math.Round(ent.View.Market.P0 * onchain.PriceScale)), ExpiryTS: expiry,
			Premium: uint64(math.Ceil(cov.Premium * 1e6)), Subsidy: uint64(math.Floor(cov.Subsidy * 1e6))}
		id := newID()
		q := &issued{ID: id, Pool: req.Pool, Market: dm.Market, Args: args, SwapUSDC: uint64(pl.SwapUSD * 1e6), PriceUSD: ent.View.Market.P0, Mint: ent.View.TokenMint, ExpPay: cov.ExpPayout, Issued: time.Now()}
		s.V3.mu.Lock()
		if s.V3.quotes == nil {
			s.V3.quotes = map[string]*issued{}
		}
		for k, old := range s.V3.quotes {
			if time.Since(old.Issued) > 5*quoteTTL {
				delete(s.V3.quotes, k)
			}
		}
		s.V3.quotes[id] = q
		s.V3.mu.Unlock()
		out["quote_id"], out["quote_valid_s"], out["buy_cover"] = id, quoteTTL.Seconds(), args
		out["quoter"] = s.V3.Quoter.PublicKey().String()
		out["min_out_slippage"] = 0.01
	}
	writeJSON(w, out)
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type submitReq struct {
	QuoteID string `json:"quote_id"`
	Tx      string `json:"tx"` // base64 wire transaction, signed by the user
}

var dlmmSwapDiscs = [][]byte{disc("swap"), disc("swap2")}

func disc(name string) []byte { h := sha256.Sum256([]byte("global:" + name)); return h[:8] }

// submit: SPEC 6.7 entry protection, field-by-field match of buy_cover with
// the quote, the 0.15% fee transfer and the swap min-out, then the quoter
// signs last and the backend sends.
func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	var req submitReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	s.V3.mu.Lock()
	q := s.V3.quotes[req.QuoteID]
	s.V3.mu.Unlock()
	if q == nil {
		httpError(w, errors.New("unknown quote: re-quote"), http.StatusBadRequest)
		return
	}
	if time.Since(q.Issued) > quoteTTL {
		httpError(w, errors.New("quote older than 60 s: re-quote"), http.StatusConflict)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Tx)
	if err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	tx, err := solana.TransactionFromBytes(raw)
	if err != nil {
		httpError(w, fmt.Errorf("decode transaction: %w", err), http.StatusBadRequest)
		return
	}
	if err := s.checkTx(r.Context(), tx, q); err != nil {
		httpError(w, err, http.StatusConflict)
		return
	}
	// Re-check freshness, blocks and Cover paused on fresh data (6.7.2-3).
	ent, replay, err := s.freshEntry(r.Context(), q.Pool)
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	if ent.View.Blocked() {
		httpError(w, errors.New("token is hard-blocked"), http.StatusConflict)
		return
	}
	e := s.Deps.Evaluate(ent.View, s.V3.Model, s.V3.Decisions, 0, 1000, 7, 0)
	if e.Paused != "" {
		httpError(w, errors.New("Cover paused: "+e.Paused), http.StatusConflict)
		return
	}
	p := ent.View.Market.P0
	if math.Abs(p/q.PriceUSD-1) > 0.015 {
		httpError(w, fmt.Errorf("price moved %.2f%% since the quote: re-quote", 100*(p/q.PriceUSD-1)), http.StatusConflict)
		return
	}
	// 6.7.1 price deviation: latest price within 3% of the 15-minute TWAP
	// (the replay market's latest price is the last replayed minute).
	if replay {
		ser := ent.View.Series
		if c, ok := ser.TWAP(ser.End()+60, 1); ok && math.Abs(c/p-1) > 0.03 {
			httpError(w, fmt.Errorf("replayed price %.6g is %.1f%% off its 15-minute TWAP: re-quote", c, 100*(c/p-1)), http.StatusConflict)
			return
		}
	} else if px, _, err := s.Deps.CG.TokenPrices(r.Context(), []string{q.Mint}); err == nil {
		if spot := px[q.Mint]; spot > 0 && math.Abs(spot/p-1) > 0.03 {
			httpError(w, fmt.Errorf("price %.6g is %.1f%% off its 15-minute TWAP: re-quote", spot, 100*(spot/p-1)), http.StatusConflict)
			return
		}
	} else {
		httpError(w, fmt.Errorf("live price check: %w", err), http.StatusBadGateway)
		return
	}
	quoter := s.V3.Quoter
	if _, err := tx.PartialSign(func(k solana.PublicKey) *solana.PrivateKey {
		if k.Equals(quoter.PublicKey()) {
			return &quoter
		}
		return nil
	}); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	if err := keeper.SendSigned(r.Context(), s.V3.RPC, tx); err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	s.V3.mu.Lock()
	s.loadCovers()
	s.V3.covers[fmt.Sprintf("%s:%d", q.Market, q.Args.ExpiryTS)+":"+tx.Signatures[0].String()] = coverRecord{ExpectedPayout: q.ExpPay, Premium: float64(q.Args.Premium) / 1e6, At: time.Now().UTC()}
	s.saveCovers()
	delete(s.V3.quotes, q.ID)
	s.V3.mu.Unlock()
	writeJSON(w, map[string]any{"signature": tx.Signatures[0].String()})
}

func (s *Server) checkTx(ctx context.Context, tx *solana.Transaction, q *issued) error {
	if s.V3.Dep == nil {
		return errors.New("no devnet deployment")
	}
	a := onchain.Derive(solana.MustPublicKeyFromBase58(s.V3.Dep.ProgramID))
	msg := tx.Message
	if len(msg.AddressTableLookups) > 0 {
		// Resolve lookups so account indexes can be read.
		tables := map[solana.PublicKey]solana.PublicKeySlice{}
		for _, l := range msg.AddressTableLookups {
			st, err := s.V3.RPC.GetAccountInfo(ctx, l.AccountKey)
			if err != nil {
				return fmt.Errorf("lookup table: %w", err)
			}
			d := st.Value.Data.GetBinary()
			var keys solana.PublicKeySlice
			for i := 56; i+32 <= len(d); i += 32 {
				keys = append(keys, solana.PublicKeyFromBytes(d[i:i+32]))
			}
			tables[l.AccountKey] = keys
		}
		if err := msg.SetAddressTables(tables); err != nil {
			return err
		}
	}
	keys, err := msg.GetAllKeys()
	if err != nil {
		return err
	}
	var buy *onchain.BuyCoverArgs
	var feeOK bool
	var swapMinOut uint64
	var swapIn uint64
	var marketOK bool
	for _, ci := range msg.Instructions {
		prog := keys[ci.ProgramIDIndex]
		data := []byte(ci.Data)
		acc := func(i int) solana.PublicKey {
			if i < len(ci.Accounts) {
				return keys[ci.Accounts[i]]
			}
			return solana.PublicKey{}
		}
		switch {
		case prog.Equals(a.Program) && len(data) >= 8 && string(data[:8]) == string(onchain.BuyCoverDisc):
			if buy != nil {
				return errors.New("more than one buy_cover")
			}
			b, err := onchain.DecodeBuyCover(data)
			if err != nil {
				return err
			}
			buy = &b
			if !acc(1).Equals(s.V3.Quoter.PublicKey()) {
				return errors.New("buy_cover quoter account is not the backend quoter")
			}
			marketOK = acc(3).String() == q.Market
		case prog.Equals(a.Program):
			return errors.New("unexpected Safliq instruction in an Add LP transaction")
		case prog.Equals(onchain.TokenProgram) && len(data) >= 9 && (data[0] == 3 || data[0] == 12):
			dest := acc(1)
			if data[0] == 12 {
				dest = acc(2)
			}
			if dest.Equals(a.Treasury) && binary.LittleEndian.Uint64(data[1:9]) >= uint64(math.Ceil(float64(q.SwapUSDC)*s.Deps.Params.SwapFee)) {
				feeOK = true
			}
		case prog.Equals(onchain.DLMMProgram) && len(data) >= 24:
			for _, d := range dlmmSwapDiscs {
				if string(data[:8]) == string(d) {
					swapIn = binary.LittleEndian.Uint64(data[8:16])
					swapMinOut = binary.LittleEndian.Uint64(data[16:24])
				}
			}
		}
	}
	if buy == nil {
		return errors.New("no buy_cover in the transaction")
	}
	if !marketOK {
		return errors.New("buy_cover market does not match the quote")
	}
	if *buy != q.Args {
		return fmt.Errorf("buy_cover arguments do not match the quote")
	}
	if !feeOK {
		return errors.New("missing the 0.15% swap fee transfer to the treasury")
	}
	if swapIn > 0 {
		// Min-out at most 1% below the quoted output, the quoted output
		// being swap_in / devnet price; a 1% impact allowance is added for
		// the devnet pool's depth (decisions.md).
		dm, ok := s.V3.devnetByMarket(q.Market)
		if !ok {
			return errors.New("market not staged")
		}
		px, err := s.devnetPrice(ctx, dm)
		if err != nil {
			return err
		}
		expected := float64(swapIn) / 1e6 / px * math.Pow(10, float64(dm.Decimals))
		if float64(swapMinOut) < expected*0.98 {
			return fmt.Errorf("swap min-out %d is looser than 1%% slippage (+1%% depth) on %.0f", swapMinOut, expected)
		}
	}
	return nil
}

func (v *V3) devnetByMarket(market string) (keeper.DeploymentMarket, bool) {
	if v.Dep == nil {
		return keeper.DeploymentMarket{}, false
	}
	for _, m := range v.Dep.Markets {
		if m.Market == market {
			return m, true
		}
	}
	return keeper.DeploymentMarket{}, false
}

// devnetPrice is the devnet pool's active-bin price in USD per whole token,
// used only to check the swap's min-out (never for pricing or settlement).
func (s *Server) devnetPrice(ctx context.Context, m keeper.DeploymentMarket) (float64, error) {
	st, err := s.V3.RPC.GetAccountInfo(ctx, solana.MustPublicKeyFromBase58(m.LbPair))
	if err != nil {
		return 0, err
	}
	d := st.Value.Data.GetBinary()
	if len(d) < 84 {
		return 0, errors.New("short lb_pair")
	}
	// LbPair (bytemuck): active_id i32 @76, bin_step u16 @80 (SPEC 17 IDL check).
	active := int32(binary.LittleEndian.Uint32(d[76:80]))
	step := binary.LittleEndian.Uint16(d[80:82])
	perLamport := math.Pow(1+float64(step)/10_000, float64(active))
	return perLamport * math.Pow(10, float64(m.Decimals)-6), nil
}

// ------------------------------------------------------------------ reads

func (s *Server) needKeeper(w http.ResponseWriter) bool {
	if s.V3.Keeper == nil {
		httpError(w, errors.New("no devnet deployment configured: "+s.V3.DepPath), http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (s *Server) roundsList(w http.ResponseWriter, r *http.Request) {
	if !s.needKeeper(w) {
		return
	}
	k := s.V3.Keeper
	rs, err := k.Rounds(r.Context())
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	bets, err := s.allBets(r.Context())
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 30
	}
	var out []map[string]any
	for i, x := range rs {
		if i >= limit {
			break
		}
		var total uint64
		for _, t := range x.Totals {
			total += t
		}
		implied := make([]float64, 8)
		botStake := make([]uint64, 8)
		for j, t := range x.Totals {
			if total > 0 {
				implied[j] = float64(t) / float64(total)
			}
		}
		var myBets []onchain.Bet
		for _, b := range bets[x.Address.String()] {
			if b.Bot {
				botStake[b.Range] += b.Amount
			}
			if o := r.URL.Query().Get("owner"); o != "" && b.Owner.String() == o {
				myBets = append(myBets, b)
			}
		}
		out = append(out, map[string]any{"round": x, "meta": k.Meta(x.Address.String()), "total": total, "implied": implied, "bot_stake": botStake, "my_bets": myBets,
			"source": "devnet program account " + x.Address.String()})
	}
	writeJSON(w, map[string]any{"rounds": out, "tokens": s.predictTokenSeries(r.Context(), rs), "new_tokens": k.NewTokens(), "as_of": time.Now().UTC(), "keeper_last_tick": k.LastTick, "keeper_error": k.LastErr})
}

// predictTokenSeries: for each Predict token, the last 60 one-minute closes
// and the 24h change of the reference pool its latest round was ranged on
// (CoinGecko onchain OHLCV, the same candles settlement uses). Errors are
// returned per token, never replaced by a number.
func (s *Server) predictTokenSeries(ctx context.Context, rs []onchain.Round) map[string]any {
	k := s.V3.Keeper
	out := map[string]any{}
	now := time.Now().Unix()
	for _, x := range rs {
		m := k.Meta(x.Address.String())
		if m == nil || out[m.Symbol] != nil {
			continue
		}
		pool := market.RangePool(m.RangeSource)
		if pool == "" {
			continue
		}
		cs, prov, err := s.Deps.CG.MinuteCandles(ctx, pool, m.Mint, now-86400-120, now)
		if err != nil {
			out[m.Symbol] = map[string]any{"error": err.Error()}
			continue
		}
		var closes []float64
		var ts []int64
		for _, c := range cs {
			if c.Close > 0 {
				closes = append(closes, c.Close)
				ts = append(ts, c.TS)
			}
		}
		if len(closes) < 2 {
			out[m.Symbol] = map[string]any{"error": "no candles yet", "source": prov.Source}
			continue
		}
		last := closes[len(closes)-1]
		var dayAgo float64
		for i, t := range ts {
			if t >= ts[len(ts)-1]-86400 {
				dayAgo = closes[i]
				break
			}
		}
		var hour []float64
		for i, t := range ts {
			if t > ts[len(ts)-1]-3600 {
				hour = append(hour, closes[i])
			}
		}
		row := map[string]any{"price": last, "close_60m": hour, "last_ts": ts[len(ts)-1], "source": prov.Source, "as_of": prov.AsOf, "kind": m.Kind, "mint": m.Mint}
		if m.Supply != nil {
			// New tokens are shown as market cap: price x mainnet mint supply.
			row["supply"] = m.Supply
		}
		if dayAgo > 0 && ts[len(ts)-1]-ts[0] >= 86400-600 {
			row["change_24h"] = last/dayAgo - 1
		}
		out[m.Symbol] = row
	}
	return out
}

func (s *Server) allBets(ctx context.Context) (map[string][]onchain.Bet, error) {
	k := s.V3.Keeper
	accs, err := k.RPC.GetProgramAccountsWithOpts(ctx, k.Addr.Program, &rpc.GetProgramAccountsOpts{Commitment: rpc.CommitmentConfirmed,
		Filters: []rpc.RPCFilter{{Memcmp: &rpc.RPCFilterMemcmp{Offset: 0, Bytes: onchain.AccountDisc("Bet")}}}})
	if err != nil {
		return nil, err
	}
	out := map[string][]onchain.Bet{}
	for _, a := range accs {
		b, err := onchain.DecodeBet(a.Pubkey, a.Account.Data.GetBinary())
		if err == nil {
			out[b.Round.String()] = append(out[b.Round.String()], b)
		}
	}
	return out, nil
}

func (s *Server) positions(w http.ResponseWriter, r *http.Request) {
	if !s.needKeeper(w) {
		return
	}
	owner := r.URL.Query().Get("owner")
	if _, err := solana.PublicKeyFromBase58(owner); err != nil {
		httpError(w, errors.New("owner must be a base58 public key"), http.StatusBadRequest)
		return
	}
	k := s.V3.Keeper
	cs, err := k.Covers(r.Context())
	if err != nil {
		httpError(w, err, http.StatusBadGateway)
		return
	}
	// Prices only for the markets this owner has an active cover on.
	var mints []string
	seenMint := map[string]bool{}
	for _, c := range cs {
		if c.Owner.String() != owner || c.Status != onchain.StatusActive {
			continue
		}
		if dm, ok := s.V3.devnetByMarket(c.Market.String()); ok && !dm.Replay && !seenMint[dm.MainnetMint] {
			seenMint[dm.MainnetMint] = true
			mints = append(mints, dm.MainnetMint)
		}
	}
	px, prov, perr := map[string]float64{}, coingecko.Provenance{}, error(nil)
	if len(mints) > 0 {
		px, prov, perr = s.Deps.CG.TokenPrices(r.Context(), mints)
	}
	var out []map[string]any
	for _, c := range cs {
		if c.Owner.String() != owner {
			continue
		}
		dm, _ := s.V3.devnetByMarket(c.Market.String())
		row := map[string]any{"cover": c, "market": dm, "settlement": k.Settlement(c.Market.String(), c.ExpiryTS)}
		spot, src, at := px[dm.MainnetMint], prov.Source, prov.AsOf
		if perr != nil {
			spot = 0
		}
		if rp := s.V3.Replay; dm.Replay {
			// The replay market's live price is the replayed 15-minute TWAP.
			spot = 0
			if rp != nil {
				if ser, err := rp.Series(time.Now().Unix()); err == nil {
					if p, ok := ser.TWAP(ser.End()+60, s.Deps.Params.TWAPMinutes); ok {
						spot, src, at = p, "REPLAY "+rp.Prov.Source, time.Now().UTC()
					}
				}
			}
		}
		if c.Status == onchain.StatusActive {
			// Price path since the cover was bought, for the Positions chart.
			if dm.Replay {
				if rp := s.V3.Replay; rp != nil {
					if ser, err := rp.Series(time.Now().Unix()); err == nil {
						row["series"] = seriesSince(ser, c.CreatedAt, "REPLAY "+rp.Prov.Source, time.Now().UTC())
					}
				}
			} else if v, err := s.Deps.Load(r.Context(), dm.MainnetPool); err == nil && len(v.Series.Close) > 0 {
				row["series"] = seriesSince(v.Series, c.CreatedAt, v.SeriesProv.Source, v.SeriesProv.AsOf)
			}
		}
		if c.Status == onchain.StatusActive && spot > 0 {
			price := uint64(math.Round(spot * onchain.PriceScale))
			if pay, err := pricing.ProportionalPayout(c.Coverage, c.EntryPrice, price, pricing.Curve(c.Curve)); err == nil {
				row["current_payout_usdc"] = Num{float64(pay) / 1e6, src, at}
				row["current_price_usd"] = Num{spot, src, at}
			}
		}
		out = append(out, row)
	}
	resp := map[string]any{"covers": out, "as_of": time.Now().UTC()}
	if perr != nil {
		resp["price_error"] = perr.Error()
	}
	writeJSON(w, resp)
}

// seriesSince returns the minute closes from `since` (at least the last
// hour) to the end of s, at most 120 points, carried forward over minutes
// without a trade. Closes are CoinGecko minute candles (or the replay).
func seriesSince(s pricing.Series, since int64, source string, asOf time.Time) map[string]any {
	from := since
	if end := s.End(); end-from < 3600 {
		from = end - 3600
	}
	var pts []float64
	var last float64
	for i, c := range s.Close {
		ts := s.Start + int64(i)*60
		if c > 0 {
			last = c
		}
		if ts >= from && last > 0 {
			pts = append(pts, last)
		}
	}
	step := 1
	for len(pts)/step > 120 {
		step++
	}
	var out []float64
	for i := 0; i < len(pts); i += step {
		out = append(out, pts[i])
	}
	if len(pts) > 0 && (len(pts)-1)%step != 0 {
		out = append(out, pts[len(pts)-1])
	}
	return map[string]any{"from": from, "to": s.End(), "close": out, "source": source, "as_of": asOf}
}

// vault: SPEC 6.11 vault health and coverage ratio.
func (s *Server) vault(w http.ResponseWriter, r *http.Request) {
	vs, bal, err := s.vaultState(r.Context())
	if err != nil {
		httpError(w, err, http.StatusServiceUnavailable)
		return
	}
	var stagedAt time.Time
	if s.V3.Dep != nil {
		var d struct {
			StagedAt time.Time `json:"staged_at"`
		}
		_ = json.Unmarshal(mustRead(s.V3.DepPath), &d)
		stagedAt = d.StagedAt
	}
	nav := float64(bal-vs.RakeBalance) / 1e6
	days := math.Max(1, time.Since(stagedAt).Hours()/24)
	if stagedAt.IsZero() {
		days = 1
	}
	window := math.Min(days, 7)
	// Inflows since launch, averaged per day over min(days, 7) (SPEC 6.11).
	daily := (float64(vs.RakeTotal) + float64(vs.PremiumsTotal)) / 1e6 / days
	bootstrap := 0.0
	if days <= 7 {
		bootstrap = s.Deps.Params.BootstrapNAVShare * nav
	}
	// Expected payout of open covers, from the quotes they were bought at.
	s.V3.mu.Lock()
	s.loadCovers()
	var exp float64
	cs, _ := s.V3.Keeper.Covers(r.Context())
	open := map[string]bool{}
	for _, c := range cs {
		if c.Status == onchain.StatusActive {
			open[fmt.Sprintf("%s:%d", c.Market, c.ExpiryTS)] = true
		}
	}
	for k, c := range s.V3.covers {
		if len(k) > 0 {
			key := k[:lastColon(k)]
			if open[key] {
				exp += c.ExpectedPayout
			}
		}
	}
	s.V3.mu.Unlock()
	capacity := 3 * (daily + bootstrap)
	var ratio any
	if exp > 0 {
		ratio = capacity / exp
	}
	src := "devnet program account " + vs.Vault.String()
	now := time.Now().UTC()

	// Daily flows for the last 30 days, from the program's own accounts:
	// in = premium into the vault (premium minus the 10% app fee, as
	// buy_cover moves it) on the purchase day plus the rake of settled
	// rounds on their close day; out = cover payouts on the expiry day.
	type day struct {
		Day      string  `json:"day"`
		Premiums float64 `json:"premiums"`
		Rake     float64 `json:"rake"`
		Payouts  float64 `json:"payouts"`
	}
	days30 := make([]day, 30)
	idx := map[string]int{}
	for i := range days30 {
		d := now.AddDate(0, 0, i-29).Format("2006-01-02")
		days30[i].Day = d
		idx[d] = i
	}
	at := func(ts int64) (int, bool) {
		i, ok := idx[time.Unix(ts, 0).UTC().Format("2006-01-02")]
		return i, ok
	}
	exposure := map[string]float64{}
	for _, c := range cs {
		if i, ok := at(c.CreatedAt); ok {
			days30[i].Premiums += float64(c.Premium-c.Premium*1000/10_000) / 1e6
		}
		if c.Payout > 0 {
			if i, ok := at(c.ExpiryTS); ok {
				days30[i].Payouts += float64(c.Payout) / 1e6
			}
		}
		if c.Status == onchain.StatusActive {
			name := c.Market.String()
			if dm, ok := s.V3.devnetByMarket(name); ok {
				name = dm.Mirrors
			}
			exposure[name] += float64(c.Coverage) / 1e6
		}
	}
	if rs, err := s.V3.Keeper.Rounds(r.Context()); err == nil {
		for _, rd := range rs {
			if rd.Status == onchain.RoundSettled && rd.Rake > 0 {
				if i, ok := at(rd.CloseTS); ok {
					days30[i].Rake += float64(rd.Rake) / 1e6
				}
			}
		}
	}
	var sharePrice any
	a := onchain.Derive(solana.MustPublicKeyFromBase58(s.V3.Dep.ProgramID))
	if sup, err := s.V3.RPC.GetTokenSupply(r.Context(), a.ShareMint, rpc.CommitmentConfirmed); err == nil && sup.Value != nil {
		if n, err := strconv.ParseFloat(sup.Value.Amount, 64); err == nil && n > 0 {
			sharePrice = nav / (n / 1e6)
		}
	}

	writeJSON(w, map[string]any{
		"daily": days30, "exposure": exposure, "share_price": sharePrice, "share_mint": a.ShareMint.String(),
		"nav_usdc": Num{nav, src, now}, "balance_usdc": Num{float64(bal) / 1e6, src, now}, "locked_usdc": Num{float64(vs.Locked) / 1e6, src, now},
		"rake_balance_usdc": Num{float64(vs.RakeBalance) / 1e6, src, now}, "premiums_total_usdc": Num{float64(vs.PremiumsTotal) / 1e6, src, now},
		"rake_total_usdc": Num{float64(vs.RakeTotal) / 1e6, src, now}, "fees_total_usdc": Num{float64(vs.FeesTotal) / 1e6, src, now},
		"subsidies_total_usdc": Num{float64(vs.SubsidiesTotal) / 1e6, src, now}, "payouts_total_usdc": Num{float64(vs.PayoutsTotal) / 1e6, src, now},
		"escrow_owed_usdc": Num{float64(vs.EscrowOwed) / 1e6, src, now}, "covers": vs.CoverCount,
		"coverage_ratio": ratio, "capacity_per_day": capacity / 3, "bootstrap_allowance_per_day": bootstrap, "expected_payout_open": exp,
		"days_since_launch": days, "average_window_days": window, "staged_at": stagedAt,
		"lock_cap_share": 0.30, "per_market_cap_bps": vs.PerMarketCapBps,
	})
}

func lastColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			return i
		}
	}
	return len(s)
}

// route: minimal best-pool router (SPEC 9): the token's DLMM pools in the
// current scan ranked by net APR after cover (fee yield - entry cost -
// premium, each as APR), best first.
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	sc, err := s.current()
	if err != nil {
		httpError(w, err, http.StatusServiceUnavailable)
		return
	}
	tok := r.URL.Query().Get("token")
	type row struct {
		Pool   string  `json:"pool"`
		Name   string  `json:"name"`
		Status string  `json:"status"`
		Tier   string  `json:"tier"`
		NetAPR float64 `json:"net_apr_after_cover"`
		FeeAPR float64 `json:"fee_apr"`
		Lower  float64 `json:"range_lower"`
		Upper  float64 `json:"range_upper"`
		Staged bool    `json:"devnet_enabled"`
	}
	var rows []row
	for _, e := range sc.Entries {
		if e.View.TokenMint != tok || e.Eval == nil || e.Eval.Plan == nil {
			continue
		}
		_, _, staged := s.V3.devnetMarket(e.View.Pool.Address)
		pl := e.Eval.Plan
		rows = append(rows, row{e.View.Pool.Address, e.View.Pool.Name, e.Eval.Status, e.Eval.Tier, pl.NetAPR, pl.FeeAPR, pl.Lower, pl.Upper, staged})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].NetAPR > rows[j].NetAPR })
	writeJSON(w, map[string]any{"token": tok, "pools": rows, "scanned_at": sc.At, "source": "safliq pricing over the current scan"})
}
