package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type MemoryDigests struct {
	q *query.Queries
}

func NewMemoryDigests(pool *pgxpool.Pool) *MemoryDigests {
	return &MemoryDigests{q: query.New(pool)}
}

func (d *MemoryDigests) ClaimDigest(ctx context.Context, lease time.Duration) (port.DigestJob, bool, error) {
	row, err := d.q.ClaimDigest(ctx, interval(lease))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return port.DigestJob{}, false, nil
	case err != nil:
		return port.DigestJob{}, false, fmt.Errorf("领取整理记忆的工作：%w", err)
	}
	return port.DigestJob{
		ID:        row.ID,
		Workspace: plugin.Workspace{Kind: plugin.WorkspaceKind(row.WorkspaceKind), ID: row.WorkspaceID},
		Digest:    port.Digest{From: row.FromSeq, To: row.ToSeq, RequesterID: row.OpenID},
		Attempts:  int(row.Attempts),
		Done:      row.Done,
	}, true, nil
}

func (d *MemoryDigests) MarkDigested(ctx context.Context, id int64, key string) error {
	if err := d.q.MarkDigested(ctx, query.MarkDigestedParams{ID: id, Key: key}); err != nil {
		return fmt.Errorf("记下整理过的记忆：%w", err)
	}
	return nil
}

func (d *MemoryDigests) RetryDigest(ctx context.Context, id int64, after time.Duration) error {
	if err := d.q.RetryDigest(ctx, query.RetryDigestParams{ID: id, After: interval(after)}); err != nil {
		return fmt.Errorf("推迟整理记忆的工作：%w", err)
	}
	return nil
}

func (d *MemoryDigests) ReleaseDigest(ctx context.Context, id int64) error {
	if err := d.q.ReleaseDigest(ctx, id); err != nil {
		return fmt.Errorf("交还整理记忆的工作：%w", err)
	}
	return nil
}

func (d *MemoryDigests) DeleteDigest(ctx context.Context, id int64) error {
	if err := d.q.DeleteDigest(ctx, id); err != nil {
		return fmt.Errorf("删除整理记忆的工作：%w", err)
	}
	return nil
}

var _ port.MemoryDigests = (*MemoryDigests)(nil)
