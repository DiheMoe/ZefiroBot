package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
)

type AskCounter struct {
	q *query.Queries
}

func NewAskCounter(pool *pgxpool.Pool) *AskCounter {
	return &AskCounter{q: query.New(pool)}
}

func (r *AskCounter) RecordAsk(ctx context.Context, openid string, now time.Time) (int64, error) {
	asks, err := r.q.RecordAsk(ctx, query.RecordAskParams{OpenID: openid, Hour: now.Truncate(time.Hour)})
	if err != nil {
		return 0, fmt.Errorf("记录使用次数：%w", err)
	}
	return int64(asks), nil
}
