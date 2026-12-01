-- Passkey step-up for trades (#5): challenges carry a hash binding them to the
-- exact order details being authorised.
ALTER TABLE webauthn_challenges ADD COLUMN binding BYTEA;
ALTER TABLE webauthn_challenges DROP CONSTRAINT webauthn_challenges_kind_check;
ALTER TABLE webauthn_challenges ADD CONSTRAINT webauthn_challenges_kind_check
    CHECK (kind IN ('register', 'login', 'trade'));
