CREATE TABLE IF NOT EXISTS chats (
    chat_id BIGINT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    next_absence_id BIGINT NOT NULL DEFAULT 1 CHECK (next_absence_id > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS members (
    chat_id BIGINT NOT NULL REFERENCES chats(chat_id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL,
    name TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    active BOOLEAN NOT NULL DEFAULT true,
    joined_at DATE NOT NULL,
    PRIMARY KEY (chat_id, user_id)
);

CREATE TABLE IF NOT EXISTS absences (
    chat_id BIGINT NOT NULL REFERENCES chats(chat_id) ON DELETE CASCADE,
    absence_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    from_date DATE NOT NULL,
    to_date DATE NOT NULL,
    PRIMARY KEY (chat_id, absence_id),
    CHECK (to_date >= from_date)
);

CREATE INDEX IF NOT EXISTS absences_lookup_idx
    ON absences (chat_id, user_id, from_date, to_date);

CREATE TABLE IF NOT EXISTS duties (
    duty_id BIGSERIAL PRIMARY KEY,
    chat_id BIGINT NOT NULL REFERENCES chats(chat_id) ON DELETE CASCADE,
    duty_date DATE NOT NULL,
    user_id BIGINT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('scheduled', 'completed', 'missed', 'cancelled'))
);

CREATE INDEX IF NOT EXISTS duties_chat_date_idx
    ON duties (chat_id, duty_date);
