package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

func (s *Tasks) CommitAuthor(ctx context.Context) (task.CommitAuthor, error) {
	row, err := s.q.CommitAuthor(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return task.CommitAuthor{}, nil
	case err != nil:
		return task.CommitAuthor{}, fmt.Errorf("读取沙箱提交署名：%w", err)
	}
	return task.CommitAuthor{Name: row.Name, Email: row.Email}, nil
}

func (s *Tasks) SetCommitAuthor(ctx context.Context, a task.CommitAuthor) error {
	if err := s.q.SetCommitAuthor(ctx, query.SetCommitAuthorParams{Name: a.Name, Email: a.Email}); err != nil {
		return fmt.Errorf("保存沙箱提交署名：%w", err)
	}
	return nil
}
