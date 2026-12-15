# Deploy: web on Vercel (https://safliq.vercel.app), API on a VPS

One Ubuntu VPS, shared with other stacks. Safliq runs as its own compose project in `/opt/safliq`
and joins the existing Caddy network (`teaschool_default`) so Caddy can proxy the domain.

Layout on the server (mirrors the repo, so relative paths work):

```
/opt/safliq/backend/api            Go API + keeper (CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/api)
/opt/safliq/backend/.env           COINGECKO_API_KEY (never committed)
/opt/safliq/backend/data/          coingecko.db cache + keeper state + calibration_v3.json, sample_v3.json
/opt/safliq/.keys/                 bot, deployer, oracle, quoter keypairs (chmod 600, never committed)
/opt/safliq/deployments/           devnet.json, replay.json
/opt/safliq/scripts/               stage.ts + idl + markets*.json (npm ci in a node:22 container)
/opt/safliq/web/                   next build output: .next/standalone + .next/static + public
```

Web build (public, no demo wallet; an empty API URL means same origin):

```bash
cd web && NEXT_PUBLIC_DEMO_WALLET= NEXT_PUBLIC_API_URL= \
  NEXT_PUBLIC_RPC_URL=https://api.devnet.sonic.game,https://api.devnet.solana.com npx next build
```

Caddy block (in the shared Caddyfile):

```
safliq.vatanta.xyz {
    handle /api/* {
        reverse_proxy safliq-api:8080
    }
    handle {
        reverse_proxy safliq-web:3000
    }
}
```

Only one keeper may run at a time: stop any local API before `docker compose up -d` on the server.

## Live setup (2026-12-15)

- Web: Vercel project `safliq` (`web/`, framework nextjs via `web/vercel.json`). Vercel proxies
  `/api/*` to the API through a rewrite in `next.config.ts`; the API origin is the build env
  `API_ORIGIN` (server-side only, so the VPS address is not in the browser bundle or the repo).
- API: `safliq-api` container on the VPS, published on port 18080 for the Vercel proxy.
  The `safliq-web` container and the Caddy block above are not used while the domain is unavailable.

```bash
cd web && npx vercel deploy --prod --yes -b API_ORIGIN=http://<vps>:18080 -b NEXT_PUBLIC_API_URL= \
  -b NEXT_PUBLIC_DEMO_WALLET= -b NEXT_PUBLIC_RPC_URL=https://api.devnet.sonic.game,https://api.devnet.solana.com \
  -b NEXT_PUBLIC_PROGRAM_ID=a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs
```

`web/.vercelignore` keeps `.env*` (the local demo wallet) out of the upload.
