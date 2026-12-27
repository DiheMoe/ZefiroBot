-- name: LockReminders :exec
-- 两个副本同时设提醒时，各自数到的个数都可能没到上限，所以数之前挡住别的写入，直到事务结束。
LOCK TABLE reminder.reminders IN SHARE ROW EXCLUSIVE MODE;

-- name: ActiveByCreator :many
SELECT id, workspace_kind, workspace_id, creator_openid, target_openids, content, repeat, first_at, next_at, reply_to, reply_at, status, failure
FROM reminder.reminders
WHERE status = 'active' AND creator_openid = @creator_openid
ORDER BY id;

-- name: CountActive :one
SELECT count(*)::integer FROM reminder.reminders
WHERE status = 'active' AND workspace_kind = @workspace_kind AND workspace_id = @workspace_id;

-- name: InsertReminder :one
INSERT INTO reminder.reminders (workspace_kind, workspace_id, creator_openid, target_openids, content, repeat,
    first_at, next_at, reply_to, reply_at, status, failure)
VALUES (@workspace_kind, @workspace_id, @creator_openid, @target_openids, @content, @repeat,
    @first_at, @next_at, @reply_to, @reply_at, @status, @failure)
RETURNING id;

-- name: GetReminder :one
SELECT id, workspace_kind, workspace_id, creator_openid, target_openids, content, repeat, first_at, next_at, reply_to, reply_at, status, failure
FROM reminder.reminders
WHERE id = @id AND workspace_kind = @workspace_kind AND workspace_id = @workspace_id;

-- name: ListReminders :many
SELECT id, workspace_kind, workspace_id, creator_openid, target_openids, content, repeat, first_at, next_at, reply_to, reply_at, status, failure
FROM reminder.reminders
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id
    AND (status = 'active' OR status = 'failed' AND next_at >= @failed_since)
ORDER BY next_at, id;

-- name: SetStatus :execrows
UPDATE reminder.reminders SET status = @to_status, failure = @failure
WHERE id = @id AND status = @from_status;

-- name: NextDue :one
SELECT id, workspace_kind, workspace_id, creator_openid, target_openids, content, repeat, first_at, next_at, reply_to, reply_at, status, failure
FROM reminder.reminders
WHERE status = 'active' AND next_at <= @now
ORDER BY next_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: Advance :exec
UPDATE reminder.reminders SET next_at = @next_at, status = @status, failure = @failure
WHERE id = @id;
