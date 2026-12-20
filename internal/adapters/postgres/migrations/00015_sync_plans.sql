-- +goose Up
CREATE TABLE sync_plans (
    user_id     bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    plan        jsonb NOT NULL,
    computed_at timestamptz NOT NULL,
    trigger     text NOT NULL CHECK (trigger IN ('scheduled', 'manual')),
    outcome     text NOT NULL CHECK (outcome IN ('succeeded'))
);

-- +goose Down
DROP TABLE sync_plans;
