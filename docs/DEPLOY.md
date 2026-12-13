# Deploy

No hosting credential was available in the build environment, so nothing is hosted yet: these are the exact commands. Everything below is devnet only.

## 0. Tools

```bash
export PATH="$HOME/.cargo/bin:$HOME/.local/share/solana/install/active_release/bin:$PATH"
solana --version            # Agave 4.x
anchor --version            # 1.2.2
```

Keys (gitignored, in `.keys/`): `deployer.json` (admin, upgrade authority), `oracle.json`, `quoter.json`, `bot.json`. The program keypair is `target/deploy/safliq-keypair.json` (backup in `.keys/`).

## 1. Fund the deployer on devnet

The RPC faucet is closed ("The RPC faucet is closed on this cluster"). Get about 8 SOL from https://faucet.solana.com for:

```
HbPyAfnN3WzFLMHa4hVqspFa2U4UyR4bCHZJEtpfFtEE
```

(The program is about 500 KB: about 3.6 SOL of rent plus fees; staging creates 5 pools, positions, bin arrays and the lookup table.)

## 2. Build, test, deploy the program

```bash
cargo build-sbf --manifest-path programs/safliq/Cargo.toml
cargo test -p safliq                                   # must pass before any deploy
solana program deploy target/deploy/safliq.so \
  --program-id target/deploy/safliq-keypair.json \
  --keypair .keys/deployer.json --url devnet
```

## 3. Stage devnet (SPEC 11)

```bash
cd scripts && npm install
RPC_URL=https://api.devnet.solana.com CLUSTER=devnet npx tsx stage.ts
```

The script is idempotent: rerun it after any failure. It writes `deployments/devnet.json`: vault, tUSDC, markets, pools, lookup table, BOT funding.

## 4. Backend (API + keeper)

Locally:

```bash
cd backend && cp .env.example .env   # COINGECKO_API_KEY, keypair paths, DEVNET_RPC_URL
set -a && . ./.env && set +a && go run ./cmd/api
```

On a server (Docker; any host with a volume, e.g. Fly.io, Railway, a VM):

```bash
docker build -f backend/Dockerfile -t safliq-api .
docker run -d --name safliq-api -p 8080:8080 \
  -e COINGECKO_API_KEY=... -e DEVNET_RPC_URL=https://api.devnet.solana.com \
  -e ORACLE_KEYPAIR=/keys/oracle.json -e QUOTER_KEYPAIR=/keys/quoter.json -e BOT_KEYPAIR=/keys/bot.json \
  -e DEMO_MODE=false \
  -v $PWD/.keys:/keys:ro -v safliq-data:/app/backend/data \
  safliq-api
```

Fly.io, once logged in (`fly auth login`):

```bash
fly launch --no-deploy --name safliq-api --dockerfile backend/Dockerfile
fly volumes create safliq_data --size 3
fly secrets set COINGECKO_API_KEY=... ORACLE_KEY_JSON="$(cat .keys/oracle.json)" ...
fly deploy
```

(With secrets passed as JSON, write them to files at start, or mount a volume holding the key files. Never bake keys into the image.)

The first scan on an empty cache costs about 1,000 CoinGecko calls (measured: 994 calls, 2 min 53 s). After that, about 66 calls per 5-minute refresh.

## 5. Web (Vercel or any Node host)

```bash
cd web
npm install && npm run build
# Vercel: vercel --prod, with env
#   NEXT_PUBLIC_API_URL=https://<api host>
#   NEXT_PUBLIC_RPC_URL=https://api.devnet.solana.com
```

`NEXT_PUBLIC_*` values ship to the browser: never put a key there.

## 6. Demo recording

```bash
DEMO_MODE=true go run ./cmd/api
curl -XPOST http://127.0.0.1:8080/api/demo/replay   # starts the replay at 23:19 of the recorded window
```

Buy the replay cover within the first 3 minutes (from 23:23 replayed time the real drop triggers Cover paused). It settles about 11.5 minutes later.

## Before making the repository public

`web/public/fonts/` holds Satoshi (Fontshare FFL license, kept in the private repository). Remove it or check the license before publishing; the CSS falls back to `system-ui`.
