CREATE TABLE IF NOT EXISTS notifications (
    notification_id BIGSERIAL PRIMARY KEY,
    chat_id BIGINT NOT NULL REFERENCES chat_settings(chat_id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    event_date DATE NOT NULL,
    body TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    retry_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at TIMESTAMPTZ,
    UNIQUE (chat_id, kind, event_date)
);

CREATE INDEX IF NOT EXISTS notifications_pending_idx
    ON notifications (retry_at, notification_id) WHERE sent_at IS NULL;
