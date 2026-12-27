-- name: ClaimOnce :execrows
INSERT INTO platform.once_claims (key, expires_at)
VALUES (@key, @expires_at)
ON CONFLICT (key) DO UPDATE SET expires_at = EXCLUDED.expires_at
WHERE platform.once_claims.expires_at <= now();
