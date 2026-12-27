-- name: DeleteExpiredOnceClaims :exec
DELETE FROM platform.once_claims WHERE expires_at <= now();

-- name: DeleteOldHourlyAsks :exec
DELETE FROM platform.agent_hourly_asks WHERE hour < now() - interval '2 hours';

-- name: DeleteExpiredWebAttempts :exec
DELETE FROM platform.web_attempts WHERE expires_at <= now();

-- name: DeleteExpiredPasswordResets :exec
DELETE FROM platform.web_password_resets WHERE expires_at <= now();

-- name: DeleteExpiredSharedDocuments :exec
DELETE FROM platform.shared_documents WHERE expires_at <= now();

-- name: DeleteExpiredBotStore :exec
DELETE FROM platform.bot_store WHERE expires_at <= now();

-- name: DeleteOldChat :exec
DELETE FROM platform.agent_chat WHERE received_at < now() - @time_window::interval;

-- name: DeleteExpiredWebsites :exec
DELETE FROM platform.websites WHERE expires_at <= now();
