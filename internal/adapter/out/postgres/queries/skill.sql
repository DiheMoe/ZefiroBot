-- name: ListSkills :many
SELECT
    s.name, s.description, s.skill_md, s.hash, s.enabled, s.actor_openid, s.saved_at,
    COALESCE(array_agg(f.path ORDER BY f.path) FILTER (WHERE f.path IS NOT NULL), '{}')::text[] AS paths
FROM platform.skills AS s
LEFT JOIN platform.skill_files AS f ON f.skill_id = s.id
GROUP BY s.id
ORDER BY s.name;

-- name: GetSkill :one
SELECT
    s.name, s.description, s.skill_md, s.hash, s.enabled, s.actor_openid, s.saved_at,
    COALESCE(array_agg(f.path ORDER BY f.path) FILTER (WHERE f.path IS NOT NULL), '{}')::text[] AS paths
FROM platform.skills AS s
LEFT JOIN platform.skill_files AS f ON f.skill_id = s.id
WHERE s.name = @name
GROUP BY s.id;

-- name: ListEnabledSkills :many
SELECT name, description, hash
FROM platform.skills
WHERE enabled
ORDER BY name;

-- name: ListSkillFiles :many
SELECT f.path, f.content
FROM platform.skill_files AS f
JOIN platform.skills AS s ON s.id = f.skill_id
WHERE s.name = @name
ORDER BY f.path;

-- name: GetSkillFile :one
SELECT f.content
FROM platform.skill_files AS f
JOIN platform.skills AS s ON s.id = f.skill_id
WHERE s.name = @name AND f.path = @path;

-- name: LockSkills :exec
LOCK TABLE platform.skills IN SHARE ROW EXCLUSIVE MODE;

-- name: SkillState :one
SELECT id, hash, enabled
FROM platform.skills
WHERE name = @name;

-- name: InsertSkill :one
INSERT INTO platform.skills (name, description, skill_md, hash, enabled, actor_openid, saved_at)
VALUES (@name, @description, @skill_md, @hash, true, @actor_openid, @saved_at)
RETURNING id;

-- name: UpdateSkill :exec
UPDATE platform.skills
SET description = @description, skill_md = @skill_md, hash = @hash, actor_openid = @actor_openid, saved_at = @saved_at
WHERE id = @id;

-- name: DeleteSkillFiles :exec
DELETE FROM platform.skill_files WHERE skill_id = @skill_id;

-- name: InsertSkillFiles :exec
INSERT INTO platform.skill_files (skill_id, path, content)
SELECT @skill_id, unnest(@paths::text[]), unnest(@contents::text[]);

-- name: SetSkillEnabled :execrows
UPDATE platform.skills SET enabled = @enabled WHERE name = @name;

-- name: DeleteSkill :execrows
DELETE FROM platform.skills WHERE name = @name;
