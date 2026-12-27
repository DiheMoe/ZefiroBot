-- name: ImageTheme :one
SELECT template, palette FROM platform.image_theme;

-- name: SetImageTheme :exec
INSERT INTO platform.image_theme (template, palette)
VALUES (@template, @palette)
ON CONFLICT (id) DO UPDATE
SET template = EXCLUDED.template, palette = EXCLUDED.palette;

-- name: DeleteImageTheme :exec
DELETE FROM platform.image_theme;
