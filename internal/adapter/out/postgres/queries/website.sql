-- name: SaveWebsite :exec
INSERT INTO platform.websites (url, service, site_id, workspace_kind, workspace_id, expires_at)
VALUES (@url, @service, @site_id, @workspace_kind, @workspace_id, @expires_at)
ON CONFLICT (url) DO UPDATE SET expires_at = excluded.expires_at;

-- name: WebsiteID :one
SELECT site_id FROM platform.websites
WHERE url = @url AND service = @service AND workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND expires_at > now();
