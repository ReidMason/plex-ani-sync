-- +goose Up
-- The address is a secret the app has to show again, so it is kept encrypted, and hashed to look it up.
CREATE TABLE webhook_addresses (
    media_source_id   bigint PRIMARY KEY REFERENCES media_sources (id) ON DELETE CASCADE,
    address_hash      bytea NOT NULL UNIQUE,
    address_encrypted bytea NOT NULL,
    last_message_at   timestamptz
);

-- +goose Down
DROP TABLE webhook_addresses;
