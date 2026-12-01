CREATE TABLE IF NOT EXISTS chat_settings (
    chat_id BIGINT PRIMARY KEY REFERENCES chats(chat_id) ON DELETE CASCADE,
    topic_id BIGINT NOT NULL CHECK (topic_id > 1),
    cleaning JSONB NOT NULL DEFAULT '{}'
);
