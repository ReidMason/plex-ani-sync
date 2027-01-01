-- +goose Up
ALTER TABLE mirror_records ADD COLUMN media_source_identity text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE mirror_records DROP COLUMN media_source_identity;
