-- +goose Up
-- An item can still show a play that was unwatched on every server that could be changed.
ALTER TABLE mirror_items
    ADD COLUMN outstanding_since timestamptz,
    ADD CHECK (outstanding_since IS NULL OR watched);

-- +goose Down
ALTER TABLE mirror_items DROP COLUMN outstanding_since;
