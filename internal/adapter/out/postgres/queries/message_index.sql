-- name: IndexMessage :batchexec
INSERT INTO platform.agent_message_index (workspace_kind, workspace_id, seq, part, kind, openid, nickname, sent_at, text, tokens)
SELECT @workspace_kind::text, @workspace_id::text, @seq::bigint, @part::integer, @kind::text, @openid::text, @nickname::text,
       @sent_at::timestamptz, @text::text, to_tsvector('simple', @tokens::text)
WHERE NOT EXISTS (SELECT 1 FROM platform.agent_memory_optout WHERE openid = @openid::text)
ON CONFLICT DO NOTHING;

-- name: ShareMemoryLock :batchexec
SELECT pg_advisory_xact_lock_shared(74260002, hashtext(@key::text));

-- name: SearchChat :many
SELECT seq, part, kind, openid, nickname, sent_at, text
FROM platform.agent_message_index
WHERE workspace_kind = sqlc.arg(workspace_kind) AND workspace_id = sqlc.arg(workspace_id)
  AND (sqlc.arg(query)::text = '' OR tokens @@ to_tsquery('simple', sqlc.arg(query)::text))
  AND (sqlc.arg(openid)::text = '' OR openid = sqlc.arg(openid)::text)
  AND (sqlc.narg(since)::timestamptz IS NULL OR sent_at >= sqlc.narg(since)::timestamptz)
  AND (sqlc.narg(until)::timestamptz IS NULL OR sent_at < sqlc.narg(until)::timestamptz)
-- ts_rank_cd 的第三个参数 1 按文字长度的对数归一化，Agent 的长回答不会只因为命中的次数多就排在前面。
ORDER BY ts_rank_cd(tokens, to_tsquery('simple', sqlc.arg(query)::text), 1)::float8
             * power(0.5, GREATEST(extract(epoch FROM (sqlc.arg(now)::timestamptz - sent_at))::float8, 0) / sqlc.arg(half_life)::float8) DESC,
         seq DESC, part DESC
LIMIT sqlc.arg(hits);
