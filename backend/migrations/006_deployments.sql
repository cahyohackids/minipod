BEGIN;

CREATE TABLE deployments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id),

    name VARCHAR(100) NOT NULL,
    template_id VARCHAR(50) NOT NULL,
    image TEXT NOT NULL,

    container_id VARCHAR(64) UNIQUE,

    status VARCHAR(20) NOT NULL DEFAULT 'creating'
        CHECK (status IN (
            'creating',
            'running',
            'stopped',
            'failed',
            'deleting',
            'deleted'
        )),

    cpu_millicores INTEGER NOT NULL DEFAULT 250
        CHECK (cpu_millicores > 0),

    memory_mb INTEGER NOT NULL DEFAULT 128
        CHECK (memory_mb > 0),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    stopped_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ
);

CREATE INDEX idx_deployments_user
ON deployments(user_id, created_at DESC);

CREATE INDEX idx_deployments_status
ON deployments(status);

COMMIT;
