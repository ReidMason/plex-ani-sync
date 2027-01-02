-- +goose Up
CREATE TABLE webhook_mirror_failures (
    user_id   bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    failure   jsonb NOT NULL,
    failed_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE webhook_mirror_failures;
