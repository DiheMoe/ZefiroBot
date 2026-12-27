-- name: BotStoreGet :one
SELECT value FROM platform.bot_store
WHERE key = @key AND (expires_at IS NULL OR expires_at > now());

-- name: BotStoreSet :exec
INSERT INTO platform.bot_store (key, value, expires_at)
VALUES (@key, @value, now() + sqlc.narg(ttl)::interval)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, expires_at = EXCLUDED.expires_at;

-- name: BotStoreSetNX :execrows
INSERT INTO platform.bot_store (key, value, expires_at)
VALUES (@key, @value, now() + sqlc.narg(ttl)::interval)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, expires_at = EXCLUDED.expires_at
WHERE platform.bot_store.expires_at <= now();

-- name: BotStoreSwap :execrows
UPDATE platform.bot_store SET value = @new_value, expires_at = now() + sqlc.narg(ttl)::interval
WHERE key = @key AND value = @old_value AND (expires_at IS NULL OR expires_at > now());

-- name: BotStoreDeleteIf :execrows
DELETE FROM platform.bot_store
WHERE key = @key AND value = @old_value AND (expires_at IS NULL OR expires_at > now());

-- name: BotStoreDelete :exec
DELETE FROM platform.bot_store WHERE key = @key;
