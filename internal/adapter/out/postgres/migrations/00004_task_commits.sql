-- +goose Up
CREATE TABLE platform.task_pushes (
    id             bigserial PRIMARY KEY,
    task_id        bigint NOT NULL REFERENCES platform.tasks (id),
    branch         text NOT NULL,
    requested_at   timestamptz NOT NULL,
    finished_at    timestamptz,
    repo           text NOT NULL DEFAULT '',
    default_branch text NOT NULL DEFAULT '',
    failure        text NOT NULL DEFAULT ''
);

CREATE TABLE platform.commit_author (
    id    boolean PRIMARY KEY DEFAULT true CHECK (id),
    name  text NOT NULL,
    email text NOT NULL
);

-- +goose Down
DROP TABLE platform.commit_author;
DROP TABLE platform.task_pushes;
