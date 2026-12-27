-- name: LockPairs :exec
-- 两个副本同时设问答时，各自数到的条数都可能没到上限，所以数之前挡住别的写入，直到事务结束。
LOCK TABLE qa.pairs IN SHARE ROW EXCLUSIVE MODE;

-- name: Usage :one
SELECT count(DISTINCT p.id) FILTER (WHERE p.workspace_kind = @workspace_kind AND p.workspace_id = @workspace_id)::integer AS pairs,
    coalesce(sum(octet_length(i.data)), 0)::bigint AS image_bytes
FROM qa.pairs p LEFT JOIN qa.images i ON i.pair_id = p.id
WHERE p.openid = @openid
    AND (p.openid <> '' OR p.workspace_kind = @workspace_kind AND p.workspace_id = @workspace_id)
    AND NOT (p.workspace_kind = @workspace_kind AND p.workspace_id = @workspace_id AND p.question_key = @question_key);

-- name: UpsertPair :one
INSERT INTO qa.pairs (workspace_kind, workspace_id, openid, question, question_key, answer)
VALUES (@workspace_kind, @workspace_id, @openid, @question, @question_key, @answer)
ON CONFLICT (workspace_kind, workspace_id, openid, question_key)
DO UPDATE SET question = EXCLUDED.question, answer = EXCLUDED.answer
RETURNING id;

-- name: DeleteImages :exec
DELETE FROM qa.images WHERE pair_id = @pair_id;

-- name: AddImage :exec
INSERT INTO qa.images (pair_id, position, content_type, data)
VALUES (@pair_id, @position, @content_type, @data);

-- name: Find :many
SELECT p.question, p.answer, i.content_type, i.data
FROM (
    SELECT id, question, answer FROM qa.pairs
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND question_key = @question_key
        AND (openid = @asker_id OR openid = '')
    ORDER BY openid = ''
    LIMIT 1
) p
LEFT JOIN qa.images i ON i.pair_id = p.id
ORDER BY i.position;

-- name: Has :one
SELECT EXISTS (
    SELECT 1 FROM qa.pairs
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND openid = @openid AND question_key = @question_key
);

-- name: DeletePair :execrows
DELETE FROM qa.pairs
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND openid = @openid AND question_key = @question_key;

-- name: Questions :many
SELECT question FROM qa.pairs
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND openid = @openid
ORDER BY id;

-- name: CountInWorkspace :one
SELECT count(*)::integer FROM qa.pairs
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id;

-- name: DeleteInWorkspace :execrows
DELETE FROM qa.pairs
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id;
