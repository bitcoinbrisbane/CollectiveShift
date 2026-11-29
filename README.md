# Collective Shift Signals

iOS app for Collective Shift members: buy/sell signals from influencer sentiment on X, weighted by each influencer's track record, with trades executed on the member's own Swyftx account.

Mockups: [design canvas](https://claude.ai/artifact/LKHQvuH79q7nwZSbCWym61) (source in `design/mockups/`).

## Architecture

```
iOS (SwiftUI) ──► Go API ──► Collective Shift OAuth   (membership check, every 24h)
                     │  ├──► Swyftx API               (balances, quotes, orders)
                     │  └──► Postgres
Go worker ───────────┴──► X API (recent search), CoinGecko (AUD prices)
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
- Per-order and per-day AUD caps, a 5s cooldown, and explicit `confirmed: true` from the app (shown to the user as a Face ID prompt).
- An idempotency key on every order: a retried request returns the original trade and is never resubmitted.
- The Swyftx key is checked against Swyftx before it's saved. Users should create it with trading scope only, and no withdrawals.

## API

| Method | Path | |
|---|---|---|
| GET | `/v1/auth/config` | OAuth client config for the app |
| POST | `/v1/auth/exchange` | `{code, codeVerifier}` → session token (members only) |
| GET | `/v1/me` | |
| GET | `/v1/signals` · `/v1/signals/{asset}` | latest and history |
| GET | `/v1/influencers` | weights and track records |
| GET/PUT/DELETE | `/v1/swyftx/status` · `/v1/swyftx/key` | connect or disconnect Swyftx |
| GET | `/v1/swyftx/balances` | |
| POST | `/v1/swyftx/quote` | |
| POST/GET | `/v1/trades` | place or list trades |

## Run

```sh
cp .env.example .env   # fill in secrets
docker compose up --build
```

Local without Postgres: `cd backend && DATABASE_URL=memory SESSION_SECRET=… ENCRYPTION_KEY=… go run -tags nopg ./cmd/api`
Tests: `cd backend && go test -tags nopg ./...`

## To do

- [ ] **Passkeys (WebAuthn):** register after the first Collective Shift sign-in, then use for sign-in and step-up on trades. The server side should use `go-webauthn/webauthn`; iOS uses `ASAuthorizationPlatformPublicKeyCredentialProvider` with an associated domain.
- [ ] **Collective Shift OAuth:** they need to enable an OAuth/OIDC server on their WordPress site and issue a client ID and secret. Confirm the userinfo field that holds the membership tier.
- [ ] Check Swyftx `orderType` codes and order fields against docs.swyftx.com.au. The current ones come from the PySwyft wrapper.
- [ ] Commit `go.sum` after the first build (`go mod tidy`).
- [ ] SwiftUI app.
- [ ] Curated influencer list.
