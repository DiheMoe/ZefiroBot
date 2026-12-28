-- +goose Up
ALTER TABLE platform.tasks
    DROP CONSTRAINT tasks_kind_check,
    ADD CONSTRAINT tasks_kind_check CHECK (kind IN ('develop', 'analyze', 'website')),
    ADD COLUMN website_id text NOT NULL DEFAULT '',
    ADD COLUMN website_url text NOT NULL DEFAULT '';

-- +goose Down
UPDATE platform.tasks SET kind = 'develop' WHERE kind = 'website';

ALTER TABLE platform.tasks
    DROP COLUMN website_url,
    DROP COLUMN website_id,
    DROP CONSTRAINT tasks_kind_check,
    ADD CONSTRAINT tasks_kind_check CHECK (kind IN ('develop', 'analyze'));
