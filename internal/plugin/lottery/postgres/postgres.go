package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/lottery"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/lottery/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Lotteries struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func New(pool *pgxpool.Pool) *Lotteries {
	return &Lotteries{pool: pool, q: query.New(pool)}
}

func (s *Lotteries) Create(ctx context.Context, workspace plugin.Workspace, l lottery.Lottery) error {
	created, err := s.q.CreateLottery(ctx, query.CreateLotteryParams{
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		Prize:         l.Prize,
		Places:        int32(l.Places),
		Seed:          l.Seed,
	})
	switch {
	case err != nil:
		return fmt.Errorf("存下抽奖：%w", err)
	case created == 0:
		return lottery.ErrRunning
	}
	return nil
}

func (s *Lotteries) Join(ctx context.Context, workspace plugin.Workspace, openid string) (number int, joined bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		running, err := q.RunningForUpdate(ctx, query.RunningForUpdateParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return lottery.ErrNotRunning
		case err != nil:
			return fmt.Errorf("锁住进行中的抽奖：%w", err)
		}
		added, err := q.AddParticipant(ctx, query.AddParticipantParams{LotteryID: running.ID, Openid: openid})
		if err != nil {
			return fmt.Errorf("存下参加的人：%w", err)
		}
		n, err := q.ParticipantNumber(ctx, query.ParticipantNumberParams{LotteryID: running.ID, Openid: openid})
		if err != nil {
			return fmt.Errorf("读取参加的人的号码：%w", err)
		}
		number, joined = int(n), added > 0
		return nil
	})
	return number, joined, err
}

func (s *Lotteries) Running(ctx context.Context, workspace plugin.Workspace) (lottery.Lottery, int, error) {
	row, err := s.q.Running(ctx, query.RunningParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return lottery.Lottery{}, 0, lottery.ErrNotRunning
	case err != nil:
		return lottery.Lottery{}, 0, fmt.Errorf("读取进行中的抽奖：%w", err)
	}
	return lottery.Lottery{Prize: row.Prize, Places: int(row.Places), Seed: row.Seed}, int(row.Participants), nil
}

func (s *Lotteries) Draw(ctx context.Context, workspace plugin.Workspace, pick func(l lottery.Lottery, participants []string) ([]string, error)) (lottery.Lottery, []string, []string, error) {
	var (
		l                     lottery.Lottery
		participants, winners []string
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		running, err := q.RunningForUpdate(ctx, query.RunningForUpdateParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return lottery.ErrNotRunning
		case err != nil:
			return fmt.Errorf("锁住进行中的抽奖：%w", err)
		}
		if participants, err = q.Participants(ctx, running.ID); err != nil {
			return fmt.Errorf("读取参加的人：%w", err)
		}
		l = lottery.Lottery{Prize: running.Prize, Places: int(running.Places), Seed: running.Seed}
		if winners, err = pick(l, participants); err != nil {
			return err
		}
		if err := q.AddWinners(ctx, query.AddWinnersParams{LotteryID: running.ID, Openids: winners}); err != nil {
			return fmt.Errorf("记下中奖的人：%w", err)
		}
		if err := q.MarkDrawn(ctx, running.ID); err != nil {
			return fmt.Errorf("结束抽奖：%w", err)
		}
		if err := q.DeleteParticipants(ctx, running.ID); err != nil {
			return fmt.Errorf("删掉参加的人：%w", err)
		}
		return nil
	})
	if err != nil {
		return lottery.Lottery{}, nil, nil, err
	}
	return l, participants, winners, nil
}

func (s *Lotteries) Cancel(ctx context.Context, workspace plugin.Workspace) error {
	deleted, err := s.q.DeleteRunning(ctx, query.DeleteRunningParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	switch {
	case err != nil:
		return fmt.Errorf("删掉进行中的抽奖：%w", err)
	case deleted == 0:
		return lottery.ErrNotRunning
	}
	return nil
}

func (s *Lotteries) LastWinners(ctx context.Context, workspace plugin.Workspace) ([]string, error) {
	winners, err := s.q.LastWinners(ctx, query.LastWinnersParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return nil, fmt.Errorf("读取上一次中奖的人：%w", err)
	}
	return winners, nil
}
