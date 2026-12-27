package postgres

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/qa"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/qa/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Pairs struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func New(pool *pgxpool.Pool) *Pairs {
	return &Pairs{pool: pool, q: query.New(pool)}
}

func (s *Pairs) Set(ctx context.Context, workspace plugin.Workspace, owner string, p qa.Pair, admit func(qa.Usage) error) error {
	key := qa.Key(p.Question)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockPairs(ctx); err != nil {
			return fmt.Errorf("锁住问答表：%w", err)
		}
		used, err := q.Usage(ctx, query.UsageParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Openid: owner, QuestionKey: key})
		if err != nil {
			return fmt.Errorf("算已有的问答的用量：%w", err)
		}
		if err := admit(qa.Usage{Pairs: int(used.Pairs), ImageBytes: int(used.ImageBytes)}); err != nil {
			return err
		}
		id, err := q.UpsertPair(ctx, query.UpsertPairParams{
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			Openid:        owner,
			Question:      p.Question,
			QuestionKey:   key,
			Answer:        p.Answer,
		})
		if err != nil {
			return fmt.Errorf("存下问答：%w", err)
		}
		if err := q.DeleteImages(ctx, id); err != nil {
			return fmt.Errorf("删掉旧的图片：%w", err)
		}
		for i, image := range p.Images {
			if err := q.AddImage(ctx, query.AddImageParams{PairID: id, Position: int32(i), ContentType: image.ContentType, Data: image.Data}); err != nil {
				return fmt.Errorf("存下图片：%w", err)
			}
		}
		return nil
	})
}

func (s *Pairs) Find(ctx context.Context, workspace plugin.Workspace, asker, question string) (qa.Pair, bool, error) {
	rows, err := s.q.Find(ctx, query.FindParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, QuestionKey: qa.Key(question), AskerID: asker})
	switch {
	case err != nil:
		return qa.Pair{}, false, fmt.Errorf("读取问答：%w", err)
	case len(rows) == 0:
		return qa.Pair{}, false, nil
	}
	p := qa.Pair{Question: rows[0].Question, Answer: rows[0].Answer}
	for _, r := range rows {
		if r.ContentType.Valid {
			p.Images = append(p.Images, plugin.Image{ContentType: r.ContentType.String, Data: r.Data})
		}
	}
	return p, true, nil
}

func (s *Pairs) Has(ctx context.Context, workspace plugin.Workspace, owner, question string) (bool, error) {
	has, err := s.q.Has(ctx, query.HasParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Openid: owner, QuestionKey: qa.Key(question)})
	if err != nil {
		return false, fmt.Errorf("查问答：%w", err)
	}
	return has, nil
}

func (s *Pairs) Delete(ctx context.Context, workspace plugin.Workspace, owner, question string) (bool, error) {
	deleted, err := s.q.DeletePair(ctx, query.DeletePairParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Openid: owner, QuestionKey: qa.Key(question)})
	if err != nil {
		return false, fmt.Errorf("删掉问答：%w", err)
	}
	return deleted > 0, nil
}

func (s *Pairs) Questions(ctx context.Context, workspace plugin.Workspace, owner string) ([]string, error) {
	questions, err := s.q.Questions(ctx, query.QuestionsParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Openid: owner})
	if err != nil {
		return nil, fmt.Errorf("读取问题：%w", err)
	}
	return questions, nil
}

func (s *Pairs) Count(ctx context.Context, workspace plugin.Workspace) (int, error) {
	n, err := s.q.CountInWorkspace(ctx, query.CountInWorkspaceParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return 0, fmt.Errorf("数问答：%w", err)
	}
	return int(n), nil
}

func (s *Pairs) DeleteAll(ctx context.Context, workspace plugin.Workspace) (int, error) {
	n, err := s.q.DeleteInWorkspace(ctx, query.DeleteInWorkspaceParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return 0, fmt.Errorf("删掉工作区里的问答：%w", err)
	}
	return int(n), nil
}
