-- name: AccessState :one
SELECT
    (d.plugin_id IS NOT NULL)::boolean AS globally_disabled,
    s.enabled AS workspace_enabled
FROM (SELECT 1) AS one
LEFT JOIN platform.disabled_plugins AS d
    ON d.plugin_id = @plugin_id
LEFT JOIN platform.workspace_plugins AS s
    ON s.workspace_kind = @workspace_kind AND s.workspace_id = @workspace_id AND s.plugin_id = @plugin_id;

-- name: WorkspaceSettings :many
SELECT plugin_id, enabled FROM platform.workspace_plugins
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id;

-- name: DisabledPlugins :many
SELECT plugin_id FROM platform.disabled_plugins;

-- name: SetWorkspacePlugin :exec
INSERT INTO platform.workspace_plugins (workspace_kind, workspace_id, plugin_id, enabled, actor_openid, updated_at)
VALUES (@workspace_kind, @workspace_id, @plugin_id, @enabled, @actor_openid, @updated_at)
ON CONFLICT (workspace_kind, workspace_id, plugin_id) DO UPDATE
SET enabled = EXCLUDED.enabled, actor_openid = EXCLUDED.actor_openid, updated_at = EXCLUDED.updated_at;

-- name: DisablePlugin :exec
INSERT INTO platform.disabled_plugins (plugin_id, actor_openid, disabled_at)
VALUES (@plugin_id, @actor_openid, @disabled_at)
ON CONFLICT (plugin_id) DO NOTHING;

-- name: EnablePlugin :exec
DELETE FROM platform.disabled_plugins WHERE plugin_id = @plugin_id;
