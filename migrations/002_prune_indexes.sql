CREATE INDEX IF NOT EXISTS event_inbox_updated_at_index
    ON event_inbox (updated_at);

CREATE INDEX IF NOT EXISTS outbound_requests_updated_at_index
    ON outbound_requests (updated_at);
