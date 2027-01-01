-- +goose Up
ALTER TABLE media_sources
    ADD COLUMN mirror_direction text NOT NULL DEFAULT 'off' CHECK (mirror_direction IN ('off', 'both_ways', 'copy_from', 'copy_to')),
    DROP COLUMN included_in_mirror;

-- +goose Down
ALTER TABLE media_sources ADD COLUMN included_in_mirror boolean NOT NULL DEFAULT false;

-- An included server is both read and changed, so only that choice can be kept.
UPDATE media_sources SET included_in_mirror = true WHERE mirror_direction = 'both_ways';

ALTER TABLE media_sources DROP COLUMN mirror_direction;
