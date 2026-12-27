-- name: SaveWorkspaceMember :exec
-- NOT EXISTS 不能换成 ON CONFLICT 的 WHERE，理由和 SaveMemberNickname 一样。
INSERT INTO platform.workspace_members (workspace_kind, workspace_id, openid, role, last_seen_at)
SELECT @workspace_kind::text, @workspace_id::text, @openid::text, @role::text, @seen_at::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM platform.workspace_members
    WHERE workspace_kind = @workspace_kind::text AND workspace_id = @workspace_id::text AND openid = @openid::text
        AND role = @role::text AND last_seen_at > @unchanged_since::timestamptz
)
ON CONFLICT (workspace_kind, workspace_id, openid) DO UPDATE
SET role = EXCLUDED.role, last_seen_at = EXCLUDED.last_seen_at;

-- name: WorkspaceMember :one
SELECT role, last_seen_at FROM platform.workspace_members
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND openid = @openid;

-- name: MemberWorkspaces :many
SELECT workspace_kind, workspace_id, role, last_seen_at FROM platform.workspace_members
WHERE openid = @openid AND last_seen_at > @since
ORDER BY last_seen_at DESC;

-- name: ActiveWorkspaces :many
SELECT workspace_id FROM platform.workspace_members
WHERE workspace_kind = @workspace_kind AND last_seen_at > @since
GROUP BY workspace_id
ORDER BY max(last_seen_at) DESC, workspace_id;

-- name: People :many
SELECT people.id::text AS id,
    count(members.openid) AS group_count,
    max(members.last_seen_at) AS last_seen_at,
    COALESCE(max(names.nickname), '')::text AS nickname,
    bool_or(accounts.openid IS NOT NULL)::boolean AS has_account,
    bool_or(banned.openid IS NOT NULL)::boolean AS banned
FROM (
    SELECT openid AS id FROM platform.workspace_members
    UNION
    SELECT openid FROM platform.web_accounts
    UNION
    SELECT openid FROM platform.banned_users
) AS people
LEFT JOIN platform.workspace_members AS members ON members.openid = people.id
LEFT JOIN platform.member_nicknames AS names ON names.openid = people.id
LEFT JOIN platform.web_accounts AS accounts ON accounts.openid = people.id
LEFT JOIN platform.banned_users AS banned ON banned.openid = people.id
WHERE @search::text = '' OR strpos(lower(people.id), lower(@search::text)) > 0 OR strpos(lower(names.nickname), lower(@search::text)) > 0
GROUP BY people.id
ORDER BY max(members.last_seen_at) DESC NULLS LAST, people.id
LIMIT @max_rows OFFSET @skip;

-- name: Person :one
SELECT count(*) AS group_count,
    max(last_seen_at) AS last_seen_at,
    COALESCE((SELECT nickname FROM platform.member_nicknames WHERE member_nicknames.openid = @id::text), '')::text AS nickname,
    EXISTS (SELECT 1 FROM platform.web_accounts WHERE openid = @id::text) AS has_account,
    EXISTS (SELECT 1 FROM platform.banned_users WHERE openid = @id::text) AS banned
FROM platform.workspace_members
WHERE openid = @id::text;

-- name: GroupPeople :many
SELECT members.openid, COALESCE(names.nickname, '')::text AS nickname, members.role, members.last_seen_at
FROM platform.workspace_members AS members
LEFT JOIN platform.member_nicknames AS names ON names.openid = members.openid
WHERE members.workspace_kind = @workspace_kind AND members.workspace_id = @workspace_id
    AND (strpos(lower(members.openid), lower(@search::text)) > 0 OR strpos(lower(names.nickname), lower(@search::text)) > 0)
ORDER BY members.last_seen_at DESC, members.openid
LIMIT @max_rows;

-- name: Banned :one
SELECT EXISTS (SELECT 1 FROM platform.banned_users WHERE openid = @openid) AS banned;

-- name: BanUser :exec
INSERT INTO platform.banned_users (openid, actor_openid, banned_at)
VALUES (@openid, @actor_openid, @banned_at)
ON CONFLICT DO NOTHING;

-- name: UnbanUser :exec
DELETE FROM platform.banned_users WHERE openid = @openid;
