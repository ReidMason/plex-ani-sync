-- +goose Up
CREATE TABLE restore_plans (
    user_id        bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    plan_encrypted bytea NOT NULL,
    made_at        timestamptz NOT NULL
);

-- +goose Down
DROP TABLE restore_plans;
