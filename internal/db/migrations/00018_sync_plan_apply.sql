-- +goose Up
ALTER TABLE sync_plans
    ADD COLUMN mode    text NOT NULL DEFAULT 'dry_run' CHECK (mode IN ('dry_run', 'apply')),
    ADD COLUMN written integer NOT NULL DEFAULT 0,
    ADD COLUMN failed  jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN notice  text CHECK (notice IN ('not_authorised'));

-- +goose Down
ALTER TABLE sync_plans DROP COLUMN mode, DROP COLUMN written, DROP COLUMN failed, DROP COLUMN notice;
