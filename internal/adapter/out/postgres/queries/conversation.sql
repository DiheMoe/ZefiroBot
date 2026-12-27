-- name: ConversationPageEntries :many
SELECT e.seq, e.kind, e.created_at, e.persona_id, e.summary, e.first_kept_seq, e.pruned_before_seq, e.messages,
       e.protocol, e.provider_id, e.model, e.effort, NULL::bytea AS raw, e.text, e.stop_reason,
       e.uses, NULL::text AS fingerprint, e.results, e.recalls, e.forgotten, e.skills, e.task_updates
FROM platform.agent_entries AS e
WHERE e.workspace_kind = @workspace_kind AND e.workspace_id = @workspace_id AND e.seq < @before
  AND e.seq >= COALESCE((
      SELECT u.seq
      FROM platform.agent_entries AS u
      WHERE u.workspace_kind = @workspace_kind AND u.workspace_id = @workspace_id AND u.kind = 'user' AND u.seq < @before
      ORDER BY u.seq DESC
      OFFSET @newer_turns
      LIMIT 1
  ), 0)
ORDER BY e.seq;

-- name: HasEntriesBefore :one
SELECT EXISTS (
    SELECT 1
    FROM platform.agent_entries
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND seq < @seq
);
