-- +goose Up
-- 基线：00001 到 00006 压缩成的一个迁移，建出的表结构和数据与依次执行它们一样。
-- 兼容上一个版本：上一个版本的数据库已经执行过 00001，goose 不再执行这个迁移，空的数据库只执行它
CREATE SCHEMA IF NOT EXISTS qa;

CREATE TABLE qa.pairs (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    question       text NOT NULL,
    question_key   text NOT NULL,
    answer         text NOT NULL,
    openid         text NOT NULL
);

CREATE UNIQUE INDEX pairs_openid_question ON qa.pairs (workspace_kind, workspace_id, openid, question_key);

CREATE INDEX pairs_openid ON qa.pairs (openid);

CREATE TABLE qa.images (
    pair_id      bigint NOT NULL REFERENCES qa.pairs (id) ON DELETE CASCADE,
    position     integer NOT NULL,
    content_type text NOT NULL,
    data         bytea NOT NULL,
    PRIMARY KEY (pair_id, position)
);
