-- name: CreateLottery :execrows
INSERT INTO lottery.lotteries (workspace_kind, workspace_id, prize, places, seed)
VALUES (@workspace_kind, @workspace_id, NULLIF(@prize::text, ''), @places, @seed::text)
ON CONFLICT (workspace_kind, workspace_id) WHERE NOT drawn DO NOTHING;

-- name: RunningForUpdate :one
-- 要锁住抽奖再加人，否则开奖读完参加的人以后才加进来的人会被告知参加成功，却没有机会中奖。
-- 加人时也不能换成 FOR SHARE，否则同时参加的人会得到同一个号码。
SELECT id, coalesce(prize, '')::text AS prize, places, seed::text AS seed FROM lottery.lotteries
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND NOT drawn
FOR UPDATE;

-- name: Running :one
SELECT coalesce(l.prize, '')::text AS prize, l.places, l.seed::text AS seed,
    (SELECT count(*) FROM lottery.participants p WHERE p.lottery_id = l.id)::integer AS participants
FROM lottery.lotteries l
WHERE l.workspace_kind = @workspace_kind AND l.workspace_id = @workspace_id AND NOT l.drawn;

-- name: AddParticipant :execrows
INSERT INTO lottery.participants (lottery_id, openid) VALUES (@lottery_id, @openid)
ON CONFLICT DO NOTHING;

-- name: ParticipantNumber :one
SELECT count(*)::integer FROM lottery.participants p
WHERE p.lottery_id = @lottery_id
    AND p.seq <= (SELECT mine.seq FROM lottery.participants mine WHERE mine.lottery_id = @lottery_id AND mine.openid = @openid);

-- name: Participants :many
SELECT openid FROM lottery.participants WHERE lottery_id = @lottery_id ORDER BY seq;

-- name: AddWinners :exec
INSERT INTO lottery.winners (lottery_id, openid)
SELECT @lottery_id::bigint, winner
FROM unnest(@openids::text[]) AS winner;

-- name: MarkDrawn :exec
UPDATE lottery.lotteries SET drawn = true WHERE id = @id;

-- name: DeleteParticipants :exec
DELETE FROM lottery.participants WHERE lottery_id = @lottery_id;

-- name: LastWinners :many
SELECT openid FROM lottery.winners
WHERE lottery_id = (
    SELECT id FROM lottery.lotteries
    WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND drawn
    ORDER BY id DESC
    LIMIT 1
);

-- name: DeleteRunning :execrows
DELETE FROM lottery.lotteries
WHERE workspace_kind = @workspace_kind AND workspace_id = @workspace_id AND NOT drawn;
