// Command api serves the Explore data for the web app (M2): the scanned
// pool list, quotes, heat and calibration. It needs no keypair; the keeper
// and cosigning endpoints arrive with the program (M3).
//
//	cd backend && set -a && . ./.env && set +a && go run ./cmd/api
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"safliq/backend/api"
	"safliq/backend/chain"
	"safliq/backend/coingecko"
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
	sample, err := d.LoadOrBuildSample(ctx, filepath.Join("data", fmt.Sprintf("sample_%s_24h.json", mode)), 24, 12*time.Hour, so)
	if err != nil {
		log.Error("sample", "err", err)
		os.Exit(1)
	}
	s := &api.Server{Deps: d, Sample: sample, Options: market.DefaultScanOptions(), Refresh: 5 * time.Minute, Usage: api.LoadUsage(filepath.Join("data", "coingecko_usage.json")),
		CalibrationPath: env("CALIBRATION_FILE", filepath.Join("data", "calibration.json")), Log: log}
	go s.Run(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	s.Routes(mux)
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
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
