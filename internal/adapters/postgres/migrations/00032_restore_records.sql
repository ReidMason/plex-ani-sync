-- +goose Up
ALTER TABLE mirror_records ADD COLUMN written_by text NOT NULL DEFAULT 'mirror' CHECK (written_by IN ('mirror', 'restore'));

-- +goose Down
-- A record of a Restore stays, as its false play date would otherwise be taken for a real one.
ALTER TABLE mirror_records DROP COLUMN written_by;
