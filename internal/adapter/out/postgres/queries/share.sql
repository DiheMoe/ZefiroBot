-- name: SaveSharedDocument :exec
INSERT INTO platform.shared_documents (token, title, markdown, created_at, expires_at)
VALUES (@token, @title, @markdown, @created_at, @expires_at);

-- name: SharedDocument :one
SELECT title, markdown, created_at, expires_at FROM platform.shared_documents
WHERE token = @token;
