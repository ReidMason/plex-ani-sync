-- +goose Up
CREATE TABLE jellyfin_sign_ins (
    media_source_id  bigint PRIMARY KEY REFERENCES media_sources (id) ON DELETE CASCADE,
    token_encrypted  bytea NOT NULL,
    device_id        text NOT NULL,
    jellyfin_user_id text NOT NULL
);

-- +goose Down
DROP TABLE jellyfin_sign_ins;
