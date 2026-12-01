# Backend

Go 1.24, two binaries from one module, Postgres 17.

| Binary | What it does |
|---|---|
| `cmd/api` | HTTP API for the iOS app. Proxies Collective Shift, Swyftx and X; the app calls nothing else. |
| `cmd/worker` | Every `WORKER_INTERVAL`: price snapshot → X ingest → signals. Every 6h: retrain influencer weights and the model. |

## Packages

| Package | |
|---|---|
| `internal/config` | Env config (see `../.env.example`) |
| `internal/auth` | Collective Shift OAuth membership check (`collectiveshift.go`), HS256 session tokens (`session.go`) |
| `internal/secrets` | AES-256-GCM sealing of Swyftx keys and CS refresh tokens; user ID bound as AAD |
| `internal/swyftx` | Swyftx REST client: token refresh, balances, rate, orders. Contract notes at the top of `client.go`; demo check: `SWYFTX_DEMO_KEY=… go test ./internal/swyftx -run Demo -v` |
| `internal/xapi` | X v2 recent search; builds `from:` queries within 512 chars |
| `internal/sentiment` | `Scorer` interface + crypto lexicon; asset extraction (cashtags, names) |
| `internal/influence` | Track-record weights `(2p-1)·n/(n+k)`, negative = contrarian |
| `internal/signals` | Window aggregation, z-score baseline, BUY/SELL/HOLD decision, training set |
| `internal/ml` | Logistic regression (standardised, L2) |
| `internal/prices` | CoinGecko AUD snapshots for outcome labels |
| `internal/ingest` | X posts → posts + mentions |
| `internal/webauthn` | Passkey verification (ES256, UV required, no attestation), minimal CBOR; `webauthntest` is a software authenticator for tests |
| `internal/httpapi` | Routes, auth middleware, handlers, trade safeguards and the passkey step-up for orders |
| `internal/store` | `Store` interface + `memory` (tests) and `postgres` (pgx, embedded migrations) |
| `internal/notify` | *Planned (#19):* APNs push, device tokens, preferences, outbox dispatcher with dedupe and rate limits |
| `internal/storeopen` | Picks the store; `-tags nopg` builds without the Postgres driver |

## Develop

```sh
# tests (no database needed)
go test -tags nopg ./...

# API against the in-memory store
export SESSION_SECRET=$(openssl rand -base64 32) ENCRYPTION_KEY=$(openssl rand -base64 32)
DATABASE_URL=memory go run -tags nopg ./cmd/api

# full stack
cd .. && cp .env.example .env && docker compose up --build
```

Migrations live in `internal/store/postgres/migrations/`. Each runs once at startup (tracked in `schema_migrations`, under an advisory lock). Add a new numbered file for each change; never edit an applied one.

## Conventions

- Every upstream call carries the request's context and a timeout.
- Money crosses the Swyftx boundary as strings with 2 dp; AUD caps are enforced server-side.
- Errors returned to the app are short and user-facing; details go to the JSON logs.
- Anything that places or changes an order needs a test in `httpapi/server_test.go`.
