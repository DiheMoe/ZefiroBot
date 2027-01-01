-- name: ListProviders :many
SELECT id, name, protocol, base_url, api_key, api_key_last4
FROM platform.llm_providers
ORDER BY name;

-- name: ProviderByID :one
SELECT id, name, protocol, base_url, api_key, api_key_last4
FROM platform.llm_providers
WHERE id = $1;

-- name: ProviderByName :one
SELECT id, name, protocol, base_url, api_key, api_key_last4
FROM platform.llm_providers
WHERE name = $1;

-- name: InsertProvider :execrows
INSERT INTO platform.llm_providers (name, protocol, base_url, api_key, api_key_last4, created_at, updated_at)
VALUES (@name, @protocol, @base_url, @api_key, @api_key_last4, @at, @at)
ON CONFLICT (name) DO NOTHING;

-- name: UpdateProvider :execrows
UPDATE platform.llm_providers
SET base_url = COALESCE(sqlc.narg('base_url'), base_url), api_key = @api_key, api_key_last4 = @api_key_last4, updated_at = @at
WHERE name = @name;

-- name: DeleteProvider :execrows
DELETE FROM platform.llm_providers
WHERE name = $1;

-- name: GetManualPrice :one
SELECT input, output, cache_read, cache_write, cache_write_1h
FROM platform.llm_prices
WHERE provider_id = $1 AND model = $2;

-- name: ListManualPrices :many
SELECT p.name AS provider, m.model, m.input, m.output, m.cache_read, m.cache_write, m.cache_write_1h
FROM platform.llm_prices AS m
JOIN platform.llm_providers AS p ON p.id = m.provider_id
ORDER BY p.name, m.model;

-- name: SaveManualPrice :exec
INSERT INTO platform.llm_prices (provider_id, model, input, output, cache_read, cache_write, cache_write_1h, updated_at)
VALUES (@provider_id, @model, @input, @output, @cache_read, @cache_write, @cache_write_1h, @updated_at)
ON CONFLICT (provider_id, model) DO UPDATE
SET input = EXCLUDED.input,
    output = EXCLUDED.output,
    cache_read = EXCLUDED.cache_read,
    cache_write = EXCLUDED.cache_write,
    cache_write_1h = EXCLUDED.cache_write_1h,
    updated_at = EXCLUDED.updated_at;

-- name: DeleteManualPrice :execrows
DELETE FROM platform.llm_prices
WHERE provider_id = $1 AND model = $2;

-- name: GetCatalogModel :one
SELECT input, output, cache_read, cache_write, cache_write_1h, tiers, context_window, image_input
FROM platform.llm_catalog
WHERE protocol = $1 AND model = $2;

-- name: CatalogFetchedAt :one
SELECT fetched_at
FROM platform.llm_catalog
ORDER BY fetched_at DESC
LIMIT 1;

-- name: LockCatalog :exec
LOCK TABLE platform.llm_catalog IN EXCLUSIVE MODE;

-- name: ClearCatalog :exec
DELETE FROM platform.llm_catalog;

-- name: InsertCatalogModel :exec
INSERT INTO platform.llm_catalog (protocol, model, input, output, cache_read, cache_write, cache_write_1h, tiers, context_window, image_input, fetched_at)
VALUES (@protocol, @model, @input, @output, @cache_read, @cache_write, @cache_write_1h, @tiers, @context_window, @image_input, @fetched_at);

-- name: GetSettings :one
SELECT provider_id, model, model_context_window, model_max_output, model_efforts, model_verified,
       compaction_provider_id, compaction_model, compaction_context_window, compaction_max_output, compaction_efforts, compaction_verified,
       fallback_provider_id, fallback_model, fallback_context_window, fallback_max_output, fallback_efforts, fallback_verified,
       effort, persona_id, budget_tokens, keep_tokens, personal_budget_micro_usd, global_budget_micro_usd, memory_digest, image_provider_id, image_model
FROM platform.agent_settings;

-- name: LockSettings :one
-- 不能换成 FOR UPDATE，否则删除服务商时的外键检查要等这把锁，把某个用途改成服务商 X 的修改会和删除 X 死锁。
SELECT provider_id, model, model_context_window, model_max_output, model_efforts, model_verified,
       compaction_provider_id, compaction_model, compaction_context_window, compaction_max_output, compaction_efforts, compaction_verified,
       fallback_provider_id, fallback_model, fallback_context_window, fallback_max_output, fallback_efforts, fallback_verified,
       effort, persona_id, budget_tokens, keep_tokens, personal_budget_micro_usd, global_budget_micro_usd, memory_digest, image_provider_id, image_model
FROM platform.agent_settings
FOR NO KEY UPDATE;

-- name: SaveSettings :exec
UPDATE platform.agent_settings
SET provider_id = @provider_id,
    model = @model,
    model_context_window = @model_context_window,
    model_max_output = @model_max_output,
    model_efforts = @model_efforts,
    model_verified = @model_verified,
    compaction_provider_id = @compaction_provider_id,
    compaction_model = @compaction_model,
    compaction_context_window = @compaction_context_window,
    compaction_max_output = @compaction_max_output,
    compaction_efforts = @compaction_efforts,
    compaction_verified = @compaction_verified,
    fallback_provider_id = @fallback_provider_id,
    fallback_model = @fallback_model,
    fallback_context_window = @fallback_context_window,
    fallback_max_output = @fallback_max_output,
    fallback_efforts = @fallback_efforts,
    fallback_verified = @fallback_verified,
    effort = @effort,
    persona_id = @persona_id,
    budget_tokens = @budget_tokens,
    keep_tokens = @keep_tokens,
    personal_budget_micro_usd = @personal_budget_micro_usd,
    global_budget_micro_usd = @global_budget_micro_usd,
    memory_digest = @memory_digest,
    image_provider_id = @image_provider_id,
    image_model = @image_model;

-- name: GetPersona :one
SELECT text
FROM platform.agent_personas
WHERE id = $1;

-- name: InsertPersona :one
INSERT INTO platform.agent_personas (text, created_at)
VALUES (@text, @created_at)
RETURNING id;

-- name: SegmentEntries :many
WITH last_start AS (
    SELECT seq, first_kept_seq
    FROM platform.agent_entries
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND kind = 'start'
    ORDER BY seq DESC
    LIMIT 1
)
SELECT e.seq, e.kind, e.created_at, e.persona_id, e.summary, e.first_kept_seq, e.pruned_before_seq, e.messages,
       e.protocol, e.provider_id, e.model, e.effort, e.raw, e.text, e.stop_reason,
       e.uses, e.fingerprint, e.results, e.recalls, e.forgotten, e.skills, e.task_updates
FROM platform.agent_entries AS e, last_start AS s
WHERE e.workspace_kind = @workspace_kind AND e.workspace_id = @workspace_id
  AND e.seq >= COALESCE(s.first_kept_seq, s.seq)
ORDER BY e.seq;

-- name: InsertEntry :exec
INSERT INTO platform.agent_entries (
    workspace_kind, workspace_id, seq, kind, created_at, persona_id, summary, first_kept_seq, pruned_before_seq,
    messages, protocol, provider_id, model, effort, raw, text, stop_reason, uses, fingerprint, results, recalls, forgotten, skills, task_updates
) VALUES (
    @workspace_kind, @workspace_id, @seq, @kind, @created_at, @persona_id, @summary, @first_kept_seq, @pruned_before_seq,
    @messages, @protocol, @provider_id, @model, @effort, @raw, @text, @stop_reason, @uses, @fingerprint, @results, @recalls, @forgotten, @skills, @task_updates
);

-- name: QueueLen :one
SELECT count(*)
FROM platform.agent_queue
WHERE workspace_kind = $1 AND workspace_id = $2;

-- name: Enqueue :exec
INSERT INTO platform.agent_queue (workspace_kind, workspace_id, openid, nickname, text, voices, images, quote, reply_to, received_at, super_user, role)
VALUES (@workspace_kind, @workspace_id, @openid, @nickname, @text, @voices, @images, @quote, @reply_to, @received_at, @super_user, @role)
ON CONFLICT DO NOTHING;

-- name: Queue :many
SELECT id, openid, nickname, text, voices, images, quote, reply_to, received_at, super_user, role
FROM platform.agent_queue
WHERE workspace_kind = $1 AND workspace_id = $2
ORDER BY id;

-- name: DeleteQueued :execrows
DELETE FROM platform.agent_queue
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND id = ANY(@ids::bigint[]);

-- name: InsertChat :exec
INSERT INTO platform.agent_chat (workspace_kind, workspace_id, openid, nickname, text, voices, images, quote, received_at, super_user)
VALUES (@workspace_kind, @workspace_id, @openid, @nickname, @text, @voices, @images, @quote, @received_at, @super_user);

-- name: TrimChat :exec
DELETE FROM platform.agent_chat AS c
WHERE c.workspace_kind = @workspace_kind AND c.workspace_id = @workspace_id
  AND c.id <= (
      SELECT k.id FROM platform.agent_chat AS k
      WHERE k.workspace_kind = @workspace_kind AND k.workspace_id = @workspace_id
      ORDER BY k.id DESC
      OFFSET @keep::integer
      LIMIT 1
  );

-- name: Chat :many
SELECT id, openid, nickname, text, voices, images, quote, received_at, super_user
FROM (
    SELECT id, openid, nickname, text, voices, images, quote, received_at, super_user
    FROM platform.agent_chat
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id
    ORDER BY id DESC
    LIMIT @keep::integer
) AS newest
ORDER BY id;

-- name: DeleteChat :exec
DELETE FROM platform.agent_chat
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND id = ANY(@ids::bigint[]);

-- name: LockRun :one
-- 不能用普通的 SELECT 或者 FOR KEY SHARE，它们不和接手的 UPDATE 互相等待，旧持有者的写入会落在接手之后。
SELECT turn_seq FROM platform.agent_runs
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text
FOR NO KEY UPDATE;

-- name: RecordUnfinishedTurn :exec
UPDATE platform.agent_runs
SET turn_seq = @seq::bigint, resumes = 0, stop = NULL, task_id = NULL, answering = false, openids = '{}'
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text;

-- name: UnfinishedTurn :one
SELECT turn_seq::bigint AS seq, resumes, stop, task_id
FROM platform.agent_runs
WHERE workspace_kind = $1 AND workspace_id = $2 AND turn_seq IS NOT NULL;

-- name: ResumeTurn :execrows
UPDATE platform.agent_runs
SET resumes = resumes + 1
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text AND turn_seq = @seq::bigint;

-- name: SetTurnTask :execrows
UPDATE platform.agent_runs
SET task_id = @task_id
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text AND turn_seq = @seq::bigint;

-- name: FinishTurn :execrows
UPDATE platform.agent_runs
SET turn_seq = NULL, resumes = 0, stop = NULL, task_id = NULL, answering = false, openids = '{}'
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text AND turn_seq = @seq::bigint;

-- name: WaitingWorkspaces :many
SELECT w.workspace_kind, w.workspace_id
FROM (
    SELECT workspace_kind, workspace_id FROM platform.agent_queue
    UNION
    SELECT workspace_kind, workspace_id FROM platform.agent_runs WHERE turn_seq IS NOT NULL
) AS w
LEFT JOIN platform.agent_runs AS r USING (workspace_kind, workspace_id)
WHERE r.owner IS NULL OR r.lease_until <= now();

-- name: AcquireRun :execrows
INSERT INTO platform.agent_runs (workspace_kind, workspace_id, owner, lease_until, openids)
VALUES (@workspace_kind, @workspace_id, @owner::text, now() + @ttl::interval, '{}')
ON CONFLICT (workspace_kind, workspace_id) DO UPDATE
SET owner = EXCLUDED.owner, lease_until = EXCLUDED.lease_until, answering = false
WHERE platform.agent_runs.owner IS NULL OR platform.agent_runs.lease_until <= now();

-- name: RenewRun :execrows
UPDATE platform.agent_runs
SET lease_until = now() + @ttl::interval
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text;

-- name: ReleaseRun :exec
UPDATE platform.agent_runs
SET owner = NULL, lease_until = NULL, answering = false
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text;

-- name: StartAnswering :execrows
UPDATE platform.agent_runs
SET answering = true, openids = COALESCE(@openids::text[], '{}')
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text AND turn_seq = @seq::bigint;

-- name: StopAnswering :one
UPDATE platform.agent_runs
SET answering = false
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND owner = @owner::text AND turn_seq = @seq::bigint
RETURNING stop;

-- name: RunningTurn :one
SELECT owner::text AS owner, turn_seq::bigint AS seq, openids
FROM platform.agent_runs
WHERE workspace_kind = $1 AND workspace_id = $2 AND answering AND lease_until > now();

-- name: RequestStop :execrows
UPDATE platform.agent_runs
SET stop = CASE WHEN stop = 'reset' THEN stop ELSE @stop::text END
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id
  AND owner = @owner::text AND turn_seq = @seq::bigint AND answering AND lease_until > now();

-- name: StopRequested :one
SELECT EXISTS (
    SELECT 1 FROM platform.agent_runs
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id
      AND owner = @owner::text AND turn_seq = @seq::bigint AND stop IS NOT NULL
);

-- name: InsertUsage :exec
INSERT INTO platform.agent_usage (
    workspace_kind, workspace_id, openid, provider_id, protocol, model, purpose,
    input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
    usage_incomplete, cost_micro_usd, started_at
) VALUES (
    @workspace_kind, @workspace_id, @openid, @provider_id, @protocol, @model, @purpose,
    @input_tokens, @output_tokens, @cache_read_tokens, @cache_write_tokens, @cache_write_1h_tokens,
    @usage_incomplete, @cost_micro_usd, @started_at
);

-- name: UnpricedModels :many
SELECT DISTINCT provider_id, protocol, model
FROM platform.agent_usage
WHERE cost_micro_usd IS NULL;

-- name: UnpricedCalls :many
SELECT id, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens
FROM platform.agent_usage
WHERE cost_micro_usd IS NULL AND provider_id = @provider_id AND protocol = @protocol AND model = @model
ORDER BY id;

-- name: FillCost :batchmany
UPDATE platform.agent_usage
SET cost_micro_usd = @cost_micro_usd::bigint
WHERE id = @id AND cost_micro_usd IS NULL
RETURNING id;

-- name: UsageByModel :many
SELECT model,
       count(*) AS requests,
       sum(input_tokens)::bigint AS input_tokens,
       sum(output_tokens)::bigint AS output_tokens,
       sum(cache_read_tokens)::bigint AS cache_read_tokens,
       sum(cache_write_tokens)::bigint AS cache_write_tokens,
       sum(cache_write_1h_tokens)::bigint AS cache_write_1h_tokens,
       COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd,
       count(*) FILTER (WHERE cost_micro_usd IS NULL) AS unpriced,
       count(*) FILTER (WHERE usage_incomplete) AS incomplete
FROM platform.agent_usage
WHERE started_at >= @since AND started_at < @until
GROUP BY model
ORDER BY cost_micro_usd DESC, model;

-- name: SpendByRequester :many
SELECT openid,
       (workspace_kind = 'private')::boolean AS private,
       count(*) AS requests,
       count(*) FILTER (WHERE cost_micro_usd IS NULL) AS unpriced,
       COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd
FROM platform.agent_usage
WHERE started_at >= @since AND started_at < @until
GROUP BY openid, private
ORDER BY cost_micro_usd DESC, openid, private;

-- name: SpendByWorkspace :many
SELECT workspace_kind, workspace_id,
       count(*) AS requests,
       count(*) FILTER (WHERE cost_micro_usd IS NULL) AS unpriced,
       COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd
FROM platform.agent_usage
WHERE started_at >= @since AND started_at < @until
GROUP BY workspace_kind, workspace_id
ORDER BY cost_micro_usd DESC, workspace_kind, workspace_id;

-- name: SpendByPeriod :many
SELECT width_bucket(started_at, @starts::timestamptz[])::int AS period,
       count(*) AS requests,
       count(*) FILTER (WHERE cost_micro_usd IS NULL) AS unpriced,
       COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd
FROM platform.agent_usage
WHERE started_at >= (@starts::timestamptz[])[1] AND started_at < @until
GROUP BY period
ORDER BY period;

-- name: Spent :one
SELECT COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd
FROM platform.agent_usage
WHERE started_at >= $1;

-- name: SpentBy :one
SELECT COALESCE(sum(cost_micro_usd), 0)::bigint AS cost_micro_usd
FROM platform.agent_usage
WHERE started_at >= $1 AND openid = $2;

-- name: CountCalls :one
SELECT count(*)
FROM platform.agent_usage
WHERE started_at >= $1 AND openid = $2 AND purpose = $3 AND model = $4;

-- name: RecordAsk :one
INSERT INTO platform.agent_hourly_asks (openid, hour, asks)
VALUES (@openid, @hour, 1)
ON CONFLICT (openid, hour) DO UPDATE SET asks = platform.agent_hourly_asks.asks + 1
RETURNING asks;
