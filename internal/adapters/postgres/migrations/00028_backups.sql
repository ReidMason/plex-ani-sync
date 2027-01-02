-- +goose Up
CREATE TABLE backups (
    id                 bigserial PRIMARY KEY,
    user_id            bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    made_at            timestamptz NOT NULL,
    trigger            text NOT NULL CHECK (trigger IN ('manual', 'daily', 'before_restore', 'uploaded')),
    origin_kind        text NOT NULL,
    origin_address     text NOT NULL,
    origin_identity    text NOT NULL,
    items              integer NOT NULL,
    contents_encrypted bytea NOT NULL
);

CREATE INDEX backups_user_newest ON backups (user_id, made_at DESC, id DESC);

-- +goose Down
DROP TABLE backups;
