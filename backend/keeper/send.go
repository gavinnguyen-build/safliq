package keeper

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
)

var computeBudgetProgram = solana.MustPublicKeyFromBase58("ComputeBudget111111111111111111111111111111")

// priorityFee asks for a small priority fee so devnet does not drop the tx.
func priorityFee(microLamports uint64) solana.Instruction {
	data := make([]byte, 9)
	data[0] = 3 // SetComputeUnitPrice
	binary.LittleEndian.PutUint64(data[1:], microLamports)
	return solana.NewInstruction(computeBudgetProgram, solana.AccountMetaSlice{}, data)
}

// Send signs with payer (and extra signers), sends with preflight so program
// errors surface, then re-sends the same signed transaction every 2 s until
// it is confirmed or 60 s pass. Reused from the Parachute keeper.
func Send(ctx context.Context, c *rpc.Client, payer solana.PrivateKey, ixs []solana.Instruction, extra []solana.PrivateKey) error {
	bh, err := c.GetLatestBlockhash(ctx, rpc.CommitmentConfirmed)
	if err != nil {
		return err
	}
	tx, err := solana.NewTransaction(append([]solana.Instruction{priorityFee(20_000)}, ixs...), bh.Value.Blockhash, solana.TransactionPayer(payer.PublicKey()))
	if err != nil {
		return err
	}
	keys := append([]solana.PrivateKey{payer}, extra...)
	if _, err := tx.Sign(func(k solana.PublicKey) *solana.PrivateKey {
		for i := range keys {
			if keys[i].PublicKey().Equals(k) {
				return &keys[i]
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return SendSigned(ctx, c, tx)
}

// SendSigned sends a fully signed transaction and waits for confirmation.
func SendSigned(ctx context.Context, c *rpc.Client, tx *solana.Transaction) error {
	sig, err := c.SendTransactionWithOpts(ctx, tx, rpc.TransactionOpts{PreflightCommitment: rpc.CommitmentConfirmed})
	if err != nil {
		return err
	}
	deadline := time.Now().Add(60 * time.Second)
	lastSend := time.Now()
	zero := uint(0)
	for time.Now().Before(deadline) {
		st, err := c.GetSignatureStatuses(ctx, true, sig)
		if err == nil && len(st.Value) == 1 && st.Value[0] != nil {
			s := st.Value[0]
			if s.Err != nil {
				return fmt.Errorf("tx %s failed: %v", sig, s.Err)
			}
			if s.ConfirmationStatus == rpc.ConfirmationStatusConfirmed || s.ConfirmationStatus == rpc.ConfirmationStatusFinalized {
				return nil
			}
		}
		if time.Since(lastSend) > 2*time.Second {
			_, _ = c.SendTransactionWithOpts(ctx, tx, rpc.TransactionOpts{SkipPreflight: true, MaxRetries: &zero})
			lastSend = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
	return fmt.Errorf("tx %s not confirmed in 60s", sig)
}
