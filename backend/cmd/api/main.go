// Command api serves the web app (SPEC 9): Explore, plans and quotes, the
// quoter co-sign in /api/submit, rounds, positions, vault and calibration,
// and runs the keeper (prices, Predict rounds, cover settlement, BOT) when a
// devnet deployment and keys are configured.
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/api
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"safliq/backend/rpcpool"
	"syscall"
	"time"

	"safliq/backend/api"
	"safliq/backend/chain"
	"safliq/backend/coingecko"
	"safliq/backend/keeper"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
	"safliq/backend/market"
	"safliq/backend/pricing"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cg, err := coingecko.New(coingecko.Options{})
	if err != nil {
		log.Error("coingecko", "err", err)
		os.Exit(1)
	}
	defer cg.Close()
	d := &market.Deps{CG: cg, Chain: chain.New(os.Getenv("MAINNET_RPC_URL")), Params: pricing.Defaults()}
	mode := env("SAMPLE_MODE", "onchain")
	so := market.DefaultSampleOptions()
	so.Mode = mode
	so.Log = func(f string, a ...any) { log.Info(fmt.Sprintf(f, a...)) }
	// v1 cohort sample: only the legacy classification reads it; reused as built.
	sample, err := d.LoadOrBuildSample(ctx, filepath.Join("data", fmt.Sprintf("sample_%s_24h.json", mode)), 24, 30*24*time.Hour, so)
	if err != nil {
		log.Error("sample", "err", err)
		os.Exit(1)
	}
	v3, err := loadV3(ctx, d, log)
	if err != nil {
		log.Error("v3", "err", err)
		os.Exit(1)
	}
	s := &api.Server{Deps: d, Sample: sample, Options: market.DefaultScanOptions(), Refresh: 5 * time.Minute, Usage: api.LoadUsage(filepath.Join("data", "coingecko_usage.json")),
		CalibrationPath: env("CALIBRATION_FILE", filepath.Join("data", "calibration_v3.json")), Log: log, V3: v3}
	if v3.Keeper != nil {
		v3.Keeper.NewTokenCandidates = s.NewTokenCandidates
	}
	go s.Run(ctx)
	if v3.Keeper != nil && env("KEEPER", "on") == "on" {
		go v3.Keeper.Run(ctx)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	s.Routes(mux)
	s.RoutesV3(mux)
	listen := env("LISTEN", "127.0.0.1:8080")
	srv := &http.Server{Addr: listen, Handler: cors(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sh)
	}()
	log.Info("safliq api listening", "addr", listen, "sample", mode)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", env("CORS_ORIGIN", "*"))
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loadV3 fits the validated Cover v2 model (same split as cmd/validate) and
// loads the devnet deployment and keys. Missing deployment or keys leave
// the chain routes off with a stated reason; nothing is invented.
func loadV3(ctx context.Context, d *market.Deps, log *slog.Logger) (*api.V3, error) {
	var smp market.Sample
	b, err := os.ReadFile(env("SAMPLE_V3", filepath.Join("data", "sample_v3.json")))
	if err != nil {
		return nil, fmt.Errorf("validated sample: %w", err)
	}
	if err := json.Unmarshal(b, &smp); err != nil {
		return nil, err
	}
	pos, _, err := pricing.SpotPosition(1, 1000, d.Params.BinStepBps, d.Params.BinsBelow, d.Params.BinsAbove)
	if err != nil {
		return nil, err
	}
	split := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC).Unix()
	model := pricing.FitCoverModel(d.Params, smp.StateWindows, split, pricing.CurveFromPosition(pos))
	log.Info("cover model fitted", "windows", len(smp.StateWindows), "vol_cuts", model.Cuts)
	dec, exp, err := market.LoadDecisions(env("CALIBRATION_FILE", filepath.Join("data", "calibration_v3.json")))
	if err != nil {
		return nil, err
	}
	v := &api.V3{Model: model, Decisions: dec, Experimental: exp, DepPath: env("DEPLOYMENT_FILE", filepath.Join("..", "deployments", "devnet.json")), DataDir: "data"}
	if os.Getenv("DEMO_MODE") == "true" {
		// SPEC 12: the replay market, only in demo mode.
		rp, err := d.LoadReplay(ctx, env("REPLAY_FILE", filepath.Join("..", "deployments", "replay.json")), filepath.Join("data", "replay_state.json"))
		if err != nil {
			return nil, fmt.Errorf("replay: %w", err)
		}
		v.Replay = rp
		log.Info("demo mode: replay market loaded", "pool", rp.W.Pool, "candles", len(rp.Candles))
	}
	dep, err := keeper.LoadDeployment(v.DepPath)
	if err != nil {
		log.Warn("no devnet deployment: chain routes off", "err", err)
		return v, nil
	}
	v.Dep = dep
	v.RPC = rpcpool.Client(env("DEVNET_RPC_URL", rpc.DevNet_RPC))
	key := func(name string) (solana.PrivateKey, error) {
		p := os.Getenv(name)
		if p == "" {
			return nil, fmt.Errorf("%s not set", name)
		}
		return solana.PrivateKeyFromSolanaKeygenFile(p)
	}
	if v.Quoter, err = key("QUOTER_KEYPAIR"); err != nil {
		log.Warn("quoter key missing: /api/submit off", "err", err)
	}
	oracle, err := key("ORACLE_KEYPAIR")
	if err != nil {
		log.Warn("oracle key missing: keeper off", "err", err)
		return v, nil
	}
	bot, _ := key("BOT_KEYPAIR")
	v.Keeper = keeper.New(v.RPC, d, dep, oracle, bot, "data", log)
	v.Keeper.Replay = v.Replay
	return v, nil
}
