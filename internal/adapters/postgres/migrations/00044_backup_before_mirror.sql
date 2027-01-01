-- +goose Up
ALTER TABLE backups DROP CONSTRAINT backups_trigger_check;
ALTER TABLE backups ADD CONSTRAINT backups_trigger_check CHECK (trigger IN ('manual', 'daily', 'before_restore', 'before_mirror', 'uploaded'));

-- +goose Down
-- Both are deleted by the same rules.
UPDATE backups SET trigger = 'before_restore' WHERE trigger = 'before_mirror';
ALTER TABLE backups DROP CONSTRAINT backups_trigger_check;
ALTER TABLE backups ADD CONSTRAINT backups_trigger_check CHECK (trigger IN ('manual', 'daily', 'before_restore', 'uploaded'));
