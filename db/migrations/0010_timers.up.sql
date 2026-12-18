BEGIN;

CREATE TABLE timers (
    id UUID PRIMARY KEY,
    platform TEXT NOT NULL,
    account_id TEXT NOT NULL,
    slot INTEGER NOT NULL CHECK (slot BETWEEN 1 AND 3),
    UNIQUE (platform, account_id, slot),
    thread_id UUID NOT NULL REFERENCES chatgpt_threads(id),
    reply_to TEXT NOT NULL,
    destination JSONB NOT NULL,
    reminder TEXT NOT NULL,
    due_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_timers_due ON timers(platform, due_at);

COMMIT;
