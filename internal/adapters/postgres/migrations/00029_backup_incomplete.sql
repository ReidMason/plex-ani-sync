-- +goose Up
-- why a Backup lacks some of what its origin holds; empty for a whole one
ALTER TABLE backups ADD COLUMN incomplete text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE backups DROP COLUMN incomplete;
