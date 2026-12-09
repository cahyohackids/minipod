BEGIN;

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email VARCHAR(255) NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CHECK (email = LOWER(TRIM(email)))
);

CREATE TABLE wallets (
    user_id UUID PRIMARY KEY REFERENCES users(id),
    balance BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CHECK (balance >= 0)
);

CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES wallets(user_id),
    amount BIGINT NOT NULL,
    type VARCHAR(30) NOT NULL,
    reference TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (user_id, reference),

    CHECK (
        (type = 'topup' AND amount > 0)
        OR
        (type IN ('ai_usage', 'container_usage')
         AND amount < 0)
    )
);

CREATE INDEX idx_transactions_user_created
    ON transactions(user_id, created_at DESC);

COMMIT;
