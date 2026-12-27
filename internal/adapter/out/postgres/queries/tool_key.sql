-- name: ListToolKeys :many
SELECT tool, service, api_key, api_key_last4
FROM platform.tool_keys;

-- name: SaveToolKey :exec
INSERT INTO platform.tool_keys (tool, service, api_key, api_key_last4)
VALUES (@tool, @service, @api_key, @api_key_last4)
ON CONFLICT (tool) DO UPDATE
SET service = EXCLUDED.service,
    api_key = EXCLUDED.api_key,
    api_key_last4 = EXCLUDED.api_key_last4;

-- name: DeleteToolKey :execrows
DELETE FROM platform.tool_keys
WHERE tool = $1;
