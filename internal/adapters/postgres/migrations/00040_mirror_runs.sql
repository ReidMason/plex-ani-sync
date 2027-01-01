-- +goose Up
CREATE TABLE mirror_runs (
    user_id bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    run     jsonb NOT NULL,
    ran_at  timestamptz NOT NULL
);

-- +goose Down
DROP TABLE mirror_runs;
