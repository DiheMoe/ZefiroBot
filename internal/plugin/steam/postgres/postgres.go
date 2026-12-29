package postgres

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Subscriptions struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func New(pool *pgxpool.Pool) *Subscriptions {
	return &Subscriptions{pool: pool, q: query.New(pool)}
}

func (s *Subscriptions) Subscribe(ctx context.Context, group, remark string, p steam.Profile) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.SavePlayer(ctx, query.SavePlayerParams{SteamID: p.ID, Name: p.Name, Avatar: p.Avatar}); err != nil {
			return err
		}
		return q.SaveSubscription(ctx, query.SaveSubscriptionParams{GroupID: group, SteamID: p.ID, Remark: remark})
	})
	if err != nil {
		return fmt.Errorf("保存 Steam 订阅：%w", err)
	}
	return nil
}

func (s *Subscriptions) Unsubscribe(ctx context.Context, group string, id int64) (bool, error) {
	var n int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if n, err = q.DeleteSubscription(ctx, query.DeleteSubscriptionParams{GroupID: group, SteamID: id}); err != nil {
			return err
		}
		return q.DeletePlayerNobodyFollows(ctx, id)
	})
	if err != nil {
		return false, fmt.Errorf("删除 Steam 订阅：%w", err)
	}
	return n > 0, nil
}

func (s *Subscriptions) InGroup(ctx context.Context, group string) ([]steam.Subscription, error) {
	rows, err := s.q.GroupSubscriptions(ctx, group)
	if err != nil {
		return nil, fmt.Errorf("读取群里的 Steam 订阅：%w", err)
	}
	subs := make([]steam.Subscription, len(rows))
	for i, row := range rows {
		subs[i] = steam.Subscription{Remark: row.Remark, Player: fromRow(row.SteamPlayer)}
	}
	return subs, nil
}

func (s *Subscriptions) Players(ctx context.Context) ([]steam.Player, error) {
	rows, err := s.q.ListPlayers(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取订阅的 Steam 账号：%w", err)
	}
	players := make([]steam.Player, len(rows))
	for i, row := range rows {
		players[i] = fromRow(row)
	}
	return players, nil
}

func (s *Subscriptions) Followers(ctx context.Context, ids []int64) ([]steam.Follower, error) {
	rows, err := s.q.Followers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取订阅了 Steam 账号的群：%w", err)
	}
	followers := make([]steam.Follower, len(rows))
	for i, row := range rows {
		followers[i] = steam.Follower{Group: row.GroupID, PlayerID: row.SteamID, Remark: row.Remark}
	}
	return followers, nil
}

func (s *Subscriptions) Record(ctx context.Context, now time.Time, checked []int64, changed []steam.Player) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		for _, p := range changed {
			err := q.UpdatePlayer(ctx, query.UpdatePlayerParams{
				SteamID:  p.ID,
				Name:     p.Name,
				Avatar:   p.Avatar,
				Persona:  int16(p.Persona),
				AppID:    p.Game.ID,
				GameName: p.Game.Name,
				GameIcon: p.Game.Icon,
				Since:    timestamp(p.Since),
				LeftAt:   timestamp(p.LeftAt),
			})
			if err != nil {
				return err
			}
		}
		return q.MarkChecked(ctx, query.MarkCheckedParams{CheckedAt: timestamp(now), SteamIds: checked})
	})
	if err != nil {
		return fmt.Errorf("保存 Steam 账号的状态：%w", err)
	}
	return nil
}

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()}
}

func fromRow(row query.SteamPlayer) steam.Player {
	return steam.Player{
		ID:        row.SteamID,
		Name:      row.Name,
		Avatar:    row.Avatar,
		Persona:   steam.Persona(row.Persona),
		Game:      steam.Game{ID: row.AppID, Name: row.GameName, Icon: row.GameIcon},
		Since:     row.Since.Time,
		LeftAt:    row.LeftAt.Time,
		CheckedAt: row.CheckedAt.Time,
	}
}
