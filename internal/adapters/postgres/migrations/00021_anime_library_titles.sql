-- +goose Up
ALTER TABLE anime_libraries ADD COLUMN title text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE anime_libraries DROP COLUMN title;
