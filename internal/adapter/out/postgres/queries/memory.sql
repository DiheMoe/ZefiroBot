-- name: LockMemories :exec
-- 74260002 要和 ShareMemoryLock 一致，这样两个查询才锁同一把咨询锁。
SELECT pg_advisory_xact_lock(74260002, hashtext(@key::text));

-- name: MemoriesInScope :many
SELECT id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
FROM platform.agent_memories
WHERE scope = @scope
  AND subject_openid IS NOT DISTINCT FROM sqlc.narg(subject_openid)
  AND (scope = 'person' OR (workspace_kind IS NOT DISTINCT FROM sqlc.narg(workspace_kind) AND workspace_id IS NOT DISTINCT FROM sqlc.narg(workspace_id)))
ORDER BY id;

-- name: InsertMemory :one
INSERT INTO platform.agent_memories (
    scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
) VALUES (
    @scope, sqlc.narg(workspace_kind), sqlc.narg(workspace_id), sqlc.narg(subject_openid), @content, @author_openid, @author_name, @source,
    @created_at
)
RETURNING id;

-- name: DeleteMemory :many
DELETE FROM platform.agent_memories
WHERE id = $1
RETURNING id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at;

-- name: MemoriesByID :many
SELECT id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
FROM platform.agent_memories
WHERE id = ANY(@ids::bigint[])
ORDER BY id;

-- name: GlobalMemories :many
SELECT id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
FROM platform.agent_memories
WHERE scope = 'global'
ORDER BY id;

-- name: WorkspaceMemories :many
SELECT id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
FROM platform.agent_memories
WHERE scope = 'workspace' AND workspace_kind = @workspace_kind AND workspace_id = @workspace_id
ORDER BY id;

-- name: PersonMemories :many
SELECT id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at
FROM platform.agent_memories
WHERE scope = 'person' AND subject_openid = ANY(@subjects::text[])
ORDER BY id;

-- name: OptedOut :one
SELECT EXISTS (SELECT 1 FROM platform.agent_memory_optout WHERE openid = $1);

-- name: InsertOptOut :exec
INSERT INTO platform.agent_memory_optout (openid, created_at)
VALUES (@openid, @created_at)
ON CONFLICT DO NOTHING;

-- name: DeleteOptOut :exec
DELETE FROM platform.agent_memory_optout
WHERE openid = $1;

-- name: DeleteSubjectMemories :many
DELETE FROM platform.agent_memories
WHERE scope = 'person' AND subject_openid = $1
RETURNING id, scope, workspace_kind, workspace_id, subject_openid, content, author_openid, author_name, source, created_at;

-- name: DeleteSpeakerIndex :exec
DELETE FROM platform.agent_message_index
WHERE openid = $1;

-- name: RaiseDigestFloor :exec
INSERT INTO platform.agent_memory_floors (scope, workspace_kind, workspace_id, openid, since)
VALUES (@scope, @workspace_kind, @workspace_id, @openid, @since)
ON CONFLICT (scope, workspace_kind, workspace_id, openid) DO UPDATE
SET since = GREATEST(platform.agent_memory_floors.since, EXCLUDED.since);

-- name: DigestFloors :many
SELECT scope, openid, since
FROM platform.agent_memory_floors
WHERE (scope = 'workspace' AND workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND openid = '')
   OR (scope = 'person' AND workspace_kind = '' AND workspace_id = '' AND openid = ANY(@subjects::text[]));

-- name: OptedOutAmong :many
SELECT openid
FROM platform.agent_memory_optout
WHERE openid = ANY(@subjects::text[]);
