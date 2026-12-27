-- name: FindWebAccount :one
SELECT openid, account_name, password_hash, must_change_password, password_generated_at FROM platform.web_accounts
WHERE openid = @login OR account_key = @name_key
ORDER BY openid = @login DESC
LIMIT 1;

-- name: SetAccountName :execrows
UPDATE platform.web_accounts
SET account_name = sqlc.narg(account_name), account_key = sqlc.narg(account_key), updated_at = @at
WHERE openid = @openid;

-- name: LockWebPasswordHash :one
SELECT password_hash FROM platform.web_accounts WHERE openid = @openid FOR SHARE;

-- name: LockWebPasswordHashForUpdate :one
SELECT password_hash FROM platform.web_accounts WHERE openid = @openid FOR UPDATE;

-- name: LockWebSession :one
SELECT id FROM platform.web_sessions WHERE id = @id AND openid = @openid FOR SHARE;

-- name: SaveWebPassword :one
INSERT INTO platform.web_accounts (openid, password_hash, must_change_password, password_generated_at, created_at, updated_at)
VALUES (@openid, @password_hash, @must_change_password, sqlc.narg(generated_at), @at, @at)
ON CONFLICT (openid) DO UPDATE
SET password_hash = EXCLUDED.password_hash, must_change_password = EXCLUDED.must_change_password, password_generated_at = EXCLUDED.password_generated_at, updated_at = EXCLUDED.updated_at
RETURNING account_name;

-- name: CreateWebSession :exec
INSERT INTO platform.web_sessions (token_hash, openid, user_agent, created_at, last_used_at)
VALUES (@token_hash, @openid, @user_agent, @created_at, @created_at);

-- name: DeleteOldestWebSessions :exec
DELETE FROM platform.web_sessions
WHERE openid = @openid::text AND id NOT IN (
    SELECT id FROM platform.web_sessions
    WHERE openid = @openid::text
    ORDER BY last_used_at DESC, id DESC
    LIMIT sqlc.arg(keep)::int
);

-- name: DeleteStaleWebSessions :exec
-- 要跳过别人锁着的行，这样这条语句不等行锁，不会和别人互相等待而死锁，跳过的行由下一次登录删掉。
DELETE FROM platform.web_sessions WHERE id IN (
    SELECT id FROM platform.web_sessions WHERE last_used_at <= @stale_before::timestamptz
    FOR UPDATE SKIP LOCKED
);

-- name: WebSessionByToken :one
SELECT s.id, s.openid, s.user_agent, s.created_at, s.last_used_at, a.must_change_password
FROM platform.web_sessions AS s
JOIN platform.web_accounts AS a USING (openid)
WHERE s.token_hash = @token_hash AND s.last_used_at > @stale_before;

-- name: TouchWebSession :exec
UPDATE platform.web_sessions SET last_used_at = @at WHERE id = @id;

-- name: WebSessions :many
SELECT id, openid, user_agent, created_at, last_used_at
FROM platform.web_sessions
WHERE openid = @openid AND last_used_at > @stale_before
ORDER BY last_used_at DESC, id DESC;

-- name: DeleteWebSession :execrows
DELETE FROM platform.web_sessions WHERE id = @id AND openid = @openid;

-- name: DeleteOtherWebSessions :exec
DELETE FROM platform.web_sessions WHERE openid = @openid AND id <> @keep;

-- name: DeleteAllWebSessions :exec
DELETE FROM platform.web_sessions WHERE openid = @openid;

-- name: TakeAttempt :one
INSERT INTO platform.web_attempts (key, attempts, expires_at)
VALUES (@key, 1, now() + @time_window::interval)
ON CONFLICT (key) DO UPDATE SET
    attempts   = CASE WHEN platform.web_attempts.expires_at <= now() THEN 1 ELSE platform.web_attempts.attempts + 1 END,
    expires_at = CASE WHEN platform.web_attempts.expires_at <= now() OR platform.web_attempts.attempts = 0 THEN EXCLUDED.expires_at ELSE platform.web_attempts.expires_at END
WHERE platform.web_attempts.expires_at <= now() OR platform.web_attempts.attempts < @max_attempts::bigint
RETURNING attempts;

-- name: ReturnAttempt :exec
UPDATE platform.web_attempts SET attempts = attempts - 1
WHERE key = @key AND expires_at > now() AND attempts > 0;

-- name: ExtendAttemptWindow :exec
UPDATE platform.web_attempts SET expires_at = now() + @time_window::interval
WHERE key = @key AND expires_at > now();

-- name: SavePasswordReset :exec
INSERT INTO platform.web_password_resets (token, openid, password_hash, code, expires_at)
VALUES (@token, @openid, @password_hash, @code, now() + @ttl::interval);

-- name: PasswordResetCode :one
SELECT code FROM platform.web_password_resets
WHERE token = @token AND openid = @openid AND expires_at > now();

-- name: TakePasswordReset :one
DELETE FROM platform.web_password_resets
WHERE token = @token AND openid = @openid AND code = @code AND expires_at > now()
RETURNING password_hash;
