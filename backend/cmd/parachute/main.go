// Command parachute runs the Parachute backend: the oracle pusher and
// settlement keeper, plus a small read API for the web app.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"

	"parachute/backend/internal/indexer"
	"parachute/backend/internal/keeper"
	"parachute/backend/internal/program"
	"parachute/backend/internal/pyth"
	"parachute/backend/internal/venues"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	programID, err := solana.PublicKeyFromBase58(os.Getenv("PROGRAM_ID"))
	if err != nil {
		log.Error("PROGRAM_ID is missing or invalid", "err", err)
		os.Exit(1)
	}
	signer, err := solana.PrivateKeyFromSolanaKeygenFile(env("ORACLE_KEYPAIR", "../.keys/deployer.json"))
	if err != nil {
		log.Error("cannot read ORACLE_KEYPAIR", "err", err)
		os.Exit(1)
	}
	addr, err := program.Derive(programID)
	if err != nil {
		log.Error("derive addresses", "err", err)
		os.Exit(1)
	}
	interval, _ := time.ParseDuration(env("TICK", "4s"))
	demo := env("DEMO_MODE", "true") == "true"
	demoToken := os.Getenv("DEMO_TOKEN")
	listen := env("LISTEN", "127.0.0.1:8080")
	if demo && demoToken == "" && !isLoopback(listen) {
		// The shock endpoint moves the oracle price; never expose it unauthenticated.
		log.Error("DEMO_MODE is on and LISTEN is not loopback: set DEMO_TOKEN or DEMO_MODE=false", "listen", listen)
		os.Exit(1)
	}

	rpcURL := env("RPC_URL", rpc.DevNet_RPC)
	k := &keeper.Keeper{
		RPC: rpc.New(rpcURL),
		// Read Pyth from PYTH_RPC_URL, falling back to RPC_URL, then public devnet.
		Pyth:        pyth.New(os.Getenv("PYTH_RPC_URL"), rpcURL, rpc.DevNet_RPC),
		Addr:        addr,
		Signer:      signer,
		Interval:    interval,
		Log:         log,
		HistoryFile: env("HISTORY_FILE", "data/price-history.json"),
	}
	if dir := filepath.Dir(k.HistoryFile); dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	k.LoadHistory()

	idx := &indexer.Indexer{
		RPC: k.RPC, Program: programID, Vault: addr.Vault, Log: log,
		File: env("ACTIVITY_FILE", "data/activity.json"),
	}
	idx.Load()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go k.Run(ctx)
	go idx.Run(ctx, 10*time.Second)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"ok": true, "program": programID, "oracle": signer.PublicKey(),
			"demoMode": demo, "demoNeedsToken": demoToken != "",
		})
	})
	mux.HandleFunc("GET /api/price", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, k.Status())
	})
	mux.HandleFunc("GET /api/vault", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := k.Config(r.Context())
		if err != nil {
			httpError(w, err, http.StatusBadGateway)
			return
		}
		bal, err := k.RPC.GetTokenAccountBalance(r.Context(), addr.Vault, rpc.CommitmentConfirmed)
		if err != nil {
			httpError(w, err, http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"config": cfg, "vaultBalance": bal.Value.Amount, "addresses": addr})
	})
	mux.HandleFunc("GET /api/covers", func(w http.ResponseWriter, r *http.Request) {
		var owner *solana.PublicKey
		if s := r.URL.Query().Get("owner"); s != "" {
			pk, err := solana.PublicKeyFromBase58(s)
			if err != nil {
				httpError(w, err, http.StatusBadRequest)
				return
			}
			owner = &pk
		}
		covers, err := k.Covers(r.Context(), owner)
		if err != nil {
			httpError(w, err, http.StatusBadGateway)
			return
		}
		writeJSON(w, covers)
	})
	mux.HandleFunc("GET /api/activity", func(w http.ResponseWriter, r *http.Request) {
		wallet := r.URL.Query().Get("wallet")
		if _, err := solana.PublicKeyFromBase58(wallet); err != nil {
			httpError(w, fmt.Errorf("wallet must be a base58 address"), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"events": idx.Activity(wallet), "summary": idx.Summary(wallet)})
	})
	venueClient := venues.New()
	mux.HandleFunc("GET /api/positions", func(w http.ResponseWriter, r *http.Request) {
		wallet := r.URL.Query().Get("wallet")
		if _, err := solana.PublicKeyFromBase58(wallet); err != nil {
			httpError(w, fmt.Errorf("wallet must be a base58 address"), http.StatusBadRequest)
			return
		}
		writeJSON(w, venueClient.Positions(r.Context(), wallet))
	})
	mux.HandleFunc("POST /api/demo/shock", func(w http.ResponseWriter, r *http.Request) {
		if !demo {
			http.Error(w, "demo mode is off", http.StatusForbidden)
			return
		}
		if demoToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Demo-Token")), []byte(demoToken)) != 1 {
			http.Error(w, "missing or wrong X-Demo-Token", http.StatusUnauthorized)
			return
		}
		pct, err1 := strconv.ParseFloat(r.URL.Query().Get("pct"), 64)
		secs, err2 := strconv.Atoi(env2(r.URL.Query().Get("seconds"), "90"))
		if err1 != nil || err2 != nil || pct < -50 || pct > 50 || secs < 0 || secs > 600 {
			http.Error(w, "pct must be in [-50, 50] and seconds in [0, 600]", http.StatusBadRequest)
			return
		}
		writeJSON(w, k.SetShock(pct, time.Duration(secs)*time.Second))
	})

	srv := &http.Server{Addr: listen, Handler: cors(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Info("parachute backend listening", "addr", listen, "program", programID, "oracle", signer.PublicKey(), "demo", demo)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

func env2(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, err error, code int) {
	http.Error(w, err.Error(), code)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", env("CORS_ORIGIN", "*"))
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Demo-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
