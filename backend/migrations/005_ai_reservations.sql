BEGIN;

CREATE TABLE ai_reservations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES wallets(user_id),

    reserved_amount BIGINT NOT NULL CHECK (reserved_amount > 0),
    actual_amount BIGINT,

    status VARCHAR(20) NOT NULL DEFAULT 'pending',

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finalized_at TIMESTAMPTZ,

    CHECK (
        status IN ('pending', 'settled', 'released')
    ),

    CHECK (
        actual_amount IS NULL OR
        actual_amount BETWEEN 0 AND reserved_amount
    ),

    CHECK (
        (status = 'pending' AND actual_amount IS NULL
            AND finalized_at IS NULL)
        OR
        (status = 'settled' AND actual_amount IS NOT NULL
            AND finalized_at IS NOT NULL)
        OR
        (status = 'released' AND actual_amount = 0
            AND finalized_at IS NOT NULL)
    )
);

CREATE INDEX idx_ai_reservations_user
ON ai_reservations(user_id, created_at DESC);

CREATE INDEX idx_ai_reservations_pending
ON ai_reservations(created_at)
WHERE status = 'pending';

COMMIT;
