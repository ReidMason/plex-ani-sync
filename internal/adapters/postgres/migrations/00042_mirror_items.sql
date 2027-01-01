-- +goose Up
-- A Library that no longer takes part in Mirror takes what is remembered about it along.
CREATE TABLE mirror_items (
    media_source_id  bigint NOT NULL,
    library_key      text NOT NULL,
    item_id          text NOT NULL,
    server_identity  text NOT NULL,
    account_id       text NOT NULL,
    watched          boolean NOT NULL,
    copied_from      boolean NOT NULL,
    added_at         timestamptz,
    read_at          timestamptz NOT NULL,
    unwatched_since  timestamptz,
    waiting_episodes jsonb,
    PRIMARY KEY (media_source_id, library_key, item_id),
    FOREIGN KEY (media_source_id, library_key) REFERENCES mirror_libraries (media_source_id, library_key) ON DELETE CASCADE,
    CHECK (unwatched_since IS NULL OR NOT watched)
) WITH (fillfactor = 80);

-- +goose Down
DROP TABLE mirror_items;
