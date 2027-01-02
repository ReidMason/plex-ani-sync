-- +goose Up
-- Not known for items remembered before this.
ALTER TABLE mirror_items ADD COLUMN episodes jsonb;

-- +goose Down
ALTER TABLE mirror_items DROP COLUMN episodes;
