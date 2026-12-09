BEGIN;

ALTER TABLE wallets
ADD COLUMN reserved_balance BIGINT NOT NULL DEFAULT 0;

ALTER TABLE wallets
ADD CONSTRAINT wallets_reserved_balance_check
CHECK (
    reserved_balance >= 0
    AND reserved_balance <= balance
);

COMMIT;
