// Command admin runs the program's admin instructions on devnet.
//
//	admin status
//	admin set-params -fee-bps 1000 -sigma-bps 450 -max-util-bps 3000 [-oracle <pubkey>]
//	admin claim-fees
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"

	"log/slog"

	"parachute/backend/internal/keeper"
	"parachute/backend/internal/program"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: admin [-program ID] [-keypair FILE] [-rpc URL] status | set-params [flags] | claim-fees")
	os.Exit(2)
}

func main() {
	programIDStr := flag.String("program", os.Getenv("PROGRAM_ID"), "program id")
	keypair := flag.String("keypair", "../.keys/deployer.json", "admin keypair")
	rpcURL := flag.String("rpc", envOr("RPC_URL", rpc.DevNet_RPC), "RPC URL")
	flag.Parse()
	if flag.NArg() < 1 {
		usage()
	}
	die := func(err error, what string) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
			os.Exit(1)
		}
	}
	programID, err := solana.PublicKeyFromBase58(*programIDStr)
	die(err, "program id")
	signer, err := solana.PrivateKeyFromSolanaKeygenFile(*keypair)
	die(err, "keypair")
	addr, err := program.Derive(programID)
	die(err, "derive")
	k := &keeper.Keeper{RPC: rpc.New(*rpcURL), Addr: addr, Signer: signer, Log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cfg, err := k.Config(ctx)
	die(err, "read config")

	switch flag.Arg(0) {
	case "status":
		fmt.Printf("admin            %s\noracle           %s\nfee              %.1f%% (tiers to %.1f%%)\ndaily vol        %.2f%%\nmax utilisation  %.0f%%\nprice            $%.4f (updated %ds ago)\nlocked           $%.2f\nplatform fees    $%.2f\ncovers sold      %d\n",
			cfg.Admin, cfg.OracleAuthority, float64(cfg.FeeBps)/100, float64(cfg.FeeBps)/200,
			float64(cfg.SigmaBps)/100, float64(cfg.MaxUtilBps)/100,
			float64(cfg.Price)/1e6, time.Now().Unix()-cfg.PriceUpdatedAt,
			float64(cfg.TotalLocked)/1e6, float64(cfg.PlatformFees)/1e6, cfg.CoverCount)
	case "set-params":
		fs := flag.NewFlagSet("set-params", flag.ExitOnError)
		fee := fs.Uint("fee-bps", uint(cfg.FeeBps), "max platform fee in bps")
		sigma := fs.Uint("sigma-bps", uint(cfg.SigmaBps), "daily volatility in bps")
		util := fs.Uint("max-util-bps", uint(cfg.MaxUtilBps), "max share of NAV locked, in bps")
		oracle := fs.String("oracle", cfg.OracleAuthority.String(), "oracle authority pubkey")
		_ = fs.Parse(flag.Args()[1:])
		o, err := solana.PublicKeyFromBase58(*oracle)
		die(err, "oracle")
		die(k.Send(ctx, program.SetParams(addr, signer.PublicKey(), o, uint16(*fee), uint16(*sigma), uint16(*util))), "set_params")
		fmt.Println("params updated")
	case "claim-fees":
		if cfg.PlatformFees == 0 {
			fmt.Println("no fees to claim")
			return
		}
		ix, err := program.ClaimFees(addr, signer.PublicKey())
		die(err, "claim_fees ix")
		die(k.Send(ctx, ix), "claim_fees")
		fmt.Printf("claimed $%.2f\n", float64(cfg.PlatformFees)/1e6)
	default:
		usage()
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
