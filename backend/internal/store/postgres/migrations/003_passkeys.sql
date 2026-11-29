-- Passkeys (#4)
CREATE TABLE passkeys (
    id            TEXT PRIMARY KEY,               -- base64url credential id
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    public_key    BYTEA NOT NULL,                 -- COSE key
    sign_count    BIGINT NOT NULL DEFAULT 0,
    aaguid        BYTEA,
    name          TEXT NOT NULL DEFAULT '',
    backed_up     BOOLEAN NOT NULL DEFAULT false,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ
);
CREATE INDEX passkeys_user_idx ON passkeys (user_id);

CREATE TABLE webauthn_challenges (
    id          TEXT PRIMARY KEY,
    user_id     UUID REFERENCES users(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('register','login')),
    value       BYTEA NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX webauthn_challenges_expires_idx ON webauthn_challenges (expires_at);
