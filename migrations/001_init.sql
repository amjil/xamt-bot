CREATE TABLE IF NOT EXISTS bot_instances (
    id UUID PRIMARY KEY,
    external_bot_id UUID NOT NULL,
    name VARCHAR(255) NOT NULL,
    handler_key VARCHAR(255) NOT NULL DEFAULT 'echo',
    status VARCHAR(64) NOT NULL DEFAULT 'active',
    config JSONB NOT NULL DEFAULT '{}'::jsonb,
    signing_secret VARCHAR(255) NOT NULL,
    api_token VARCHAR(255) NOT NULL,
    inserted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS bot_instances_external_bot_id_index
    ON bot_instances (external_bot_id);
CREATE INDEX IF NOT EXISTS bot_instances_handler_key_index
    ON bot_instances (handler_key);
CREATE INDEX IF NOT EXISTS bot_instances_status_index
    ON bot_instances (status);

CREATE TABLE IF NOT EXISTS event_inbox (
    id UUID PRIMARY KEY,
    external_event_id VARCHAR(255) NOT NULL,
    event_type VARCHAR(255) NOT NULL,
    bot_instance_id UUID NOT NULL REFERENCES bot_instances(id) ON DELETE CASCADE,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    status VARCHAR(64) NOT NULL DEFAULT 'received',
    attempt_count INTEGER NOT NULL DEFAULT 0,
    received_at TIMESTAMPTZ NOT NULL,
    processed_at TIMESTAMPTZ,
    last_error TEXT,
    inserted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

-- Additive columns for SKIP LOCKED worker scheduling (safe on existing Elixir DBs).
ALTER TABLE event_inbox ADD COLUMN IF NOT EXISTS next_run_at TIMESTAMPTZ;
ALTER TABLE event_inbox ADD COLUMN IF NOT EXISTS locked_at TIMESTAMPTZ;

CREATE UNIQUE INDEX IF NOT EXISTS event_inbox_bot_instance_id_external_event_id_index
    ON event_inbox (bot_instance_id, external_event_id);
CREATE INDEX IF NOT EXISTS event_inbox_bot_instance_id_index
    ON event_inbox (bot_instance_id);
CREATE INDEX IF NOT EXISTS event_inbox_status_index
    ON event_inbox (status);
CREATE INDEX IF NOT EXISTS event_inbox_event_type_index
    ON event_inbox (event_type);
CREATE INDEX IF NOT EXISTS event_inbox_received_at_index
    ON event_inbox (received_at);
CREATE INDEX IF NOT EXISTS event_inbox_ready_queue_index
    ON event_inbox (next_run_at)
    WHERE status IN ('queued', 'failed') AND next_run_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS bot_execution_logs (
    id UUID PRIMARY KEY,
    bot_instance_id UUID NOT NULL REFERENCES bot_instances(id) ON DELETE CASCADE,
    event_inbox_id UUID REFERENCES event_inbox(id) ON DELETE SET NULL,
    handler_key VARCHAR(255) NOT NULL,
    status VARCHAR(64) NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    duration_ms INTEGER,
    error_code VARCHAR(255),
    error_message TEXT,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    inserted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS bot_execution_logs_bot_instance_id_index
    ON bot_execution_logs (bot_instance_id);
CREATE INDEX IF NOT EXISTS bot_execution_logs_event_inbox_id_index
    ON bot_execution_logs (event_inbox_id);
CREATE INDEX IF NOT EXISTS bot_execution_logs_status_index
    ON bot_execution_logs (status);
CREATE INDEX IF NOT EXISTS bot_execution_logs_started_at_index
    ON bot_execution_logs (started_at);

CREATE TABLE IF NOT EXISTS outbound_requests (
    id UUID PRIMARY KEY,
    bot_instance_id UUID NOT NULL REFERENCES bot_instances(id) ON DELETE CASCADE,
    idempotency_key VARCHAR(255) NOT NULL,
    operation VARCHAR(255) NOT NULL,
    target_id VARCHAR(255),
    status VARCHAR(64) NOT NULL DEFAULT 'pending',
    response_code INTEGER,
    request_id VARCHAR(255),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    inserted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS outbound_requests_bot_instance_id_idempotency_key_index
    ON outbound_requests (bot_instance_id, idempotency_key);
CREATE INDEX IF NOT EXISTS outbound_requests_operation_index
    ON outbound_requests (operation);
CREATE INDEX IF NOT EXISTS outbound_requests_status_index
    ON outbound_requests (status);
CREATE INDEX IF NOT EXISTS outbound_requests_updated_at_index
    ON outbound_requests (updated_at);

CREATE INDEX IF NOT EXISTS event_inbox_updated_at_index
    ON event_inbox (updated_at);
