package program

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/gagliardetto/solana-go"
)

// The hand-written instruction builders must match the IDL Anchor generates:
// same discriminator, same number and order of accounts, same writable and
// signer flags.
func TestBuildersMatchIDL(t *testing.T) {
	raw, err := os.ReadFile("../../../target/idl/parachute.json")
	if err != nil {
		t.Skip("IDL not built; run anchor build")
	}
	var idl struct {
		Instructions []struct {
			Name          string `json:"name"`
			Discriminator []byte `json:"discriminator"`
			Accounts      []struct {
				Name     string `json:"name"`
				Writable bool   `json:"writable"`
				Signer   bool   `json:"signer"`
			} `json:"accounts"`
		} `json:"instructions"`
	}
	if err := json.Unmarshal(raw, &idl); err != nil {
		t.Fatal(err)
	}
	a, _ := Derive(solana.MustPublicKeyFromBase58("8VKFRRQCt5G4fUnEnnuAbzFdyRUehJjokFfQnujbWvoq"))
	me := solana.NewWallet().PublicKey()
	cover := Cover{Address: solana.NewWallet().PublicKey(), Owner: me}

	settle, _ := SettleCover(a, me, cover)
	settlePyth, _ := SettleCoverPyth(a, me, cover, solana.NewWallet().PublicKey())
	faucet, _ := Faucet(a, me, 1)
	deposit, _ := Deposit(a, me, 1)
	claim, _ := ClaimFees(a, me)
	built := map[string]solana.Instruction{
		"initialize":        Initialize(a, me, me, 1000, 450, 3000),
		"set_params":        SetParams(a, me, me, 1000, 450, 3000),
		"update_price":      UpdatePrice(a, me, 1),
		"faucet":            faucet,
		"deposit":           deposit,
		"settle_cover":      settle,
		"settle_cover_pyth": settlePyth,
		"expire_cover":      ExpireCover(a, me, cover),
		"claim_fees":        claim,
	}
	for _, ix := range idl.Instructions {
		b, ok := built[ix.Name]
		if !ok {
			continue // built by the web app, not the backend
		}
		data, _ := b.Data()
		if string(data[:8]) != string(ix.Discriminator) {
			t.Errorf("%s: discriminator mismatch", ix.Name)
		}
		metas := b.Accounts()
		if len(metas) != len(ix.Accounts) {
			t.Errorf("%s: %d accounts, IDL has %d", ix.Name, len(metas), len(ix.Accounts))
			continue
		}
		for i, want := range ix.Accounts {
			if metas[i].IsWritable != want.Writable || metas[i].IsSigner != want.Signer {
				t.Errorf("%s: account %d (%s) writable=%v signer=%v, IDL says %v/%v",
					ix.Name, i, want.Name, metas[i].IsWritable, metas[i].IsSigner, want.Writable, want.Signer)
			}
		}
		delete(built, ix.Name)
	}
	for name := range built {
		t.Errorf("%s: not in IDL", name)
	}
}
