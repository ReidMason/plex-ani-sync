-- +goose Up
CREATE TABLE audit_records (
    id              bigserial PRIMARY KEY,
    user_id         bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at      timestamptz NOT NULL,
    trigger         text NOT NULL CHECK (trigger IN ('manual', 'scheduled')),
    anilist_id      bigint NOT NULL,
    before_status   text,
    before_progress integer,
    after_status    text NOT NULL,
    after_progress  integer NOT NULL,
    outcome         text NOT NULL CHECK (outcome IN ('succeeded', 'failed', 'not_attempted')),
    CHECK ((before_status IS NULL) = (before_progress IS NULL))
);

CREATE INDEX audit_records_user_newest ON audit_records (user_id, id DESC);

-- +goose Down
DROP TABLE audit_records;
