-- name: SavePlayer :exec
INSERT INTO steam.players (steam_id, name, avatar)
VALUES (@steam_id, @name, @avatar)
ON CONFLICT (steam_id) DO UPDATE
SET name = EXCLUDED.name,
    avatar = EXCLUDED.avatar;

-- name: SaveSubscription :exec
INSERT INTO steam.subscriptions (group_id, steam_id, remark)
VALUES (@group_id, @steam_id, @remark)
ON CONFLICT (group_id, steam_id) DO UPDATE
SET remark = EXCLUDED.remark;

-- name: DeleteSubscription :execrows
DELETE FROM steam.subscriptions
WHERE group_id = @group_id AND steam_id = @steam_id;

-- name: DeletePlayerNobodyFollows :exec
DELETE FROM steam.players AS p
WHERE p.steam_id = @steam_id
    AND NOT EXISTS (SELECT 1 FROM steam.subscriptions AS s WHERE s.steam_id = p.steam_id);

-- name: ListPlayers :many
SELECT * FROM steam.players
ORDER BY steam_id;

-- name: GroupSubscriptions :many
SELECT s.group_id, s.remark, sqlc.embed(p)
FROM steam.subscriptions AS s
JOIN steam.players AS p USING (steam_id)
WHERE s.group_id = @group_id
ORDER BY s.created_at, s.steam_id;

-- name: Followers :many
SELECT group_id, steam_id, remark
FROM steam.subscriptions
WHERE steam_id = ANY(@steam_ids::bigint[])
ORDER BY group_id;

-- name: UpdatePlayer :exec
UPDATE steam.players
SET name = @name,
    avatar = @avatar,
    persona = @persona,
    app_id = @app_id,
    game_name = @game_name,
    game_icon = @game_icon,
    since = @since,
    left_at = @left_at
WHERE steam_id = @steam_id;

-- name: MarkChecked :exec
UPDATE steam.players
SET checked_at = @checked_at
WHERE steam_id = ANY(@steam_ids::bigint[]);
