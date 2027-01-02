-- +goose Up
-- Not known for items remembered before this.
ALTER TABLE mirror_items
    ADD COLUMN shown_played_at timestamptz,
    ADD COLUMN play_noticed_at timestamptz;

-- +goose Down
ALTER TABLE mirror_items
    DROP COLUMN shown_played_at,
    DROP COLUMN play_noticed_at;
