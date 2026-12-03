# Collective Shift Signals

iOS app for Collective Shift members: buy/sell signals from influencer sentiment on X, weighted by each influencer's track record, with trades executed on the member's own Swyftx account.

Mockups: [design canvas](https://claude.ai/artifact/LKHQvuH79q7nwZSbCWym61) (source in `design/mockups/`).

## Architecture

```
iOS (SwiftUI) ──► Go API ──┬──► Collective Shift OAuth  (membership check, every 24h)
      ▲                    ├──► Swyftx API              (balances, quotes, orders)
      │                    └──► Postgres ◄──┐
      │                                     │
   APNs push ◄── notify (#19) ◄── Go worker ┴──► X API (recent search), CoinGecko (AUD prices)
```

The app calls only the Go API. Swyftx API keys are stored server-side with AES-256-GCM, bound to the user ID.

### Signal pipeline (worker, every 15 min)

1. **Ingest:** recent posts from the curated influencer list (`from:a OR from:b …`), capped per run because X bills per read.
2. **Sentiment:** a crypto-tuned lexicon scorer (negation, intensifiers, emoji, cashtags and coin names) gives a score from -1 to 1 per asset mentioned. It sits behind `sentiment.Scorer`, so a transformer model can replace it later.
3. **Influencer weights:** each matured call is compared with the asset's 24h forward return. The weight is `(2p-1)·n/(n+k)`, where `p` is the Beta-smoothed hit rate. New accounts start near 0. Reliably wrong accounts go negative and count as contrarian.
4. **Signal:** a weighted mean over a 6h window and a z-score against the previous 28 windows. BUY or SELL needs at least 3 influencers, `|score| ≥ 0.15` and `|z| ≥ 1`.
5. **Model:** once 200 or more matured samples exist, a logistic regression on (score, z, volume, breadth) predicts P(up 24h). It can veto a sentiment call it disagrees with.

### Trading safeguards

- Swyftx **demo** environment by default (`SWYFTX_BASE_URL`).
- Per-order and per-day AUD caps, a 5s cooldown, and a passkey step-up: every order needs a fresh Face ID assertion, verified server-side against a 60s single-use challenge bound to the exact order details.
- An idempotency key on every order: a retried request returns the original trade and is never resubmitted.
- The Swyftx key is checked against Swyftx before it's saved. Users should create it with trading scope only, and no withdrawals.

## API

| Method | Path | |
|---|---|---|
| GET | `/v1/auth/config` | OAuth client config for the app |
| POST | `/v1/auth/exchange` | `{code, codeVerifier}` → session token (members only) |
| POST | `/v1/passkeys/login/begin` · `/finish` | passkey sign-in → session token |
| POST | `/v1/passkeys/register/begin` · `/finish` | add a passkey (signed in) |
| GET/DELETE | `/v1/passkeys` · `/v1/passkeys/{id}` | list or revoke passkeys |
| GET | `/.well-known/apple-app-site-association` | `webcredentials` for the iOS app |
| GET | `/v1/me` | |
| GET | `/v1/signals` · `/v1/signals/{asset}` | latest and history |
| GET | `/v1/influencers` | weights and track records |
| GET/PUT/DELETE | `/v1/swyftx/status` · `/v1/swyftx/key` | connect or disconnect Swyftx |
| GET | `/v1/swyftx/balances` | |
| GET | `/v1/swyftx/portfolio` | balances valued in AUD (portfolio view) |
| POST | `/v1/swyftx/quote` | |
| POST | `/v1/trades/challenge` | passkey challenge over the exact order |
| POST/GET | `/v1/trades` | place (with the assertion) or list trades |

## Run

```sh
cp .env.example .env   # fill in secrets
docker compose up --build
```

Local without Postgres: `cd backend && DATABASE_URL=memory SESSION_SECRET=… ENCRYPTION_KEY=… go run -tags nopg ./cmd/api`
Tests: `cd backend && go test -tags nopg ./...`

## Repo layout

| Path | |
|---|---|
| [`backend/`](backend/README.md) | Go API and worker |
| [`ios/`](ios/README.md) | SwiftUI app |
| [`design/`](design/README.md) | Mockup source |

## Roadmap (v1.0)

Work goes one feature per PR, each closing its issue. All issues are under the [v1.0 milestone](https://github.com/bitcoinbrisbane/CollectiveShift/milestone/1).

| Order | Issue | Feature |
|---|---|---|
| 1 | #2 | CI, Postgres build, `go.sum` |
| 2 | #3 | Verify the Swyftx API on demo |
| 3 | #4 | Passkey registration and sign-in |
| 4 | #5 | Passkey step-up for trades |
| 5 | #7 | iOS scaffold, theme, API client |
| 6 | #8 | iOS sign-in |
| 7 | #9 | iOS signals feed and detail |
| 8 | #10 | iOS trade sheet |
| 9 | #12 | iOS account and Swyftx key |
| 10 | #11 | iOS trades history |
| 11 | #19 | Push notifications (signals, trades, account) |
| 12 | #13, #14 | Influencer list, X budget |
| 13 | #15 | Backtest before enabling the model veto |
| 14 | #17 | Deploy |
| Later | #16 | Transformer sentiment |
| External | #6 | Collective Shift OAuth client (blocked on CS) |
