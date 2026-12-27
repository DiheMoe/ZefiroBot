-- +goose Up
-- 基线：00001 到 00008 压缩成的一个迁移，建出的表结构和数据与依次执行它们一样。
-- 兼容上一个版本：上一个版本的数据库已经执行过 00001，goose 不再执行这个迁移，空的数据库只执行它
CREATE SCHEMA IF NOT EXISTS reminder;

CREATE TABLE reminder.reminders (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    content        text NOT NULL,
    repeat         text NOT NULL,
    first_at       timestamptz NOT NULL,
    next_at        timestamptz NOT NULL,
    reply_to       text NOT NULL,
    reply_at       timestamptz NOT NULL,
    status         text NOT NULL,
    failure        text NOT NULL,
    creator_openid text NOT NULL,
    target_openids text[] NOT NULL
);

CREATE INDEX reminders_due ON reminder.reminders (next_at) WHERE status = 'active';
CREATE INDEX reminders_workspace ON reminder.reminders (workspace_kind, workspace_id, next_at);
CREATE INDEX reminders_creator_openid ON reminder.reminders (creator_openid) WHERE status = 'active';
