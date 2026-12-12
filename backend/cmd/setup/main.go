// Command setup initialises a freshly deployed Parachute program on devnet:
// it creates the config, test USDC mint and vault, pushes a first price and
// seeds the vault with test USDC from the deployer so traders can buy cover.
//
// It is safe to re-run: initialisation is skipped when the config exists.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"

	"parachute/backend/internal/keeper"
	"parachute/backend/internal/program"
	"parachute/backend/internal/pyth"
)

func main() {
	programIDStr := flag.String("program", os.Getenv("PROGRAM_ID"), "program id")
	keypair := flag.String("keypair", "../.keys/deployer.json", "admin/oracle keypair")
	rpcURL := flag.String("rpc", rpc.DevNet_RPC, "RPC URL")
	pythRPC := flag.String("pyth-rpc", rpc.DevNet_RPC, "RPC to read the Pyth SOL/USD account from")
	seed := flag.Uint64("seed", 50_000, "test USDC to deposit into the vault")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	must := func(err error, what string) {
		if err != nil {
			log.Error(what, "err", err)
			os.Exit(1)
		}
	}
	programID, err := solana.PublicKeyFromBase58(*programIDStr)
	must(err, "program id")
	signer, err := solana.PrivateKeyFromSolanaKeygenFile(*keypair)
	must(err, "keypair")
	addr, err := program.Derive(programID)
	must(err, "derive")

	k := &keeper.Keeper{RPC: rpc.New(*rpcURL), Pyth: pyth.New(*pythRPC), Addr: addr, Signer: signer, Log: log}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if _, err := k.Config(ctx); err != nil {
		log.Info("initialising config", "admin", signer.PublicKey())
		must(k.Send(ctx, program.Initialize(addr, signer.PublicKey(), signer.PublicKey(), 1_000, 450, 3_000)), "initialize")
	} else {
		log.Info("config already exists, skipping initialize")
	}

	price, err := k.PushPrice(ctx)
	must(err, "push price")
	log.Info("pushed price", "price", float64(price)/1e6)

	balance := func(acct solana.PublicKey) uint64 {
		b, err := k.RPC.GetTokenAccountBalance(ctx, acct, rpc.CommitmentConfirmed)
		if err != nil {
			return 0
		}
		v, _ := strconv.ParseUint(b.Value.Amount, 10, 64)
		return v
	}
	amount := *seed * 1_000_000
	if amount > 0 && balance(addr.Vault) >= amount {
		log.Info("vault already seeded, skipping deposit", "vault_usdc", balance(addr.Vault)/1_000_000)
	} else if amount > 0 {
		myUsdc, _, err := solana.FindAssociatedTokenAddress(signer.PublicKey(), addr.UsdcMint)
		must(err, "ata")
		have := balance(myUsdc)
		for left := amount - min(have, amount); left > 0; {
			chunk := min(left, 10_000*1_000_000)
			ix, err := program.Faucet(addr, signer.PublicKey(), chunk)
			must(err, "faucet ix")
			must(k.Send(ctx, ix), "faucet")
			left -= chunk
		}
		ix, err := program.Deposit(addr, signer.PublicKey(), amount)
		must(err, "deposit ix")
		must(k.Send(ctx, ix), "deposit")
		log.Info("seeded vault", "usdc", *seed)
	}

	cfg, err := k.Config(ctx)
	must(err, "read config")
	fmt.Printf("\nconfig:     %s\nusdc mint:  %s\nvault:      %s\nprice:      $%.2f\nlocked:     %d\n",
		addr.Config, addr.UsdcMint, addr.Vault, float64(cfg.Price)/1e6, cfg.TotalLocked)
}
