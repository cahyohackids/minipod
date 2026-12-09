BEGIN;

CREATE TABLE payment_orders (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    user_id UUID NOT NULL REFERENCES wallets(user_id),

    order_id VARCHAR(100) NOT NULL UNIQUE,
    payment_id UUID UNIQUE,

    amount_idr BIGINT NOT NULL,
    credit_amount BIGINT NOT NULL,

    fee_idr BIGINT,
    net_amount_idr BIGINT,

    currency VARCHAR(3) NOT NULL DEFAULT 'IDR',
    payment_method VARCHAR(30) NOT NULL DEFAULT 'QRIS',

    payment_link_url TEXT,

    status VARCHAR(30) NOT NULL DEFAULT 'creating',

    expires_at TIMESTAMPTZ,
    paid_at TIMESTAMPTZ,
    settled_at TIMESTAMPTZ,
    credited_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CHECK (amount_idr BETWEEN 1000 AND 1000000),
    CHECK (credit_amount = amount_idr * 1000000),
    CHECK (currency = 'IDR'),
    CHECK (fee_idr >= 0),
    CHECK (net_amount_idr >= 0),

    CHECK (
        status IN (
            'creating',
            'pending',
            'completed',
            'failed',
            'expired'
        )
    )
);

CREATE INDEX idx_payment_orders_user_created
    ON payment_orders(user_id, created_at DESC);

CREATE INDEX idx_payment_orders_status
    ON payment_orders(status);

COMMIT;

