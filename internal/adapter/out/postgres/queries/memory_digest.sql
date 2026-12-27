-- name: InsertDigest :exec
INSERT INTO platform.agent_memory_digests (workspace_kind, workspace_id, from_seq, to_seq, openid, created_at)
VALUES (@workspace_kind, @workspace_id, @from_seq, @to_seq, @openid, @created_at);

-- name: ClaimDigest :one
UPDATE platform.agent_memory_digests
SET due_at = now() + @lease::interval, attempts = attempts + 1
WHERE id = (
    SELECT d.id
    FROM platform.agent_memory_digests AS d
    WHERE d.due_at <= now()
      AND NOT EXISTS (
          SELECT 1
          FROM platform.agent_memory_digests AS e
          WHERE e.workspace_kind = d.workspace_kind AND e.workspace_id = d.workspace_id AND e.id < d.id
      )
    ORDER BY d.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, workspace_kind, workspace_id, from_seq, to_seq, openid, attempts, done;

-- name: MarkDigested :exec
UPDATE platform.agent_memory_digests
SET done = array_append(done, @key::text)
WHERE id = @id AND NOT @key::text = ANY(done);

-- name: RetryDigest :exec
UPDATE platform.agent_memory_digests
SET due_at = now() + @after::interval
WHERE id = @id;

-- name: ReleaseDigest :exec
UPDATE platform.agent_memory_digests
SET due_at = now(), attempts = attempts - 1
WHERE id = $1;

-- name: DeleteDigest :exec
DELETE FROM platform.agent_memory_digests
WHERE id = $1;

-- name: EntriesBetween :many
SELECT e.seq, e.kind, e.created_at, e.persona_id, e.summary, e.first_kept_seq, e.pruned_before_seq, e.messages,
       e.protocol, e.provider_id, e.model, e.effort, NULL::bytea AS raw, e.text, e.stop_reason,
       e.uses, NULL::text AS fingerprint, e.results, e.recalls, e.forgotten, e.skills, e.task_updates
FROM platform.agent_entries AS e
WHERE e.workspace_kind = @workspace_kind AND e.workspace_id = @workspace_id AND e.seq BETWEEN @from_seq AND @to_seq
ORDER BY e.seq;
