BEGIN;

ALTER TABLE deployments
ADD COLUMN paid_until TIMESTAMPTZ;

CREATE INDEX idx_deployments_billing
ON deployments(paid_until)
WHERE status = 'running';

COMMIT;
