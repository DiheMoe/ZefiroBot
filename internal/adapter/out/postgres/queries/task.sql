-- name: InsertTask :one
INSERT INTO platform.tasks (target, base, based_on, text, workspace_kind, workspace_id, openid, status, created_at, website_id, website_url)
VALUES (@target, @base, @based_on, @text, @workspace_kind, @workspace_id, @openid, @status, @created_at, @website_id, @website_url)
RETURNING id;

-- name: GetTask :one
SELECT id, revision, target, base, based_on, text, workspace_kind, workspace_id, openid, status, cancel_requested, failures,
       lease_expires_at, created_at, card_shown_at, confirmed_at, started_at, finished_at, progress,
       branch, commits, files_changed, lines_added, lines_deleted, patch_path, answer, cost_micro_usd, turns, duration_ms,
       website_id, website_url, website_published, files
FROM platform.tasks
WHERE id = $1;

-- name: RecentTasks :many
SELECT id, target, text, status, cancel_requested, created_at, started_at, finished_at, progress, cost_micro_usd, turns, duration_ms
FROM platform.tasks
WHERE @before::bigint = 0 OR id < @before::bigint
ORDER BY id DESC
LIMIT @max_rows;

-- name: FinishedTasks :many
SELECT id, status, char_length(answer)::integer AS report_runes, website_url, website_published, jsonb_array_length(files) AS files
FROM platform.tasks
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND finished_at > @since
ORDER BY id;

-- name: WebsiteTaskID :one
SELECT id
FROM platform.tasks
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND website_published
  AND (@website_url::text = '' OR website_url = @website_url::text)
ORDER BY id DESC
LIMIT 1;

-- name: SaveTask :execrows
UPDATE platform.tasks
SET status = @status,
    cancel_requested = @cancel_requested,
    confirmed_at = @confirmed_at,
    finished_at = @finished_at,
    progress = @progress,
    failures = @failures,
    branch = @branch,
    commits = @commits,
    files_changed = @files_changed,
    lines_added = @lines_added,
    lines_deleted = @lines_deleted,
    patch_path = @patch_path,
    answer = @answer,
    cost_micro_usd = @cost_micro_usd,
    turns = @turns,
    duration_ms = @duration_ms,
    website_id = @website_id,
    website_url = @website_url,
    website_published = @website_published,
    files = @files,
    revision = revision + 1
WHERE id = @id AND revision = @revision
  AND (sqlc.narg(read_lease_expires_at)::timestamptz IS NULL OR lease_expires_at = sqlc.narg(read_lease_expires_at));

-- name: CloseTaskMessage :exec
UPDATE platform.task_messages
SET answer = @answer, answered_at = @at::timestamptz
WHERE id = @id AND answered_at IS NULL;

-- 第二个条件不能去掉，因为 status 是参数，只写第一个条件的话 PostgreSQL 不一定用得上部分索引 tasks_unfinished。
-- name: UnfinishedTasks :many
SELECT id, revision, target, base, based_on, text, workspace_kind, workspace_id, openid, status, cancel_requested, failures,
       lease_expires_at, created_at, card_shown_at, confirmed_at, started_at, finished_at, progress,
       branch, commits, files_changed, lines_added, lines_deleted, patch_path, answer, cost_micro_usd, turns, duration_ms,
       website_id, website_url, website_published, files
FROM platform.tasks
WHERE status = @status AND status IN ('pending', 'queued', 'running')
ORDER BY id;

-- name: MarkCardShown :exec
UPDATE platform.tasks
SET card_shown_at = @at::timestamptz, revision = revision + 1
WHERE id = @id AND status = 'pending' AND card_shown_at IS NULL;

-- name: ClaimTask :execrows
UPDATE platform.tasks
SET status = @status,
    lease_id = @lease_id::text,
    runner_id = @runner_id::text,
    lease_expires_at = @lease_expires_at::timestamptz,
    started_at = @started_at::timestamptz,
    revision = revision + 1
WHERE id = (
    SELECT candidate.id
    FROM platform.tasks AS candidate
    WHERE candidate.id = @id AND candidate.revision = @revision
    FOR UPDATE SKIP LOCKED
) AND NOT EXISTS (
    SELECT 1
    FROM platform.tasks
    WHERE lease_id = @lease_id::text
);

-- name: ResumeLease :one
UPDATE platform.tasks
SET lease_expires_at = @lease_expires_at::timestamptz
WHERE lease_id = @lease_id::text AND runner_id = @runner_id::text AND status = 'running'
RETURNING id, revision, target, base, based_on, text, workspace_kind, workspace_id, openid, status, cancel_requested, failures,
          lease_expires_at, created_at, card_shown_at, confirmed_at, started_at, finished_at, progress,
          branch, commits, files_changed, lines_added, lines_deleted, patch_path, answer, cost_micro_usd, turns, duration_ms,
          website_id, website_url, website_published, files;

-- name: RenewLease :one
WITH renewed AS (
    UPDATE platform.tasks
    SET lease_expires_at = @lease_expires_at::timestamptz
    WHERE lease_id = @lease_id::text AND status = 'running'
    RETURNING id, runner_id, cancel_requested
), seen AS (
    UPDATE platform.runners
    SET last_seen_at = @now
    FROM renewed
    WHERE runners.id = renewed.runner_id
)
SELECT id, cancel_requested
FROM renewed;

-- name: InsertTaskMessage :one
INSERT INTO platform.task_messages (task_id, text, urgent, workspace_kind, workspace_id, reply_to, created_at, web_key)
VALUES (@task_id, @text, @urgent, @workspace_kind, @workspace_id, @reply_to, @created_at, @web_key)
ON CONFLICT DO NOTHING
RETURNING id;

-- name: UnansweredTaskMessages :many
SELECT id, task_id, text, urgent, workspace_kind, workspace_id, reply_to, created_at, answered_at, answer, source, web_key
FROM platform.task_messages
WHERE task_id = @task_id AND answered_at IS NULL
ORDER BY id;

-- name: RecentTaskMessages :many
SELECT id, task_id, text, urgent, workspace_kind, workspace_id, reply_to, created_at, answered_at, answer, source, web_key
FROM platform.task_messages
WHERE task_id = @task_id AND source = 'relay'
ORDER BY id DESC
LIMIT @max_rows;

-- name: AnswerTaskMessage :one
UPDATE platform.task_messages
SET answer = @answer, answered_at = @at::timestamptz
WHERE id = @id AND task_id = @task_id AND answered_at IS NULL AND source = 'relay'
RETURNING id, task_id, text, urgent, workspace_kind, workspace_id, reply_to, created_at, answered_at, answer, source, web_key;

-- name: TaskMessageExists :one
SELECT EXISTS (
    SELECT 1
    FROM platform.task_messages
    WHERE id = @id AND task_id = @task_id
);

-- name: LockTask :one
SELECT id, revision, target, base, based_on, text, workspace_kind, workspace_id, openid, status, cancel_requested, failures,
       lease_expires_at, created_at, card_shown_at, confirmed_at, started_at, finished_at, progress,
       branch, commits, files_changed, lines_added, lines_deleted, patch_path, answer, cost_micro_usd, turns, duration_ms,
       website_id, website_url, website_published, files
FROM platform.tasks
WHERE id = $1
FOR NO KEY UPDATE;

-- name: InsertTaskQuestion :one
INSERT INTO platform.task_questions (task_id, text, asked_at)
VALUES (@task_id, @text, @asked_at)
RETURNING id, task_id, text, asked_at, answer, answered_at, superseded_at;

-- name: SupersedeTaskQuestion :exec
UPDATE platform.task_questions
SET superseded_at = @at::timestamptz
WHERE id = @id AND answered_at IS NULL AND superseded_at IS NULL;

-- name: UnansweredTaskQuestion :one
SELECT id, task_id, text, asked_at, answer, answered_at, superseded_at
FROM platform.task_questions
WHERE task_id = $1 AND answered_at IS NULL AND superseded_at IS NULL;

-- name: WaitingTaskQuestions :many
SELECT id, task_id, text, asked_at, answer, answered_at, superseded_at
FROM platform.task_questions
WHERE answered_at IS NULL AND superseded_at IS NULL
  AND task_id IN (SELECT id FROM platform.tasks WHERE status = 'running')
ORDER BY task_id DESC;

-- name: TaskQuestion :one
SELECT id, task_id, text, asked_at, answer, answered_at, superseded_at
FROM platform.task_questions
WHERE id = @id AND task_id = @task_id;

-- name: SaveTaskQuestionAnswer :exec
UPDATE platform.task_questions
SET answer = @answer, answered_at = @at
WHERE id = @id;

-- name: InsertTaskAnswerMessage :exec
INSERT INTO platform.task_messages (task_id, text, urgent, workspace_kind, workspace_id, created_at, source)
VALUES (@task_id, @text, false, @workspace_kind, @workspace_id, @created_at, @source);

-- name: UpsertRunner :exec
INSERT INTO platform.runners (id, version, repos, last_seen_at)
VALUES (@id, @version, @repos, @last_seen_at)
ON CONFLICT (id) DO UPDATE
SET version = EXCLUDED.version, repos = EXCLUDED.repos, last_seen_at = EXCLUDED.last_seen_at;

-- name: ListRunners :many
SELECT *
FROM platform.runners
ORDER BY last_seen_at DESC
LIMIT 20;
