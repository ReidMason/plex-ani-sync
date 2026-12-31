-- +goose Up
CREATE TABLE mirror_records (
    id                  bigserial PRIMARY KEY,
    user_id             bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    attempted_at        timestamptz NOT NULL,
    media_source_url    text NOT NULL,
    media_source_kind   text NOT NULL,
    item_id             text NOT NULL,
    show_tvdb_id        bigint NOT NULL,
    show_title          text NOT NULL,
    season              integer NOT NULL,
    episode_number      integer,
    last_episode_number integer,
    episode_title       text NOT NULL,
    episode_tvdb_id     text NOT NULL,
    episode_tmdb_id     text NOT NULL,
    episode_imdb_id     text NOT NULL,
    real_played_at      timestamptz,
    outcome             text NOT NULL CHECK (outcome IN ('succeeded', 'failed', 'unconfirmed')),
    failure             text NOT NULL,
    shown_played_at     timestamptz
);

CREATE INDEX mirror_records_user_newest ON mirror_records (user_id, id DESC);

-- +goose Down
DROP TABLE mirror_records;
