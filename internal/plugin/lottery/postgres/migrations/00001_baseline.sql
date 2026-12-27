-- +goose Up
-- 基线：00001 到 00002 压缩成的一个迁移，建出的表结构和数据与依次执行它们一样。
-- 兼容上一个版本：上一个版本的数据库已经执行过 00001，goose 不再执行这个迁移，空的数据库只执行它
CREATE SCHEMA IF NOT EXISTS lottery;

CREATE TABLE lottery.lotteries (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    prize          text,
    places         integer NOT NULL CHECK (places > 0),
    drawn          boolean NOT NULL DEFAULT false,
    seed           text,
    CONSTRAINT lotteries_seed_check CHECK (drawn OR seed IS NOT NULL)
);

CREATE UNIQUE INDEX lotteries_running ON lottery.lotteries (workspace_kind, workspace_id) WHERE NOT drawn;
CREATE INDEX lotteries_drawn ON lottery.lotteries (workspace_kind, workspace_id, id) WHERE drawn;

CREATE TABLE lottery.participants (
    lottery_id bigint NOT NULL REFERENCES lottery.lotteries (id) ON DELETE CASCADE,
    openid     text NOT NULL,
    seq        bigint GENERATED ALWAYS AS IDENTITY,
    PRIMARY KEY (lottery_id, openid)
);

CREATE TABLE lottery.winners (
    lottery_id bigint NOT NULL REFERENCES lottery.lotteries (id) ON DELETE CASCADE,
    openid     text NOT NULL,
    PRIMARY KEY (lottery_id, openid)
);
