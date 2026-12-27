package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

type NoticeClaims struct {
	q *query.Queries
}

func NewNoticeClaims(pool *pgxpool.Pool) *NoticeClaims {
	return &NoticeClaims{q: query.New(pool)}
}

func (c *NoticeClaims) Claim(ctx context.Context, key string, expires time.Time) (bool, error) {
	n, err := c.q.ClaimOnce(ctx, query.ClaimOnceParams{Key: key, ExpiresAt: expires})
	if err != nil {
		return false, fmt.Errorf("记下发过的提醒：%w", err)
	}
	return n == 1, nil
}

var _ port.NoticeClaims = (*NoticeClaims)(nil)
