-- cs-signals schema v1
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS users (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    external_id  TEXT NOT NULL UNIQUE,          -- Collective Shift user id
    email        TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL DEFAULT '',
    tier         TEXT NOT NULL DEFAULT '',
    cs_refresh   BYTEA,                         -- AES-GCM sealed Collective Shift refresh token
    verified_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled     BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS swyftx_keys (
    user_id     UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    sealed_key  BYTEA NOT NULL,                 -- AES-GCM sealed, user id bound as AAD
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS influencers (
    id          TEXT PRIMARY KEY,               -- lower-cased X handle
    handle      TEXT NOT NULL,
    followers   INTEGER NOT NULL DEFAULT 0,
    weight      DOUBLE PRECISION NOT NULL DEFAULT 0.1,
    hits        INTEGER NOT NULL DEFAULT 0,
    misses      INTEGER NOT NULL DEFAULT 0,
    active      BOOLEAN NOT NULL DEFAULT true,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS posts (
    id          TEXT PRIMARY KEY,               -- X post id
    author_id   TEXT NOT NULL,
    text        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    likes       INTEGER NOT NULL DEFAULT 0,
    reposts     INTEGER NOT NULL DEFAULT 0,
    replies     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS mentions (
    post_id     TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    asset       TEXT NOT NULL,
    author_id   TEXT NOT NULL,
    score       DOUBLE PRECISION NOT NULL,
    engagement  INTEGER NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (post_id, asset)
);
CREATE INDEX IF NOT EXISTS mentions_created_idx ON mentions (created_at);

CREATE TABLE IF NOT EXISTS prices (
    asset      TEXT NOT NULL,
    at         TIMESTAMPTZ NOT NULL,
    price_aud  DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (asset, at)
);

CREATE TABLE IF NOT EXISTS signals (
    id            BIGSERIAL PRIMARY KEY,
    asset         TEXT NOT NULL,
    action        TEXT NOT NULL CHECK (action IN ('BUY','SELL','HOLD')),
    score         DOUBLE PRECISION NOT NULL,
    z_score       DOUBLE PRECISION NOT NULL,
    confidence    DOUBLE PRECISION NOT NULL,
    model_prob_up DOUBLE PRECISION,
    mentions      INTEGER NOT NULL,
    authors       INTEGER NOT NULL,
    price_aud     DOUBLE PRECISION NOT NULL DEFAULT 0,
    contributors  JSONB NOT NULL DEFAULT '[]',
    window_start  TIMESTAMPTZ NOT NULL,
    window_end    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS signals_asset_created_idx ON signals (asset, created_at DESC);

CREATE TABLE IF NOT EXISTS cursors (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS models (
    name       TEXT PRIMARY KEY,
    blob       BYTEA NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS trades (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id),
    signal_id        BIGINT REFERENCES signals(id),
    asset            TEXT NOT NULL,
    side             TEXT NOT NULL CHECK (side IN ('BUY','SELL')),
    amount_aud       NUMERIC(14,2) NOT NULL,
    order_type       INTEGER NOT NULL,
    limit_price      TEXT NOT NULL DEFAULT '',
    idempotency_key  TEXT NOT NULL,
    status           TEXT NOT NULL,
    exchange_ref     TEXT NOT NULL DEFAULT '',
    error            TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS trades_user_created_idx ON trades (user_id, created_at DESC);
