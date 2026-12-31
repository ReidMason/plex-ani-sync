-- +goose Up
CREATE TABLE mirror_libraries (
    media_source_id bigint NOT NULL REFERENCES media_sources (id) ON DELETE CASCADE,
    library_key     text NOT NULL,
    title           text NOT NULL,
    PRIMARY KEY (media_source_id, library_key)
);

INSERT INTO mirror_libraries (media_source_id, library_key, title)
SELECT al.media_source_id, al.library_key, al.title
FROM anime_libraries al
JOIN media_sources ms ON ms.id = al.media_source_id
WHERE ms.included_in_mirror;

-- +goose Down
DROP TABLE mirror_libraries;
