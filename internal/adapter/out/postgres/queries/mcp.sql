-- name: ListMCPServers :many
SELECT
    s.id, s.name, s.description, s.url, s.headers, s.enabled, s.super_user_only, s.allow_http,
    s.skipped_tools, s.first_skipped_tool, s.refreshed_at, s.refresh_error, s.refresh_failed_at,
    COALESCE(array_agg(t.name ORDER BY t.name) FILTER (WHERE t.name IS NOT NULL), '{}')::text[] AS tools
FROM platform.mcp_servers AS s
LEFT JOIN platform.mcp_tools AS t ON t.server_id = s.id
GROUP BY s.id
ORDER BY s.name;

-- name: MCPServerExists :one
SELECT EXISTS (SELECT 1 FROM platform.mcp_servers WHERE name = @name);

-- name: InsertMCPServer :one
INSERT INTO platform.mcp_servers (name, description, url, headers, enabled, super_user_only, allow_http, created_at, updated_at)
VALUES (@name, @description, @url, @headers, @enabled, @super_user_only, @allow_http, @at, @at)
ON CONFLICT (name) DO NOTHING
RETURNING id;

-- name: UpdateMCPServer :execrows
UPDATE platform.mcp_servers
SET description = @description, url = @url, headers = @headers,
    super_user_only = @super_user_only, allow_http = @allow_http, updated_at = @at
WHERE name = @name;

-- name: SetMCPServerEnabled :execrows
UPDATE platform.mcp_servers SET enabled = @enabled WHERE name = @name;

-- name: DeleteMCPServer :execrows
DELETE FROM platform.mcp_servers WHERE name = @name;

-- name: ListMCPTools :many
SELECT name, definition
FROM platform.mcp_tools
WHERE server_id = @server_id
ORDER BY name;

-- name: RecordMCPRefresh :execrows
UPDATE platform.mcp_servers
SET skipped_tools = @skipped_tools, first_skipped_tool = @first_skipped_tool,
    refreshed_at = @refreshed_at, refresh_error = '', refresh_failed_at = NULL
WHERE id = @id;

-- name: RecordMCPRefreshFailure :exec
UPDATE platform.mcp_servers
SET refresh_error = @refresh_error, refresh_failed_at = @refresh_failed_at
WHERE id = @id;

-- name: DeleteMCPTools :exec
DELETE FROM platform.mcp_tools WHERE server_id = @server_id;

-- name: InsertMCPTools :exec
INSERT INTO platform.mcp_tools (server_id, name, definition)
SELECT @server_id, unnest(@names::text[]), unnest(@definitions::text[]);
