-- +goose Up
ALTER TABLE platform.tasks
    ALTER COLUMN kind SET DEFAULT 'develop',
    ADD COLUMN based_on bigint NOT NULL DEFAULT 0,
    ADD COLUMN files jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN website_published boolean NOT NULL DEFAULT false;

UPDATE platform.tasks SET website_published = true WHERE kind = 'website' AND status = 'succeeded';
UPDATE platform.tasks SET based_on = split_part(base, '/', 2)::bigint WHERE base <> '';

-- +goose Down
UPDATE platform.tasks SET kind = 'website' WHERE website_published;

ALTER TABLE platform.tasks
    DROP COLUMN website_published,
    DROP COLUMN files,
    DROP COLUMN based_on,
    ALTER COLUMN kind DROP DEFAULT;
