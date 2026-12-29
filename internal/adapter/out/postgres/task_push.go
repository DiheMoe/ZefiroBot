package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

func (s *Tasks) AddPush(ctx context.Context, p task.Push) (task.Push, error) {
	id, err := s.q.InsertTaskPush(ctx, query.InsertTaskPushParams{TaskID: p.TaskID, Repo: p.Repo, Branch: p.Branch, RequestedAt: p.RequestedAt})
	if err != nil {
		return task.Push{}, fmt.Errorf("保存推送分支的要求：%w", err)
	}
	p.ID = id
	return p, nil
}

func (s *Tasks) Push(ctx context.Context, id int64) (task.Push, error) {
	r, err := s.q.TaskPush(ctx, id)
	if err != nil {
		return task.Push{}, mapNotFound(err, "读取推送分支的要求")
	}
	return task.Push{
		ID:            r.ID,
		TaskID:        r.TaskID,
		Branch:        r.Branch,
		RequestedAt:   r.RequestedAt,
		FinishedAt:    deref(r.FinishedAt),
		Repo:          r.Repo,
		DefaultBranch: r.DefaultBranch,
		Failure:       r.Failure,
	}, nil
}

func (s *Tasks) WaitingPushes(ctx context.Context, runnerID string, since time.Time) ([]port.WaitingPush, error) {
	rows, err := s.q.WaitingTaskPushes(ctx, query.WaitingTaskPushesParams{RunnerID: runnerID, Since: since})
	if err != nil {
		return nil, fmt.Errorf("读取等着推送的分支：%w", err)
	}
	pushes := make([]port.WaitingPush, len(rows))
	for i, r := range rows {
		pushes[i] = port.WaitingPush{ID: r.ID, TaskID: r.TaskID, Repo: r.Repo, Branch: r.Branch, Target: r.Target}
	}
	return pushes, nil
}

func (s *Tasks) FinishPush(ctx context.Context, p task.Push) error {
	err := s.q.FinishTaskPush(ctx, query.FinishTaskPushParams{ID: p.ID, At: p.FinishedAt, Repo: p.Repo, DefaultBranch: p.DefaultBranch, Failure: p.Failure})
	if err != nil {
		return fmt.Errorf("保存推送分支的结果：%w", err)
	}
	return nil
}
