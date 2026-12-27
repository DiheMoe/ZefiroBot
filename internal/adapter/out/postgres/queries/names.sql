-- name: SaveMemberNickname :exec
-- NOT EXISTS 不能换成 ON CONFLICT 的 WHERE，冲突时 PostgreSQL 仍然会锁住这一行，每条群消息都成了一次写事务。
INSERT INTO platform.member_nicknames (openid, nickname, updated_at)
SELECT @openid::text, @nickname::text, @updated_at::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM platform.member_nicknames
    WHERE openid = @openid::text AND nickname = @nickname::text
)
ON CONFLICT (openid) DO UPDATE
SET nickname = EXCLUDED.nickname, updated_at = EXCLUDED.updated_at;

-- name: MemberNicknames :many
SELECT openid, nickname FROM platform.member_nicknames
WHERE openid = ANY(@openids::text[]);

-- name: SaveMemberAvatar :exec
INSERT INTO platform.member_avatars (openid, url, updated_at)
SELECT @openid::text, @url::text, @updated_at::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM platform.member_avatars
    WHERE openid = @openid::text AND url = @url::text
)
ON CONFLICT (openid) DO UPDATE
SET url = EXCLUDED.url, updated_at = EXCLUDED.updated_at;

-- name: MemberAvatars :many
SELECT openid, url FROM platform.member_avatars
WHERE openid = ANY(@openids::text[]);

-- name: SaveWorkspaceName :exec
INSERT INTO platform.workspace_names (workspace_kind, workspace_id, name, fetched_at)
VALUES (@workspace_kind, @workspace_id, @name, @fetched_at)
ON CONFLICT (workspace_kind, workspace_id) DO UPDATE
SET name = EXCLUDED.name, fetched_at = EXCLUDED.fetched_at;

-- name: WorkspaceNames :many
SELECT workspace_id, name, fetched_at FROM platform.workspace_names
WHERE workspace_kind = @workspace_kind AND workspace_id = ANY(@workspace_ids::text[]);
