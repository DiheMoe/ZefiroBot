-- name: ListPluginKeys :many
SELECT id, api_key, api_key_last4, remark, refused_at
FROM platform.plugin_keys
WHERE plugin = @plugin
ORDER BY created_at, id;

-- name: AddPluginKey :exec
INSERT INTO platform.plugin_keys (plugin, api_key, api_key_last4, remark)
VALUES (@plugin, @api_key, @api_key_last4, @remark);

-- name: ReplacePluginKey :execrows
UPDATE platform.plugin_keys
SET id = DEFAULT,
    api_key = @api_key,
    api_key_last4 = @api_key_last4,
    remark = @remark,
    refused_at = NULL
WHERE plugin = @plugin AND id = @id;

-- name: SetPluginKeyRemark :execrows
UPDATE platform.plugin_keys
SET remark = @remark
WHERE plugin = @plugin AND id = @id;

-- name: DeletePluginKey :execrows
DELETE FROM platform.plugin_keys
WHERE plugin = @plugin AND id = @id;

-- name: SetPluginKeyRefused :exec
UPDATE platform.plugin_keys
SET refused_at = @refused_at
WHERE plugin = @plugin AND id = @id;
