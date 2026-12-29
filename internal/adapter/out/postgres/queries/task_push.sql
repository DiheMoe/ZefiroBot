-- name: InsertTaskPush :one
INSERT INTO platform.task_pushes (task_id, repo, branch, requested_at)
VALUES (@task_id, @repo, @branch, @requested_at)
RETURNING id;

-- name: TaskPush :one
SELECT id, task_id, branch, requested_at, finished_at, repo, default_branch, failure
FROM platform.task_pushes
WHERE id = @id;

-- name: WaitingTaskPushes :many
SELECT p.id, p.task_id, p.repo, p.branch, t.target
FROM platform.task_pushes p
JOIN platform.tasks t ON t.id = p.task_id
WHERE p.finished_at IS NULL AND p.requested_at > @since AND t.runner_id = @runner_id::text
ORDER BY p.id;

-- name: FinishTaskPush :exec
UPDATE platform.task_pushes
SET finished_at = @at::timestamptz, repo = @repo, default_branch = @default_branch, failure = @failure
WHERE id = @id AND finished_at IS NULL;
