-- +goose Up
CREATE TABLE scheduled_syncs (
    user_id           bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    enabled           boolean NOT NULL DEFAULT false,
    mode              text NOT NULL DEFAULT 'dry_run' CHECK (mode IN ('dry_run', 'apply')),
    enabled_at        timestamptz,
    last_succeeded_at timestamptz
);

ALTER TABLE sync_plans DROP CONSTRAINT sync_plans_outcome_check;
ALTER TABLE sync_plans ADD CONSTRAINT sync_plans_outcome_check CHECK (outcome IN ('succeeded', 'failed'));

-- +goose Down
ALTER TABLE sync_plans DROP CONSTRAINT sync_plans_outcome_check;
ALTER TABLE sync_plans ADD CONSTRAINT sync_plans_outcome_check CHECK (outcome IN ('succeeded'));
DROP TABLE scheduled_syncs;
