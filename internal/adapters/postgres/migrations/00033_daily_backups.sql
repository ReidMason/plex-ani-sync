-- +goose Up
ALTER TABLE users ADD COLUMN daily_backups boolean NOT NULL DEFAULT true;

-- the Plex Account a Backup is of, which origin_identity lacks; empty when unknown or already part of it
ALTER TABLE backups ADD COLUMN origin_account_id text NOT NULL DEFAULT '';

-- backup_failure is a code, empty once the last attempt worked
ALTER TABLE media_sources
    ADD COLUMN backed_up_at timestamptz,
    ADD COLUMN backup_failure text NOT NULL DEFAULT '',
    ADD COLUMN backup_failed_at timestamptz;
ALTER TABLE trackers
    ADD COLUMN backed_up_at timestamptz,
    ADD COLUMN backup_failure text NOT NULL DEFAULT '',
    ADD COLUMN backup_failed_at timestamptz;

-- +goose Down
ALTER TABLE trackers DROP COLUMN backed_up_at, DROP COLUMN backup_failure, DROP COLUMN backup_failed_at;
ALTER TABLE media_sources DROP COLUMN backed_up_at, DROP COLUMN backup_failure, DROP COLUMN backup_failed_at;
ALTER TABLE backups DROP COLUMN origin_account_id;
ALTER TABLE users DROP COLUMN daily_backups;
