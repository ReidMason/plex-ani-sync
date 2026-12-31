-- +goose Up
CREATE TABLE mirror_plans (
    user_id bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    plan    jsonb NOT NULL,
    made_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE mirror_plans;
