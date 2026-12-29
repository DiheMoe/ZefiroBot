-- +goose Up
CREATE SCHEMA IF NOT EXISTS steam;

CREATE TABLE steam.players (
    steam_id   bigint PRIMARY KEY,
    name       text NOT NULL,
    avatar     text NOT NULL,
    persona    smallint NOT NULL DEFAULT 0,
    app_id     bigint NOT NULL DEFAULT 0,
    game_name  text NOT NULL DEFAULT '',
    game_icon  text NOT NULL DEFAULT '',
    since      timestamptz,
    left_at    timestamptz,
    checked_at timestamptz
);

CREATE TABLE steam.subscriptions (
    group_id   text NOT NULL,
    steam_id   bigint NOT NULL REFERENCES steam.players (steam_id),
    remark     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, steam_id)
);

CREATE INDEX subscriptions_steam_id ON steam.subscriptions (steam_id);

-- +goose Down
DROP TABLE steam.subscriptions;
DROP TABLE steam.players;
