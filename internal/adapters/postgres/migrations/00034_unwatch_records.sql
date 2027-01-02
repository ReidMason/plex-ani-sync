-- +goose Up
ALTER TABLE mirror_records ADD COLUMN marked_as text NOT NULL DEFAULT 'watched' CHECK (marked_as IN ('watched', 'unwatched'));

-- Each play by a Mirror or a Restore is looked up in it.
CREATE INDEX mirror_records_unwatched ON mirror_records (user_id, item_id, id) WHERE marked_as = 'unwatched';

-- +goose Down
-- Every record left would be taken for a play.
DELETE FROM mirror_records WHERE marked_as = 'unwatched';
ALTER TABLE mirror_records DROP COLUMN marked_as;
