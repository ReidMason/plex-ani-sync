-- +goose Up
ALTER TABLE media_sources ADD COLUMN included_in_mirror boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE media_sources DROP COLUMN included_in_mirror;
