BEGIN;

-- One row per verified Sumopod webhook delivery (svix-id).
-- Inserted in the same transaction as the wallet credit, so a rolled-back
-- attempt leaves no row and Sumopod's retry can still be processed.
CREATE TABLE payment_webhook_events (
    svix_id     VARCHAR(100) PRIMARY KEY,
    event_type  VARCHAR(50)  NOT NULL,
    order_id    VARCHAR(100),
    received_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_payment_webhook_events_order
    ON payment_webhook_events(order_id);

COMMIT;
